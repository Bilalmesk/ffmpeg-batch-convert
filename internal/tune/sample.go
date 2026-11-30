package tune

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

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
	for i := 0; i < count; i++ {
		center := int64((float64(i) + 0.5) * float64(durationMs) / float64(count))
		start := center - sampleMs/2
		if start < 0 {
			start = 0
		}
		if start+sampleMs > durationMs {
			start = durationMs - sampleMs
		}
		positions = append(positions, start)
	}
	return positions
}

func extractSamples(ctx context.Context, opts Options, info *mediainfo.Info, durationMs int64, workDir string) ([]Sample, error) {
	index := 0
	if info.Video != nil {
		index = info.Video.Index
	}
	positions := samplePositions(durationMs, opts.SampleSeconds, opts.Samples)
	samples := make([]Sample, 0, len(positions))
	for i, start := range positions {
		duration := int64(opts.SampleSeconds * 1000)
		if duration <= 0 {
			duration = 8000
		}
		if start+duration > durationMs {
			duration = durationMs - start
		}
		path := filepath.Join(workDir, fmt.Sprintf("sample-%02d.mkv", i))
		args := []string{
			"-hide_banner", "-nostdin", "-y", "-loglevel", "error",
			"-ss", fmt.Sprintf("%.3f", float64(start)/1000),
			"-i", opts.Input,
			"-t", fmt.Sprintf("%.3f", float64(duration)/1000),
			"-map", fmt.Sprintf("0:%d", index),
			"-c:v", "copy", "-an", path,
		}
		if _, err := opts.Tool.Run(ctx, args, ffmpeg.RunOptions{}); err != nil {
			return nil, fmt.Errorf("extract sample %d: %w", i+1, err)
		}
		info, err := mediainfo.Probe(ctx, opts.Tool.FFprobe, path)
		if err != nil {
			return nil, fmt.Errorf("probe sample %d: %w", i+1, err)
		}
		samples = append(samples, Sample{StartMs: start, DurationMs: duration, Path: path, Info: info})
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
