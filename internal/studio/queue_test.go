package studio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

type fakeBatchRunner struct {
	snapshot *engine.RunSnapshot
	done     chan struct{}
	started  int
	eventCh  chan engine.Event
	restored []*engine.RunSnapshot
	active   *engine.RunSummary
}

func newFakeBatchRunner() *fakeBatchRunner {
	return &fakeBatchRunner{
		snapshot: &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1", Status: engine.StatusDone, StartedAt: time.Now()}},
		done:     make(chan struct{}),
	}
}

func (f *fakeBatchRunner) Start(context.Context, config.Config, []string) (*engine.RunSnapshot, error) {
	f.started++
	return f.snapshot, nil
}
func (f *fakeBatchRunner) Cancel(string) error { return nil }
func (f *fakeBatchRunner) Done(string) (<-chan struct{}, bool) {
	return f.done, true
}
func (f *fakeBatchRunner) Snapshot(string) (*engine.RunSnapshot, bool) { return f.snapshot, true }
func (f *fakeBatchRunner) List() []engine.RunSummary                   { return nil }
func (f *fakeBatchRunner) Active() *engine.RunSummary                  { return f.active }
func (f *fakeBatchRunner) Report(string, string) ([]byte, string, error) {
	return nil, "", nil
}
func (f *fakeBatchRunner) Restore(runs []*engine.RunSnapshot) error {
	f.restored = append(f.restored, runs...)
	return nil
}
func (f *fakeBatchRunner) Subscribe() (int, <-chan engine.Event, *engine.RunSnapshot) {
	if f.eventCh == nil {
		return 0, nil, nil
	}
	return 0, f.eventCh, nil
}
func (f *fakeBatchRunner) Unsubscribe(int)                {}
func (f *fakeBatchRunner) Shutdown(context.Context) error { return nil }

func newTestStudio(t *testing.T) *Studio {
	t.Helper()
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{
		Store:     store,
		Batches:   newFakeBatchRunner(),
		Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil }),
		Config:    config.Default,
		Now:       time.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Wait for worker writes before t.TempDir removes the state directory.
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("close test Studio: %v", err)
		}
	})
	return s
}

func batchRequest(t *testing.T, name string) state.BatchRequest {
	t.Helper()
	return state.BatchRequest{Dir: t.TempDir(), Files: []string{filepath.Join(t.TempDir(), name)}, Config: config.Default()}
}

func TestQueueFIFO(t *testing.T) {
	s := newTestStudio(t)
	s.opts.Health = func() error { return errors.New("no ffmpeg") }
	first, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.EnqueueBatch(context.Background(), batchRequest(t, "b.ts"))
	if err != nil {
		t.Fatal(err)
	}
	q := s.Queue()
	if len(q.Queued) != 2 || q.Queued[0].ID != first.Work.ID || q.Queued[1].ID != second.Work.ID {
		t.Fatalf("%+v", q.Queued)
	}
}

