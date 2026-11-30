package tune

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/quality"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/units"
)

// DefaultTarget returns the target score for a metric.
func DefaultTarget(metric quality.Metric) float64 {
	switch metric {
	case quality.MetricSSIM:
		return 0.95
	case quality.MetricPSNR:
		return 40
	default:
		return 93
	}
}

// DefaultCRFRange returns the codec's practical search range.
func DefaultCRFRange(codec string) (int, int) {
	switch codec {
	case "h265", "hevc":
		return 18, 38
	case "av1":
		return 20, 50
	default:
		return 16, 36
	}
}

func searchCRF(low, high int, target float64, evaluate func(int) (Score, error)) (int, []Score, error) {
	if low > high {
		return -1, nil, fmt.Errorf("min CRF %d is greater than max CRF %d", low, high)
	}
	best := -1
	bestScore := -1.0
	scores := make([]Score, 0, 8)
	for low <= high {
		mid := (low + high) / 2
		score, err := evaluate(mid)
		if err != nil {
			return -1, scores, err
		}
		scores = append(scores, score)
		if score.Score > bestScore {
			bestScore = score.Score
		}
		if score.Score >= target {
			best = mid
			low = mid + 1
		} else {
			high = mid - 1
		}
	}
	if best < 0 {
		return -1, scores, fmt.Errorf("quality target %g was not reached (best %g)", target, bestScore)
	}
	return best, scores, nil
}

// needsSoftwareRerun reports whether any hardware measurement survived the
// latch. A candidate can mix encoders when a retry happens partway through its
// samples, so per-sample encoders matter too.
func needsSoftwareRerun(latched bool, scores []Score) bool {
	if !latched {
		return false
	}
	hardware := func(encoder string) bool {
		return encoder != "" && encoder != string(ffmpeg.EncoderSoftware) && encoder != "mixed"
	}
	for _, score := range scores {
		if hardware(score.Encoder) {
			return true
		}
		for _, sample := range score.PerSample {
			if hardware(sample.Encoder) {
				return true
			}
		}
	}
	return false
}

// candidateEncoder summarises the encoders used for one CRF's samples.
func candidateEncoder(perSample []SampleScore) string {
	if len(perSample) == 0 {
		return ""
	}
	encoder := perSample[0].Encoder
	for _, sample := range perSample[1:] {
		if sample.Encoder != encoder {
			return "mixed"
		}
	}
	return encoder
}

// runSearchWithLatch runs the search and repeats it once on software when the
// latch left a hardware measurement behind. useSoftware must switch the
// evaluator to software before it returns.
func runSearchWithLatch(low, high int, target float64, evaluate func(int) (Score, error), latched *bool, useSoftware func()) (int, []Score, error) {
	best, scores, err := searchCRF(low, high, target, evaluate)
	if needsSoftwareRerun(*latched, scores) {
		useSoftware()
		best, scores, err = searchCRF(low, high, target, evaluate)
	}
	return best, scores, err
}

// measuredScore turns a quality result into a finite score. PSNR reports inf
// for identical frames, which JSON cannot represent; 100 is above every target.
func measuredScore(result quality.Result) float64 {
	if result.Infinite {
		return 100
	}
	return result.Score
}

func candidateScore(perSample []SampleScore) float64 {
	if len(perSample) == 0 {
		return 0
	}
	min := math.Inf(1)
	for _, sample := range perSample {
		if sample.Score < min {
			min = sample.Score
		}
	}
	if math.IsInf(min, 1) {
		return 100
	}
	return min
}

