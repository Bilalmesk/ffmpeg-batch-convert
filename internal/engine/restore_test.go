package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

func TestPlanMissingInputFailsOnlyThatJob(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.ts")
	if err := os.WriteFile(good, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "gone.ts")
	jobs, _, err := Plan(config.Default(), []string{good, missing})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 {
		t.Fatalf("jobs: %d", len(jobs))
	}
	if jobs[0].Status == StatusFailed || jobs[1].Status != StatusFailed {
		t.Fatalf("statuses: %s %s", jobs[0].Status, jobs[1].Status)
	}
	if !strings.Contains(jobs[1].Error, "no longer available") {
		t.Fatalf("error: %q", jobs[1].Error)
	}
}

func TestEffectiveDurationClampsTrimEnd(t *testing.T) {
	info := &mediainfo.Info{DurationMs: 60_000}
	cfg := config.Default()
	cfg.TrimStart = "00:00:10"
	cfg.TrimEnd = "00:05:00"
	if got := EffectiveDurationMs(cfg, info); got != 50_000 {
		t.Fatalf("got %d", got)
	}
}

func TestDoneUnknownRun(t *testing.T) {
	m := NewManager(ffmpegTool())
	done, ok := m.Done("missing")
	if ok || done != nil {
		t.Fatal("unknown run must not have a channel")
	}
}

func TestRestoreImportsTerminalRuns(t *testing.T) {
	m := NewManager(ffmpegTool())
	now := time.Now()
	snapshot := &RunSnapshot{RunSummary: RunSummary{ID: "run-restored", Status: StatusDone, StartedAt: now}}
	snapshot.Jobs = []*Job{{ID: "job-1", Status: StatusDone}}
	if err := m.Restore([]*RunSnapshot{snapshot}); err != nil {
		t.Fatal(err)
	}
	got, ok := m.Snapshot("run-restored")
	if !ok || got.Status != StatusDone || len(got.Jobs) != 1 {
		t.Fatalf("restored: %+v", got)
	}
	if _, ok := m.Done("run-restored"); !ok {
		t.Fatal("restored run has no done channel")
	}
}

func TestRestoreMarksRunningCanceled(t *testing.T) {
	m := NewManager(ffmpegTool())
	snapshot := &RunSnapshot{RunSummary: RunSummary{ID: "run-running", Status: StatusRunning}}
	snapshot.Jobs = []*Job{{ID: "job-1", Status: StatusRunning}, {ID: "job-2", Status: StatusPending}}
	if err := m.Restore([]*RunSnapshot{snapshot}); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Snapshot("run-running")
	if got.Status != StatusCanceled {
		t.Fatalf("status: %s", got.Status)
	}
	for _, job := range got.Jobs {
		if job.Status != StatusCanceled {
			t.Fatalf("job %s: %s", job.ID, job.Status)
		}
	}
}

func TestDoneClosesAfterRenameRun(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "a.mp4")
	if err := os.WriteFile(input, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Mode = config.ModeRename
	cfg.Format = "ts"
	cfg.Overwrite = config.OverwriteNumbering
	cfg.VerifyOutput = true
	m := NewManager(ffmpegTool())
	snapshot, err := m.Start(context.Background(), cfg, []string{input})
	if err != nil {
		t.Fatal(err)
	}
	done, ok := m.Done(snapshot.ID)
	if !ok {
		t.Fatal("no done channel")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("done did not close")
	}
	final, _ := m.Snapshot(snapshot.ID)
	if final.Status != StatusDone {
		t.Fatalf("status: %s error=%s", final.Status, final.Error)
	}
}

func TestRenameModeRehashesDestination(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "a.mp4")
	if err := os.WriteFile(input, []byte("abcdef"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Mode = config.ModeRename
	cfg.Format = "mkv"
	cfg.HashFiles = true
	cfg.Overwrite = config.OverwriteNumbering
	m := NewManager(ffmpegTool())
	snapshot, err := m.Start(context.Background(), cfg, []string{input})
	if err != nil {
		t.Fatal(err)
	}
	done, _ := m.Done(snapshot.ID)
	<-done
	final, _ := m.Snapshot(snapshot.ID)
	job := final.Jobs[0]
	if job.Status != StatusDone {
		t.Fatalf("status: %s error=%s", job.Status, job.Error)
	}
	if len(job.SourceSHA256) != 64 || job.SourceSHA256 != job.OutputSHA256 {
		t.Fatalf("hashes: source=%q output=%q", job.SourceSHA256, job.OutputSHA256)
	}
}

func TestCSVIncludesExecutedCommand(t *testing.T) {
	run := &RunSnapshot{RunSummary: RunSummary{ID: "run-1", Status: StatusDone}}
	run.Jobs = []*Job{{ID: "job-1", Status: StatusDone, ExecutedCommand: "ffmpeg -i in out"}}
	data, err := runCSV(run)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "executed_command") || !strings.Contains(text, "ffmpeg -i in out") {
		t.Fatalf("csv: %s", text)
	}
}

func ffmpegTool() ffmpeg.Tool { return ffmpeg.Tool{} }
