package cli

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/term"
)

func tuneTestClip(t *testing.T) string {
	t.Helper()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "clip.mkv")
	generate := exec.Command(ffmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10",
		"-t", "2", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		input)
	if out, err := generate.CombinedOutput(); err != nil {
		t.Fatalf("generate clip: %v: %s", err, out)
	}
	return input
}

func captureTune(t *testing.T, args []string) (int, []byte) {
	t.Helper()
	old := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	code := cmdTune(args, term.Style{})
	os.Stdout = old
	writer.Close()
	data, err := io.ReadAll(reader)
	reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	return code, data
}

func TestTuneSearchOnlyJSON(t *testing.T) {
	input := tuneTestClip(t)
	dir := filepath.Dir(input)
	code, data := captureTune(t, []string{
		input,
		"--search-only", "--json",
		"--metric", "ssim", "--min", "0.5",
		"--samples", "1", "--sample-seconds", "1",
		"--codec", "h264", "--preset", "ultrafast", "--encoder", "software",
		"--hdr-mode", "tonemap", "--tonemap", "hable",
		"--config", filepath.Join(dir, "ffbatch.json"),
	})
	if code != 0 {
		t.Fatalf("tune exited %d: %s", code, data)
	}
	var report struct {
		ChosenCRF int `json:"chosenCrf"`
		Scores    []struct {
			CRF   int     `json:"crf"`
			Score float64 `json:"score"`
		} `json:"scores"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("invalid JSON: %v: %s", err, data)
	}
	if report.ChosenCRF <= 0 {
		t.Errorf("chosenCrf = %d, want > 0: %s", report.ChosenCRF, data)
	}
	if len(report.Scores) == 0 {
		t.Errorf("scores is empty: %s", data)
	}
}

func TestTuneRejectsOutOfRangeFlags(t *testing.T) {
	tests := [][]string{
		{"clip.mkv", "--samples", "100"},
		{"clip.mkv", "--sample-seconds", "NaN"},
		{"clip.mkv", "--sample-seconds", "0.5"},
		{"clip.mkv", "--min", "NaN"},
		{"clip.mkv", "--threads", "-1"},
		{"clip.mkv", "--min-crf", "0"},
		{"clip.mkv", "--min-crf", "70"},
		{"clip.mkv", "--min-crf", "30", "--max-crf", "20"},
		{"clip.mkv", "--mode", "remux"},
	}
	for _, args := range tests {
		if code := cmdTune(args, term.Style{}); code != 2 {
			t.Errorf("cmdTune(%v) = %d, want 2", args, code)
		}
	}
}

func TestTuneRejectsCRFOutsideCodecRange(t *testing.T) {
	dir := t.TempDir()
	code := cmdTune([]string{
		"clip.mkv", "--codec", "h264", "--min-crf", "40",
		"--config", filepath.Join(dir, "ffbatch.json"),
	}, term.Style{})
	if code != 2 {
		t.Fatalf("cmdTune = %d, want 2", code)
	}
}

func TestTuneFullJSONIncludesRun(t *testing.T) {
	input := tuneTestClip(t)
	dir := filepath.Dir(input)
	code, data := captureTune(t, []string{
		input,
		"--json",
		"--metric", "ssim", "--min", "0.5",
		"--samples", "1", "--sample-seconds", "1",
		"--codec", "h264", "--preset", "ultrafast", "--encoder", "software",
		"--output", filepath.Join(dir, "out"), "--workers", "1", "--overwrite", "number",
		"--config", filepath.Join(dir, "ffbatch.json"),
	})
	if code != 0 {
		t.Fatalf("tune exited %d: %s", code, data)
	}
	var document struct {
		ChosenCRF int `json:"chosenCrf"`
		Run       *struct {
			Verified int `json:"verified"`
			Config   struct {
				CRF int `json:"crf"`
			} `json:"config"`
		} `json:"run"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatalf("invalid JSON: %v: %s", err, data)
	}
	if document.Run == nil {
		t.Fatalf("run is missing: %s", data)
	}
	if document.Run.Verified != 1 {
		t.Errorf("verified = %d, want 1: %s", document.Run.Verified, data)
	}
	if document.Run.Config.CRF != document.ChosenCRF {
		t.Errorf("encode CRF %d != chosen CRF %d", document.Run.Config.CRF, document.ChosenCRF)
	}
}
