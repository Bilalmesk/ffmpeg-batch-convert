package studio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
)

func closedChan() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestBatchWorkItemCompletes(t *testing.T) {
	s := newTestStudio(t)
	fake := s.batches.(*fakeBatchRunner)
	fake.snapshot = &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1", Status: engine.StatusDone, StartedAt: time.Now()}}
	fake.done = closedChan()
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		q := s.Queue()
		return len(q.History) == 1 && q.History[0].Status == state.WorkDone
	})
	if got := s.Queue().History[0].RunID; got != "run-1" {
		t.Fatalf("run id: %q", got)
	}
}

func TestBatchPartialStatus(t *testing.T) {
	s := newTestStudio(t)
	fake := s.batches.(*fakeBatchRunner)
	fake.snapshot = &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1", Status: engine.StatusPartial, StartedAt: time.Now()}}
	fake.done = closedChan()
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(s.Queue().History) == 1 })
	if got := s.Queue().History[0].Status; got != state.WorkPartial {
		t.Fatalf("status: %s", got)
	}
}

func TestCanceledBatchMapsToCanceled(t *testing.T) {
	s := newTestStudio(t)
	fake := s.batches.(*fakeBatchRunner)
	fake.snapshot = &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1", Status: engine.StatusCanceled, StartedAt: time.Now()}}
	fake.done = closedChan()
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(s.Queue().History) == 1 })
	if got := s.Queue().History[0].Status; got != state.WorkCanceled {
		t.Fatalf("status: %s", got)
	}
}

func TestBatchFailureContinuesQueue(t *testing.T) {
	s := newTestStudio(t)
	fake := s.batches.(*fakeBatchRunner)
	fake.snapshot = &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1", Status: engine.StatusFailed, StartedAt: time.Now()}}
	fake.done = closedChan()
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "b.ts")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(s.Queue().History) == 2 })
	for _, item := range s.Queue().History {
		if item.Status != state.WorkFailed {
			t.Fatalf("status: %s", item.Status)
		}
	}
}

func TestBatchSnapshotSaveFailurePausesQueue(t *testing.T) {
	s := newTestStudio(t)
	runsDir := filepath.Join(s.store.Dir(), "runs")
	if err := os.RemoveAll(runsDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runsDir, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := s.batches.(*fakeBatchRunner)
	fake.snapshot = &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1", Status: engine.StatusDone, StartedAt: time.Now()}}
	fake.done = closedChan()
	if _, err := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(s.Queue().History) == 1 })
	q := s.Queue()
	if !q.Paused || !strings.Contains(q.Warning, "snapshot") {
		t.Fatalf("snapshot failure not surfaced: %+v", q)
	}
}

func TestSnapshotWarningSurvivesStateSave(t *testing.T) {
	s := newTestStudio(t)
	s.snapshotFailure(errors.New("disk full"))
	if err := s.saveState(); err != nil {
		t.Fatal(err)
	}
	q := s.Queue()
	if !q.Paused {
		t.Fatal("queue resumed after snapshot failure")
	}
	if !strings.Contains(q.Warning, "snapshot") {
		t.Fatalf("snapshot warning cleared by state save: %+v", q)
	}
}

func TestLedgerRecordsDoneAndSkippedOnly(t *testing.T) {
	s := newTestStudio(t)
	mod := time.Unix(100, 0)
	run := &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1"}}
	run.Jobs = []*engine.Job{
		{Input: "D:/a.ts", Status: engine.StatusDone, SizeBytes: 10, SourceMTime: &mod},
		{Input: "D:/b.ts", Status: engine.StatusSkipped, Reason: "output already exists", SizeBytes: 20, SourceMTime: &mod},
		{Input: "D:/c.ts", Status: engine.StatusFailed},
	}
	s.recordLedger(run)
	if !s.ledgerSeen("D:/a.ts", 10, mod) {
		t.Fatal("done job missing")
	}
	if !s.ledgerSeen("D:/b.ts", 20, mod) {
		t.Fatal("skipped job missing")
	}
	if s.ledgerSeen("D:/c.ts", 0, mod) {
		t.Fatal("failed job recorded")
	}
}

func TestLedgerUsesPreRunFingerprint(t *testing.T) {
	s := newTestStudio(t)
	runMod := time.Unix(100, 0)
	run := &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1"}}
	run.Jobs = []*engine.Job{
		{Input: "D:/a.ts", Status: engine.StatusDone, SizeBytes: 10, SourceMTime: &runMod},
	}
	s.recordLedger(run)
	if !s.ledgerSeen("D:/a.ts", 10, runMod) {
		t.Fatal("pre-run fingerprint missing")
	}
	if s.ledgerSeen("D:/a.ts", 10, time.Unix(200, 0)) {
		t.Fatal("changed fingerprint accepted")
	}
}
