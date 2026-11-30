package tune

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/quality"
)

func TestHDRTonemapReferenceMeasure(t *testing.T) {
	tool := tuneTestTool(t)
	dir := t.TempDir()
	input := filepath.Join(dir, "hdr10.mkv")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	generate := exec.CommandContext(ctx, tool.FFmpeg,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10", "-t", "1",
		"-pix_fmt", "yuv420p10le", "-c:v", "libx265", "-preset", "ultrafast",
		"-x265-params", "hdr-opt=1:repeat-headers=1:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc:master-display=G(13250,34500)B(7500,3000)R(34000,16000)WP(15635,16450)L(10000000,1):log-level=error",
		input)
	if out, err := generate.CombinedOutput(); err != nil {
		t.Skipf("cannot generate HDR10 clip: %v: %s", err, out)
	}
	info, err := mediainfo.Probe(ctx, tool.FFprobe, input)
	if err != nil {
		t.Fatal(err)
	}
	if !info.HDR {
		t.Skip("the local x265 build did not tag the clip as HDR")
	}

	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h264"
	cfg.HDRMode = "tonemap"
	cfg.ToneMap = "hable"
	cfg.Encoder = "software"
	cfg.BitDepth = "8"
	cfg.Preset = "ultrafast"
	cfg.CRF = 23
	filter := ffmpeg.AnalysisFilter(cfg, info)
	if filter == "" {
		t.Fatal("HDR tonemap produced an empty analysis filter")
	}
	candidate := filepath.Join(dir, "sdr.mkv")
	encode := exec.CommandContext(ctx, tool.FFmpeg,
		"-hide_banner", "-loglevel", "error", "-y", "-i", input,
		"-vf", filter, "-an", "-c:v", "libx264", "-preset", "ultrafast",
		"-crf", "23", "-pix_fmt", "yuv420p", candidate)
	if out, err := encode.CombinedOutput(); err != nil {
		t.Fatalf("encode tonemapped candidate: %v: %s", err, out)
	}

	measureCtx, measureCancel := context.WithTimeout(ctx, 2*time.Minute)
	defer measureCancel()
	result, err := quality.Measure(measureCtx, quality.Request{
		Reference: input, Candidate: candidate, Metric: quality.MetricSSIM,
		FFmpeg: tool.FFmpeg, ReferenceFilter: filter,
	})
	if errors.Is(err, quality.ErrUnsupported) {
		t.Skipf("SSIM unsupported: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if result.Score < 0.5 {
		t.Fatalf("tonemapped SSIM = %v, want a real match", result.Score)
	}
}