func TestEnqueueBatchFreezesFolder(t *testing.T) {
	s := newTestStudio(t)
	s.opts.Health = func() error { return errors.New("no ffmpeg") }
	dir := t.TempDir()
	for _, name := range []string{"a.ts", "b.ts"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	req := state.BatchRequest{Dir: dir, Files: []string{dir}, Config: config.Default()}
	if _, err := s.EnqueueBatch(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	// A file added after enqueue must not be in the frozen work.
	if err := os.WriteFile(filepath.Join(dir, "late.ts"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	q := s.Queue()
	if len(q.Queued) != 1 || len(q.Queued[0].Batch.Files) != 2 || q.Queued[0].Batch.FileCount != 2 {
		t.Fatalf("%+v", q.Queued)
	}
	if q.Queued[0].Title != "Remux · 2 files" {
		t.Fatalf("title: %q", q.Queued[0].Title)
	}
}

func TestQueuedItemDoesNotShowActiveRun(t *testing.T) {
	s := newTestStudio(t)
	s.opts.Health = func() error { return errors.New("no ffmpeg") }
	fake := s.batches.(*fakeBatchRunner)
	fake.active = &engine.RunSummary{ID: "other-run", Status: engine.StatusRunning}
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err != nil {
		t.Fatal(err)
	}
	q := s.Queue()
	if len(q.Queued) != 1 || q.Queued[0].Run != nil {
		t.Fatalf("queued item inherited another run: %+v", q.Queued)
	}
}

func TestHealthGateHoldsQueue(t *testing.T) {
	s := newTestStudio(t)
	s.opts.Health = func() error { return errors.New("ffmpeg missing") }
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err != nil {
		t.Fatal(err)
	}
	q := s.Queue()
	if q.Active != nil || len(q.Queued) != 1 {
		t.Fatalf("queue started without FFmpeg: %+v", q)
	}
	if q.Warning == "" {
		t.Fatal("expected a wait warning")
	}
}

func TestPauseStopsStarting(t *testing.T) {
	s := newTestStudio(t)
	if err := s.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err != nil {
		t.Fatal(err)
	}
	q := s.Queue()
	if q.Active != nil || len(q.Queued) != 1 || !q.Paused {
		t.Fatalf("%+v", q)
	}
}

func TestPromote(t *testing.T) {
	s := newTestStudio(t)
	s.opts.Health = func() error { return errors.New("no ffmpeg") }
	first, _ := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts"))
	second, _ := s.EnqueueBatch(context.Background(), batchRequest(t, "b.ts"))
	if err := s.Promote(second.Work.ID); err != nil {
		t.Fatal(err)
	}
	q := s.Queue()
	if q.Queued[0].ID != second.Work.ID || q.Queued[1].ID != first.Work.ID {
		t.Fatalf("%+v", q.Queued)
	}
}

func TestDeleteQueued(t *testing.T) {
	s := newTestStudio(t)
	s.opts.Health = func() error { return errors.New("no ffmpeg") }
	first, _ := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts"))
	if err := s.DeleteQueued(first.Work.ID); err != nil {
		t.Fatal(err)
	}
	q := s.Queue()
	if len(q.Queued) != 0 || len(q.History) != 1 || q.History[0].Status != state.WorkCanceled {
		t.Fatalf("%+v", q)
	}
}

func TestEnqueueRollsBackOnSaveFailure(t *testing.T) {
	s := newTestStudio(t)
	s.save = func(state.Snapshot) error { return errors.New("disk full") }
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err == nil {
		t.Fatal("expected save failure")
	}
	if q := s.Queue(); len(q.Queued) != 0 {
		t.Fatalf("queue not rolled back: %+v", q)
	}
}

func TestEnqueueRollbackRemovesById(t *testing.T) {
	s := newTestStudio(t)
	s.opts.Health = func() error { return errors.New("no ffmpeg") }
	s.save = func(state.Snapshot) error {
		s.mu.Lock()
		s.queue = append(s.queue, state.WorkItem{ID: "other", Status: state.WorkQueued})
		s.mu.Unlock()
		return errors.New("disk full")
	}
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err == nil {
		t.Fatal("expected save failure")
	}
	q := s.Queue()
	for _, item := range q.Queued {
		if item.Kind == state.WorkBatch {
			t.Fatalf("rolled-back item still queued: %+v", item)
		}
	}
}

func TestFinishSaveFailurePausesQueue(t *testing.T) {
	s := newTestStudio(t)
	s.save = func(state.Snapshot) error { return errors.New("disk full") }
	item := &state.WorkItem{ID: "work-1", Kind: state.WorkBatch, Status: state.WorkRunning}
	s.finish(item, state.WorkDone, "")
	q := s.Queue()
	if !q.Paused || q.Warning == "" {
		t.Fatalf("%+v", q)
	}
}

func TestRetryFromHistory(t *testing.T) {
	s := newTestStudio(t)
	s.opts.Health = func() error { return errors.New("no ffmpeg") }
	s.mu.Lock()
	s.history = append(s.history, state.WorkItem{
		ID: "work-old", Kind: state.WorkBatch, Status: state.WorkFailed,
		Batch: &state.BatchRequest{Dir: t.TempDir(), Files: []string{filepath.Join(t.TempDir(), "a.ts")}, Config: config.Default()},
	})
	s.mu.Unlock()
	if _, err := s.Retry("work-old"); err != nil {
		t.Fatal(err)
	}
	if q := s.Queue(); len(q.Queued) != 1 {
		t.Fatalf("%+v", q)
	}
}
