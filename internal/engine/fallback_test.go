package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
)

func TestFallbackFailureKeepsBothErrors(t *testing.T) {
	err := fallbackFailure(errors.New("hardware boom"), errors.New("software boom"))
	message := err.Error()
	if !strings.Contains(message, "hardware boom") || !strings.Contains(message, "software boom") {
		t.Fatalf("%s", message)
	}
}

func TestHardwareFailureFallsBackToSoftware(t *testing.T) {
	cfg := config.Default()
	tool, err := ffmpeg.Locate(cfg.FFmpegPath, cfg.FFprobePath)
	if err != nil {
		t.Skip("ffmpeg not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	encoders, err := tool.Encoders(ctx)
	if err != nil || !encoders["h264_nvenc"] {
		t.Skip("h264_nvenc is not exposed by this FFmpeg build")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "a.mkv")
	cmd := exec.Command(tool.FFmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10", "-t", "1",
		"-c:v", "libx264", "-preset", "ultrafast", input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate clip: %v: %s", err, out)
	}
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h264"
	cfg.Encoder = "nvenc"
	cfg.EncoderFallback = true
	cfg.OutputDir = filepath.Join(dir, "out")
	cfg.Workers = 1
	cfg.CRF = 28
	cfg.Preset = "ultrafast"
	m := NewManager(tool)
	// Pretend the hardware probe passed so the runtime failure path is tested.
	m.encoders = map[string]bool{"h264_nvenc": true, "libx264": true}
	m.usable = map[string]bool{"nvenc": true}
	snapshot, err := m.Start(context.Background(), cfg, []string{input})
	if err != nil {
		t.Fatal(err)
	}
	done, _ := m.Done(snapshot.ID)
	select {
	case <-done:
	case <-time.After(45 * time.Second):
		t.Fatal("run timeout")
	}
	final, _ := m.Snapshot(snapshot.ID)
	if final.Status != StatusDone {
		t.Fatalf("status %s error %s", final.Status, final.Error)
	}
	joined := strings.Join(final.Jobs[0].Warnings, " ")
	if !strings.Contains(joined, "retrying with software") {
		t.Fatalf("missing fallback warning: %v", final.Jobs[0].Warnings)
	}
	if _, err := os.Stat(filepath.Join(dir, "out", "a.mp4")); err != nil {
		t.Fatalf("output: %v", err)
	}
}
