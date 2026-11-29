package studio

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

func TestRestoreQueuedWork(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(state.Snapshot{Queue: []state.WorkItem{{
		ID: "work-1", Kind: state.WorkBatch, Status: state.WorkQueued,
		Batch: &state.BatchRequest{Dir: "D:/in", Files: []string{"D:/in/a.ts"}, Config: config.Default()},
	}}}); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Store: store, Batches: newFakeBatchRunner(), Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }), Config: config.Default})
	if err != nil {
		t.Fatal(err)
	}
	if q := s.Queue(); len(q.Queued) != 1 || q.Queued[0].ID != "work-1" {
		t.Fatalf("%+v", q)
	}
}

func TestRestoreInterruptsRunningBatch(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(state.Snapshot{Active: &state.WorkItem{ID: "work-1", Kind: state.WorkBatch, Status: state.WorkRunning}}); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Store: store, Batches: newFakeBatchRunner(), Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }), Config: config.Default})
	if err != nil {
		t.Fatal(err)
	}
	q := s.Queue()
	if len(q.History) != 1 || q.History[0].Status != state.WorkInterrupted {
		t.Fatalf("%+v", q)
	}
}

func TestRestoreRunningRunSnapshot(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1", Status: engine.StatusRunning, StartedAt: time.Now()}}
	run.Jobs = []*engine.Job{{ID: "job-1", Status: engine.StatusRunning}}
	if err := store.SaveRun(run); err != nil {
		t.Fatal(err)
	}
	fake := newFakeBatchRunner()
	s, err := New(Options{Store: store, Batches: fake, Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }), Config: config.Default})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.restored) != 1 || fake.restored[0].Status != engine.StatusCanceled {
		t.Fatalf("restored: %+v", fake.restored)
	}
	if fake.restored[0].Jobs[0].Status != engine.StatusCanceled {
		t.Fatalf("job: %+v", fake.restored[0].Jobs[0])
	}
	_ = s
}

func TestRestoreInterruptsRunningWorkflow(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := &state.WorkflowRun{ID: "wfrun-1", Workflow: "demo", Status: "running", StartedAt: time.Now()}
	if err := store.SaveWorkflowRun(run); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Store: store, Batches: newFakeBatchRunner(), Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }), Config: config.Default})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s.WorkflowRun("wfrun-1")
	if !ok || got.Status != "interrupted" || got.Report == nil || got.Report.Status != "failed" {
		t.Fatalf("%+v", got)
	}
}

func TestRestoreWatchTargetsAndLedger(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.ts")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(file)
	store, err := state.New(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(state.Snapshot{
		Watch:     []state.WatchTarget{{ID: "watch-1", Dir: dir, Enabled: true}},
		Processed: []state.LedgerEntry{{Path: file, Size: info.Size(), Mod: info.ModTime()}},
	}); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Store: store, Batches: newFakeBatchRunner(), Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }), Config: config.Default})
	if err != nil {
		t.Fatal(err)
	}
	if !s.ledgerSeen(file, info.Size(), info.ModTime()) {
		t.Fatal("ledger not restored")
	}
	status := s.Watch()
	if len(status.Targets) != 1 || status.Targets[0].ID != "watch-1" {
		t.Fatalf("%+v", status.Targets)
	}
}

func TestClosePersistsQueue(t *testing.T) {
	dir := t.TempDir()
	store, err := state.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{Store: store, Batches: newFakeBatchRunner(), Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }), Config: config.Default})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(Options{Store: store, Batches: newFakeBatchRunner(), Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }), Config: config.Default})
	if err != nil {
		t.Fatal(err)
	}
	if q := reopened.Queue(); len(q.Queued) != 1 {
		t.Fatalf("%+v", q)
	}
}

func TestStudioSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	store, err := state.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := New(Options{Store: store, Batches: newFakeBatchRunner(), Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }), Config: config.Default})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	queued, err := first.EnqueueBatch(context.Background(), batchRequest(t, "a.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	second, err := New(Options{Store: store, Batches: newFakeBatchRunner(), Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }), Config: config.Default})
	if err != nil {
		t.Fatal(err)
	}
	q := second.Queue()
	if !q.Paused || len(q.Queued) != 1 || q.Queued[0].ID != queued.Work.ID {
		t.Fatalf("%+v", q)
	}
}

func TestStudioRunsBatchWithRealFFmpeg(t *testing.T) {
	cfg := config.Default()
	tool, err := ffmpeg.Locate(cfg.FFmpegPath, cfg.FFprobePath)
	if err != nil {
		t.Skip("ffmpeg not available")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "a.mkv")
	cmd := exec.Command(tool.FFmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=10", "-t", "1",
		"-c:v", "libx264", "-preset", "ultrafast", input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate clip: %v: %s", err, out)
	}
	store, err := state.New(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	manager := engine.NewManager(tool)
	s, err := New(Options{
		Store: store, Batches: manager,
		Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }),
		Tool:      tool, Config: config.Default, WatchInterval: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	batchCfg := config.Default()
	batchCfg.Mode = config.ModeRemux
	batchCfg.Format = "mp4"
	batchCfg.OutputDir = filepath.Join(dir, "out")
	batchCfg.Workers = 1
	if _, err := s.EnqueueBatch(context.Background(), state.BatchRequest{Dir: dir, Files: []string{input}, Config: batchCfg}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, func() bool {
		q := s.Queue()
		return len(q.History) == 1 && q.History[0].Status == state.WorkDone
	})
	if _, err := os.Stat(filepath.Join(dir, "out", "a.mp4")); err != nil {
		t.Fatalf("output missing: %v", err)
	}
}
