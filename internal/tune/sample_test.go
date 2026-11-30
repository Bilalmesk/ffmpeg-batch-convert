package tune

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

func TestSamplePositionsShort(t *testing.T) {
	got := samplePositions(5000, 8, 3)
	if len(got) != 1 || got[0] != 0 {
		t.Fatalf("%v", got)
	}
}

func TestSamplePositionsLong(t *testing.T) {
	got := samplePositions(120000, 8, 3)
	if len(got) != 3 || got[0] != 16000 || got[1] != 56000 || got[2] != 96000 {
		t.Fatalf("%v", got)
	}
}

func TestExtractSamples(t *testing.T) {
	tool, err := ffmpeg.Locate("", "")
	if err != nil {
		t.Skip("ffmpeg not available")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "in.mkv")
	cmd := exec.Command(tool.FFmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10", "-t", "2",
		"-c:v", "libx264", "-preset", "ultrafast", input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate clip: %v: %s", err, out)
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	info, err := mediainfo.Probe(probeCtx, tool.FFprobe, input)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "samples")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	samples, err := extractSamples(context.Background(), Options{Input: input, Samples: 1, SampleSeconds: 1, Tool: tool}, info, info.DurationMs, work)
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 1 || samples[0].Info == nil || samples[0].DurationMs <= 0 {
		t.Fatalf("%+v", samples)
	}
	if _, err := os.Stat(samples[0].Path); err != nil {
		t.Fatal(err)
	}
}
