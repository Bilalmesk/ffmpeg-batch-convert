package tune

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/quality"
)

func TestSamplePositions(t *testing.T) {
	tests := []struct {
		name     string
		duration int64
		seconds  float64
		count    int
		want     []int64
	}{
		{"short", 5000, 8, 3, []int64{0}},
		{"exact fit", 16000, 8, 3, []int64{0}},
		{"long", 120000, 8, 3, []int64{16000, 56000, 96000}},
		{"one sample", 120000, 8, 1, []int64{56000}},
		{"empty", 0, 8, 3, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := samplePositions(test.duration, test.seconds, test.count)
			if len(got) != len(test.want) {
				t.Fatalf("positions = %v, want %v", got, test.want)
			}
			for i := range got {
				if got[i] != test.want[i] {
					t.Fatalf("positions = %v, want %v", got, test.want)
				}
			}
		})
	}
}

func TestSamplePositionsDeduplicate(t *testing.T) {
	got := samplePositions(20000, 8, 10)
	seen := make(map[int64]bool, len(got))
	for _, position := range got {
		if seen[position] {
			t.Fatalf("duplicate position %d in %v", position, got)
		}
		seen[position] = true
	}
}

func tuneTestTool(t *testing.T) ffmpeg.Tool {
	t.Helper()
	tool, err := ffmpeg.Locate("", "")
	if err != nil {
		t.Skip("ffmpeg not available")
	}
	return tool
}