func search(ctx context.Context, opts Options) (*Report, error) {
	if opts.Input == "" {
		return nil, errors.New("input is required")
	}
	if opts.Tool.FFmpeg == "" {
		return nil, errors.New("FFmpeg is required")
	}
	if opts.Metric == "" {
		opts.Metric = quality.MetricVMAF
	}
	if opts.Target <= 0 {
		opts.Target = DefaultTarget(opts.Metric)
	}
	if opts.Samples <= 0 {
		opts.Samples = 3
	}
	if opts.Samples > 10 {
		opts.Samples = 10
	}
	if opts.SampleSeconds <= 0 {
		opts.SampleSeconds = 8
	}
	if opts.SampleSeconds > 60 {
		opts.SampleSeconds = 60
	}
	minCRF, maxCRF := DefaultCRFRange(opts.Config.VideoCodec)
	if opts.MinCRF > 0 {
		minCRF = opts.MinCRF
	}
	if opts.MaxCRF > 0 {
		maxCRF = opts.MaxCRF
	}
	if minCRF > maxCRF {
		return nil, fmt.Errorf("min CRF %d is greater than max CRF %d", minCRF, maxCRF)
	}

	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	info, err := mediainfo.Probe(probeCtx, opts.Tool.FFprobe, opts.Input)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("probe input: %w", err)
	}
	duration := opts.Config.EffectiveDurationMs(info.DurationMs)
	if duration <= 0 {
		return nil, errors.New("cannot tune a file with unknown duration")
	}
	trimStart, _ := units.ParseTimecode(opts.Config.TrimStart)
	offsetMs := trimStart.Milliseconds()
	if offsetMs < 0 {
		offsetMs = 0
	}
	if offsetMs > info.DurationMs {
		offsetMs = info.DurationMs
	}

	workDir, err := newWorkDir(opts.WorkDir)
	if err != nil {
		return nil, err
	}
	keep := opts.KeepSamples || opts.WorkDir != ""
	if !keep {
		defer removeWorkDir(workDir)
	}
	samples, err := extractSamples(ctx, opts, info, duration, offsetMs, workDir)
	if err != nil {
		return nil, err
	}
	referenceFilter := ffmpeg.AnalysisFilter(opts.Config, info)
	searchCfg := opts.Config
	searchCfg.Mode = config.ModeEncode
	searchCfg.Format = "mkv"
	searchCfg.AudioCodec = "none"
	searchCfg.Subtitle = "none"
	searchCfg.TrimStart = ""
	searchCfg.TrimEnd = ""
	searchCfg.Faststart = false
	searchCfg.HashFiles = false
	searchCfg.VerifyOutput = false
	searchCfg.DeleteSource = false
	searchCfg.ArchiveDir = ""
	searchCfg.DryRun = false
	searchCfg.OutputDir = workDir

	latched := false
	measured := ""
	var warnings []string
	evaluate := func(crf int) (Score, error) {
		cfg := searchCfg
		cfg.CRF = crf
		result := Score{CRF: crf}
		var totalBytes int64
		for i, sample := range samples {
			out := filepath.Join(workDir, fmt.Sprintf("crf-%d-sample-%02d.mkv", crf, i))
			build := ffmpeg.Build(ffmpeg.BuildRequest{
				Cfg: cfg, Input: sample.Path, Output: out,
				Info: sample.Info, Encoders: opts.Encoders, Usable: opts.Usable,
			})
			runSample := func(build ffmpeg.BuildResult) error {
				runCtx, runCancel := context.WithTimeout(ctx, quality.Timeout(sample.DurationMs))
				defer runCancel()
				_, err := opts.Tool.Run(runCtx, build.Args, ffmpeg.RunOptions{})
				return err
			}
			if err := runSample(build); err != nil {
				hardwareErr := err
				if build.EncoderFamily != ffmpeg.EncoderSoftware && cfg.EncoderFallback && !latched {
					latched = true
					measured = "software"
					searchCfg.Encoder = "software"
					cfg.Encoder = "software"
					build = ffmpeg.Build(ffmpeg.BuildRequest{
						Cfg: cfg, Input: sample.Path, Output: out,
						Info: sample.Info, Encoders: opts.Encoders, Usable: opts.Usable,
					})
					message := fmt.Sprintf("hardware sample failed: %v; switched to software", err)
					warnings = append(warnings, message)
					emit(opts, Event{Kind: "latch", Message: message})
					if retryErr := runSample(build); retryErr != nil {
						return result, fmt.Errorf("sample CRF %d: hardware attempt failed: %v; software retry failed: %w\ncommand: %s",
							crf, hardwareErr, retryErr, build.Command)
					}
				} else {
					return result, fmt.Errorf("sample CRF %d: %w\ncommand: %s", crf, err, build.Command)
				}
			}
			if !latched && build.EncoderFamily != ffmpeg.EncoderSoftware {
				measured = string(build.EncoderFamily)
			}
			measureCtx, measureCancel := context.WithTimeout(ctx, quality.Timeout(sample.DurationMs))
			measurement, err := quality.Measure(measureCtx, quality.Request{
				Reference: sample.Path, Candidate: out, Metric: opts.Metric, Threads: opts.Threads,
				FFmpeg: opts.Tool.FFmpeg, ReferenceFilter: referenceFilter,
			})
			measureCancel()
			if err != nil {
				_ = os.Remove(out)
				if errors.Is(err, quality.ErrUnsupported) {
					return result, fmt.Errorf("%s is not supported by this FFmpeg build; try --metric ssim or --metric psnr", opts.Metric)
				}
				return result, err
			}
			sampleScore := measuredScore(measurement)
			size := statSize(out)
			_ = os.Remove(out)
			totalBytes += size
			result.PerSample = append(result.PerSample, SampleScore{
				StartMs: sample.StartMs, Score: sampleScore, Bytes: size,
				Encoder: string(build.EncoderFamily),
			})
		}
		result.Score = candidateScore(result.PerSample)
		result.Encoder = candidateEncoder(result.PerSample)
		result.MeanBytes = totalBytes / int64(len(samples))
		emit(opts, Event{Kind: "score", CRF: crf, Score: result.Score, MeanBytes: result.MeanBytes})
		return result, nil
	}

	best, scores, err := runSearchWithLatch(minCRF, maxCRF, opts.Target, evaluate, &latched, func() {
		searchCfg.Encoder = "software"
		measured = "software"
		emit(opts, Event{Kind: "rerun", Message: "re-measuring on software"})
		warnings = append(warnings, "re-measured every candidate on software after the hardware latch")
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(scores, func(i, j int) bool { return scores[i].CRF < scores[j].CRF })
	var totalBytes, totalMs int64
	for _, score := range scores {
		if score.CRF != best {
			continue
		}
		for _, sample := range score.PerSample {
			totalBytes += sample.Bytes
		}
	}
	for _, sample := range samples {
		totalMs += sample.DurationMs
	}
	report := &Report{
		Input: opts.Input, Metric: opts.Metric, Target: opts.Target,
		ChosenCRF: best, MeasuredEncoder: measured, Scores: scores,
		Samples: samples, Latched: latched, Warnings: warnings,
	}
	if report.MeasuredEncoder == "" {
		report.MeasuredEncoder = "software"
	}
	if totalMs > 0 {
		report.EstimatedBytes = totalBytes * duration / totalMs
	}
	if keep {
		report.WorkDir = workDir
	}
	if !opts.KeepSamples {
		for i := range report.Samples {
			report.Samples[i].Path = ""
		}
	}
	return report, nil
}

func statSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}
