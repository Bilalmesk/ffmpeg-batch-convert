package tune

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

// keyframeNear returns the source keyframe closest to targetMs within
// [minMs, maxMs]. FFprobe starts the interval at the keyframe before the
// requested time, and a 30-second window covers the usual GOP sizes. If the
// probe fails or finds nothing, the requested time is used as a fallback.
func keyframeNear(ctx context.Context, tool ffmpeg.Tool, input string, index int, targetMs, minMs, maxMs int64) int64 {
	interval := fmt.Sprintf("%.3f%%+30", float64(targetMs)/1000)
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, tool.FFprobe,
		"-v", "error",
		"-read_intervals", interval,
		"-select_streams", fmt.Sprintf("v:%d", index),
		"-show_entries", "packet=pts_time,flags",
		"-of", "csv=p=0",
		input)
	out, err := cmd.Output()
	if err != nil {
		return targetMs
	}
	best := targetMs
	bestDistance := int64(math.MaxInt64)
	found := false
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(strings.TrimSpace(line), ",")
		if len(fields) < 2 || !strings.Contains(fields[1], "K") {
			continue
		}
		seconds, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			continue
		}
		ms := int64(math.Round(seconds * 1000))
		if ms < minMs || ms > maxMs {
			continue
		}
		distance := ms - targetMs
		if distance < 0 {
			distance = -distance
		}
		if distance < bestDistance {
			best, bestDistance, found = ms, distance, true
		}
	}
	if !found {
		return targetMs
	}
	return best
}

// extractSamples copies short windows out of the source. offsetMs is the
// trim-start position in the original file, so positions are source-relative.
// Stream copy cannot cut inside a GOP: each window starts at the nearest
// source keyframe, is frame-capped to the requested length, and its real
// duration is probed instead of assumed. Windows that resolve to the same
// keyframe are merged so the same content is not measured twice.
func extractSamples(ctx context.Context, opts Options, info *mediainfo.Info, durationMs, offsetMs int64, workDir string) ([]Sample, error) {
	index := 0
	if info.Video != nil {
		index = info.Video.Index
	}
	if info.Video == nil || info.Video.FPS <= 0 {
		return nil, errors.New("cannot determine the video frame rate for bounded sample extraction")
	}
	sampleMs := int64(opts.SampleSeconds * 1000)
	if sampleMs <= 0 {
		sampleMs = 8000
	}
	positions := samplePositions(durationMs, opts.SampleSeconds, opts.Samples)
	samples := make([]Sample, 0, len(positions))
	used := make(map[int64]bool, len(positions))
	for _, start := range positions {
		if offsetMs+start >= info.DurationMs {
			continue
		}
		maxStart := offsetMs + durationMs
		if maxStart > info.DurationMs {
			maxStart = info.DurationMs
		}
		start = keyframeNear(ctx, opts.Tool, opts.Input, index, offsetMs+start, offsetMs, maxStart)
		if used[start] {
			continue
		}
		used[start] = true
		duration := sampleMs
		if len(positions) == 1 && durationMs <= sampleMs*2 {
			// Short files use one sample covering the whole file.
			duration = durationMs
		}
		if remaining := durationMs - (start - offsetMs); duration > remaining {
			duration = remaining
		}
		if remaining := info.DurationMs - start; duration > remaining {
			duration = remaining
		}
		if duration <= 0 {
			continue
		}
		path := filepath.Join(workDir, fmt.Sprintf("sample-%02d.mkv", len(samples)))
		args := []string{
			"-hide_banner", "-nostdin", "-y", "-loglevel", "error",
			"-ss", fmt.Sprintf("%.3f", float64(start)/1000),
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
			return nil, fmt.Errorf("extract sample %d: %w", len(samples)+1, err)
		}
		probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Minute)
		probed, err := mediainfo.Probe(probeCtx, opts.Tool.FFprobe, path)
		probeCancel()
		if err != nil {
			return nil, fmt.Errorf("probe sample %d: %w", len(samples)+1, err)
		}
		actual := duration
		if probed.DurationMs > 0 {
			actual = probed.DurationMs
		}
		samples = append(samples, Sample{StartMs: start, DurationMs: actual, Path: path, Info: probed})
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