func tuneTestClip(t *testing.T, tool ffmpeg.Tool, seconds int, gop int) (string, *mediainfo.Info) {
	t.Helper()
	dir := t.TempDir()
	input := filepath.Join(dir, "in.mkv")
	cmd := exec.Command(tool.FFmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10", "-t", strconv.Itoa(seconds),
		"-c:v", "libx264", "-preset", "ultrafast", "-g", strconv.Itoa(gop), "-pix_fmt", "yuv420p", input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate clip: %v: %s", err, out)
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := mediainfo.Probe(probeCtx, tool.FFprobe, input)
	if err != nil {
		t.Fatal(err)
	}
	return input, info
}

func tuneTestWork(t *testing.T) string {
	t.Helper()
	work := filepath.Join(t.TempDir(), "samples")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	return work
}

func TestExtractSamples(t *testing.T) {
	tool := tuneTestTool(t)
	input, info := tuneTestClip(t, tool, 2, 10)
	samples, err := extractSamples(context.Background(),
		Options{Input: input, Samples: 1, SampleSeconds: 1, Tool: tool}, info, info.DurationMs, 0, tuneTestWork(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 1 || samples[0].Info == nil || samples[0].DurationMs <= 0 {
		t.Fatalf("%+v", samples)
	}
	if samples[0].DurationMs < 1800 {
		t.Fatalf("short file sample = %dms, want the whole ~2s clip", samples[0].DurationMs)
	}
	if _, err := os.Stat(samples[0].Path); err != nil {
		t.Fatal(err)
	}
}

func TestExtractSamplesShortCoversWholeFile(t *testing.T) {
	tool := tuneTestTool(t)
	input, info := tuneTestClip(t, tool, 12, 10)
	samples, err := extractSamples(context.Background(),
		Options{Input: input, Samples: 3, SampleSeconds: 8, Tool: tool}, info, info.DurationMs, 0, tuneTestWork(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 1 {
		t.Fatalf("samples = %d, want one short-file sample", len(samples))
	}
	if samples[0].DurationMs < 11000 {
		t.Fatalf("sample = %dms, want the whole ~12s file", samples[0].DurationMs)
	}
}

func tuneFirstFrameMD5(t *testing.T, tool ffmpeg.Tool, path string) string {
	t.Helper()
	out, err := exec.Command(tool.FFmpeg, "-v", "error", "-i", path, "-frames:v", "1", "-f", "md5", "-").Output()
	if err != nil {
		t.Fatalf("hash first frame of %s: %v", path, err)
	}
	text := strings.TrimSpace(string(out))
	if index := strings.Index(text, "MD5="); index >= 0 {
		return strings.TrimSpace(text[index+4:])
	}
	t.Fatalf("no MD5 in ffmpeg output: %q", text)
	return ""
}

func tuneFrameMD5At(t *testing.T, tool ffmpeg.Tool, path string, startMs int64) string {
	t.Helper()
	out, err := exec.Command(tool.FFmpeg, "-v", "error",
		"-ss", fmt.Sprintf("%.3f", float64(startMs)/1000), "-i", path,
		"-frames:v", "1", "-f", "md5", "-").Output()
	if err != nil {
		t.Fatalf("hash frame at %dms of %s: %v", startMs, path, err)
	}
	text := strings.TrimSpace(string(out))
	if index := strings.Index(text, "MD5="); index >= 0 {
		return strings.TrimSpace(text[index+4:])
	}
	t.Fatalf("no MD5 in ffmpeg output: %q", text)
	return ""
}

func TestExtractSamplesSparseKeyframesUseActualStart(t *testing.T) {
	tool := tuneTestTool(t)
	input, info := tuneTestClip(t, tool, 20, 1000)
	samples, err := extractSamples(context.Background(),
		Options{Input: input, Samples: 1, SampleSeconds: 2, Tool: tool}, info, info.DurationMs, 0, tuneTestWork(t))
	if err != nil {
		t.Fatal(err)
	}
	if samples[0].StartMs != 0 {
		t.Fatalf("start = %dms, want the actual keyframe at 0", samples[0].StartMs)
	}
	if samples[0].DurationMs < 1000 || samples[0].DurationMs > 3000 {
		t.Fatalf("sample = %dms, want a bounded ~2s window", samples[0].DurationMs)
	}
	sourceHash := tuneFirstFrameMD5(t, tool, input)
	sampleHash := tuneFirstFrameMD5(t, tool, samples[0].Path)
	if sourceHash != sampleHash {
		t.Fatalf("sample starts on a different frame: source %s, sample %s", sourceHash, sampleHash)
	}
}

func TestExtractSamplesMergesRepeatedKeyframes(t *testing.T) {
	tool := tuneTestTool(t)
	input, info := tuneTestClip(t, tool, 20, 1000)
	samples, err := extractSamples(context.Background(),
		Options{Input: input, Samples: 3, SampleSeconds: 1, Tool: tool}, info, info.DurationMs, 0, tuneTestWork(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 1 || samples[0].StartMs != 0 {
		t.Fatalf("samples = %+v, want one merged window at keyframe 0", samples)
	}
}

func TestExtractSamplesAudioFirstStream(t *testing.T) {
	tool := tuneTestTool(t)
	video, _ := tuneTestClip(t, tool, 20, 10)
	dir := filepath.Dir(video)
	audio := filepath.Join(dir, "audio.wav")
	if out, err := exec.Command(tool.FFmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=20", "-c:a", "pcm_s16le", audio).CombinedOutput(); err != nil {
		t.Fatalf("generate audio: %v: %s", err, out)
	}
	input := filepath.Join(dir, "audio-first.mkv")
	if out, err := exec.Command(tool.FFmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-i", audio, "-i", video, "-map", "0:a", "-map", "1:v",
		"-c:a", "aac", "-c:v", "copy", "-shortest", input).CombinedOutput(); err != nil {
		t.Fatalf("mux audio-first clip: %v: %s", err, out)
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := mediainfo.Probe(probeCtx, tool.FFprobe, input)
	if err != nil {
		t.Fatal(err)
	}
	if info.Video == nil || info.Video.Index == 0 {
		t.Skip("the muxer did not place video after audio")
	}
	samples, err := extractSamples(context.Background(),
		Options{Input: input, Samples: 1, SampleSeconds: 1, Tool: tool}, info, info.DurationMs, 0, tuneTestWork(t))
	if err != nil {
		t.Fatal(err)
	}
	if samples[0].StartMs < 8500 || samples[0].StartMs > 10500 {
		t.Fatalf("start = %dms, want a keyframe near 9.5s", samples[0].StartMs)
	}
}

func TestExtractSamplesContainerStartTime(t *testing.T) {
	tool := tuneTestTool(t)
	dense, _ := tuneTestClip(t, tool, 20, 10)
	dir := filepath.Dir(dense)
	input := filepath.Join(dir, "start-time.ts")
	if out, err := exec.Command(tool.FFmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-i", dense, "-c", "copy", "-f", "mpegts", input).CombinedOutput(); err != nil {
		t.Fatalf("build transport stream: %v: %s", err, out)
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := mediainfo.Probe(probeCtx, tool.FFprobe, input)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := containerStartMs(context.Background(), tool, input)
	if err != nil {
		t.Fatal(err)
	}
	if origin == 0 {
		t.Skip("this muxer wrote a zero start_time")
	}
	samples, err := extractSamples(context.Background(),
		Options{Input: input, Samples: 1, SampleSeconds: 1, Tool: tool}, info, info.DurationMs, 0, tuneTestWork(t))
	if err != nil {
		t.Fatal(err)
	}
	if samples[0].StartMs != 9000 && samples[0].StartMs != 10000 {
		t.Fatalf("start = %dms with start_time %dms, want content-relative 9-10s", samples[0].StartMs, origin)
	}
	if got, want := tuneFirstFrameMD5(t, tool, samples[0].Path), tuneFrameMD5At(t, tool, input, samples[0].StartMs); got != want {
		t.Fatalf("sample frame %s != source frame %s", got, want)
	}
}

func TestExtractSamplesTrimWithoutKeyframeFails(t *testing.T) {
	tool := tuneTestTool(t)
	input, info := tuneTestClip(t, tool, 20, 1000)
	cfg := config.Default()
	cfg.TrimStart = "00:00:10"
	duration := cfg.EffectiveDurationMs(info.DurationMs)
	_, err := extractSamples(context.Background(),
		Options{Input: input, Config: cfg, Samples: 1, SampleSeconds: 1, Tool: tool},
		info, duration, 10000, tuneTestWork(t))
	if err == nil || !strings.Contains(err.Error(), "no keyframe") {
		t.Fatalf("err = %v, want a no-keyframe error", err)
	}
}

func TestExtractSamplesUsesTrimOffset(t *testing.T) {
	tool := tuneTestTool(t)
	input, info := tuneTestClip(t, tool, 20, 10)
	cfg := config.Default()
	cfg.TrimStart = "00:00:10"
	duration := cfg.EffectiveDurationMs(info.DurationMs)
	if duration != 10000 {
		t.Fatalf("effective duration = %dms, want 10000", duration)
	}
	samples, err := extractSamples(context.Background(),
		Options{Input: input, Config: cfg, Samples: 1, SampleSeconds: 2, Tool: tool}, info, duration, 10000, tuneTestWork(t))
	if err != nil {
		t.Fatal(err)
	}
	if samples[0].StartMs != 14000 {
		t.Fatalf("start = %dms, want source-relative 14000", samples[0].StartMs)
	}
	if samples[0].DurationMs < 1000 || samples[0].DurationMs > 3000 {
		t.Fatalf("sample = %dms, want ~2s", samples[0].DurationMs)
	}
}

func TestSearchHonoursTrimStart(t *testing.T) {
	tool := tuneTestTool(t)
	input, _ := tuneTestClip(t, tool, 20, 10)
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h264"
	cfg.Encoder = "software"
	cfg.Preset = "ultrafast"
	cfg.TrimStart = "00:00:10"
	report, err := Search(context.Background(), Options{
		Input: input, Config: cfg, Metric: quality.MetricSSIM, Target: 0.5,
		Samples: 1, SampleSeconds: 1, MinCRF: 36, MaxCRF: 36,
		Tool: tool, WorkDir: filepath.Join(t.TempDir(), "work"), KeepSamples: true,
		Encoders: map[string]bool{}, Usable: map[string]bool{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Samples) != 1 {
		t.Fatalf("samples = %d, want 1", len(report.Samples))
	}
	if report.Samples[0].StartMs < 10000 || report.Samples[0].StartMs > 20000 {
		t.Fatalf("sample start = %dms, want inside the trimmed range", report.Samples[0].StartMs)
	}
	if report.ChosenCRF != 36 {
		t.Fatalf("chosen CRF = %d, want 36", report.ChosenCRF)
	}
	if len(report.Warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", report.Warnings)
	}
}
