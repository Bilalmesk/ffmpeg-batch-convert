package tune

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

func samplePositions(durationMs int64, sampleSeconds float64, count int) []int64 {
	if durationMs <= 0 {
		return nil
	}
	sampleMs := int64(sampleSeconds * 1000)
	if sampleMs <= 0 {
		sampleMs = 8000
	}
	if count <= 0 {
		count = 1
	}
	if durationMs <= sampleMs*2 {
		return []int64{0}
	}
	if sampleMs > durationMs {
		sampleMs = durationMs
	}
	positions := make([]int64, 0, count)
	seen := make(map[int64]bool, count)
	for i := 0; i < count; i++ {
		center := int64((float64(i) + 0.5) * float64(durationMs) / float64(count))
		start := center - sampleMs/2
		if start < 0 {
			start = 0
		}
		if start+sampleMs > durationMs {
			start = durationMs - sampleMs
		}
		if seen[start] {
			continue
		}
		seen[start] = true
		positions = append(positions, start)
	}
	return positions
}

// extractSamples copies short windows out of the source. offsetMs is the
// trim-start position in the original file, so reported positions are
// source-relative. Stream copy cannot cut inside a GOP: FFmpeg starts at the
// keyframe at or before the requested position, so the copied window is capped
// by frame count and its real duration is probed instead of assumed.
func extractSamples(ctx context.Context, opts Options, info *mediainfo.Info, durationMs, offsetMs int64, workDir string) ([]Sample, error) {
	index := 0
	if info.Video != nil {
		index = info.Video.Index
	}
	sampleMs := int64(opts.SampleSeconds * 1000)
	if sampleMs <= 0 {
		sampleMs = 8000
	}
	positions := samplePositions(durationMs, opts.SampleSeconds, opts.Samples)
	samples := make([]Sample, 0, len(positions))
	for i, start := range positions {
		sourceStart := offsetMs + start
		duration := sampleMs
		if len(positions) == 1 && durationMs <= sampleMs*2 {
			// Short files use one sample covering the whole file.
			duration = durationMs
		}
		if remaining := durationMs - start; duration > remaining {
			duration = remaining
		}
		if info.DurationMs > 0 {
			if remaining := info.DurationMs - sourceStart; duration > remaining {
				duration = remaining
			}
		}
		if duration <= 0 {
			return nil, fmt.Errorf("sample %d starts past the end of the file", i+1)
		}
		path := filepath.Join(workDir, fmt.Sprintf("sample-%02d.mkv", i))
		args := []string{
			"-hide_banner", "-nostdin", "-y", "-loglevel", "error",
			"-ss", fmt.Sprintf("%.3f", float64(sourceStart)/1000),
			"-i", opts.Input,
			"-t", fmt.Sprintf("%.3f", float64(duration)/1000),
		}
		if info.Video != nil && info.Video.FPS > 0 {
			frames := int(math.Round(float64(duration) * info.Video.FPS / 1000))
			if frames < 1 {
				frames = 1
			}
			args = append(args, "-frames:v", strconv.Itoa(frames))
		}
		args = append(args, "-map", fmt.Sprintf("0:%d", index), "-c:v", "copy", "-an", path)
		extractCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		_, err := opts.Tool.Run(extractCtx, args, ffmpeg.RunOptions{})
		cancel()
		if err != nil {
			return nil, fmt.Errorf("extract sample %d: %w", i+1, err)
		}
		probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Minute)
		probed, err := mediainfo.Probe(probeCtx, opts.Tool.FFprobe, path)
		probeCancel()
		if err != nil {
			return nil, fmt.Errorf("probe sample %d: %w", i+1, err)
		}
		actual := duration
		if probed.DurationMs > 0 {
			actual = probed.DurationMs
		}
		samples = append(samples, Sample{StartMs: sourceStart, DurationMs: actual, Path: path, Info: probed})
	}
	if len(samples) == 0 {
		return nil, fmt.Errorf("no sample windows fit inside the file")
	}
	return samples, nil
}

func newWorkDir(parent string) (string, error) {
	if parent != "" {
		return parent, os.MkdirAll(parent, 0o755)
	}
	return os.MkdirTemp("", "ffbatch-tune-*")
}

func removeWorkDir(dir string) {
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}
