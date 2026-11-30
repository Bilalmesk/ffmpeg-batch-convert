package sheet

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
)

func TestAutoIntervalSpansWholeFile(t *testing.T) {
	plan, err := BuildPlan(Options{Input: "in.mp4", Output: "sheet.jpg", Columns: 4, Rows: 4, Width: 320}, 120000)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Interval != 7500*time.Millisecond {
		t.Fatalf("interval %s", plan.Interval)
	}
	joined := strings.Join(plan.Args, " ")
	if !strings.Contains(joined, "tile=4x4") || !strings.Contains(joined, "-frames:v 1") {
		t.Fatalf("%v", plan.Args)
	}
}

func TestShortFileClampsToSecond(t *testing.T) {
	plan, err := BuildPlan(Options{Input: "in.mp4", Output: "sheet.jpg", Columns: 4, Rows: 4}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Interval != time.Second {
		t.Fatalf("interval %s", plan.Interval)
	}
}

func TestRunContactSheet(t *testing.T) {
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
	out := filepath.Join(dir, "sheet.jpg")
	if _, err := Run(context.Background(), tool, Options{Input: input, Output: out, Columns: 2, Rows: 2, Width: 160}, 2000); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil || info.Size() == 0 {
		t.Fatalf("sheet: %v %v", info, err)
	}
}
