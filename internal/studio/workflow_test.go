package studio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

func workflowRequest(t *testing.T) state.WorkflowRequest {
	t.Helper()
	dir := t.TempDir()
	input := filepath.Join(dir, "a.mkv")
	if err := os.WriteFile(input, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	return state.WorkflowRequest{
		Name: "demo",
		Workflow: workflow.Workflow{
			Schema: workflow.Schema,
			Name:   "demo",
			Steps:  []workflow.Step{{ID: "probe", Type: "probe"}},
		},
		Input:     input,
		OutputDir: filepath.Join(dir, "out"),
	}
}

func TestWorkflowWorkItemStreamsSteps(t *testing.T) {
	s := newTestStudio(t)
	s.flows = WorkflowRunnerFunc(func(_ context.Context, _ workflow.Workflow, opts workflow.Options) (*workflow.Report, error) {
		opts.OnEvent(workflow.Event{Kind: "started"})
		opts.OnEvent(workflow.Event{Kind: "step.started", StepID: "probe", StepType: "probe"})
		opts.OnProgress("probe", ffmpeg.Progress{Percent: 50})
		opts.OnEvent(workflow.Event{Kind: "step.finished", StepID: "probe", StepType: "probe", Status: "done"})
		return &workflow.Report{ID: "wf-1", Status: "done", Steps: []workflow.StepReport{{ID: "probe", Type: "probe", Status: "done"}}}, nil
	})
	if _, err := s.EnqueueWorkflow(context.Background(), workflowRequest(t)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(s.Queue().History) == 1 })
	history := s.Queue().History[0]
	if history.Status != state.WorkDone {
		t.Fatalf("status: %s error=%s", history.Status, history.Error)
	}
	run, ok := s.WorkflowRun(history.WorkflowRunID)
	if !ok {
		t.Fatal("workflow snapshot missing")
	}
	if run.Status != "done" || len(run.Steps) != 1 || run.Steps[0].ID != "probe" {
		t.Fatalf("%+v", run)
	}
}

func TestWorkflowFailureMapsToFailed(t *testing.T) {
	s := newTestStudio(t)
	s.flows = WorkflowRunnerFunc(func(_ context.Context, _ workflow.Workflow, opts workflow.Options) (*workflow.Report, error) {
		opts.OnEvent(workflow.Event{Kind: "step.failed", StepID: "probe", StepType: "probe", Error: "boom"})
		return &workflow.Report{ID: "wf-1", Status: "failed", Steps: []workflow.StepReport{{ID: "probe", Status: "failed", Error: "boom"}}}, errors.New("boom")
	})
	if _, err := s.EnqueueWorkflow(context.Background(), workflowRequest(t)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(s.Queue().History) == 1 })
	if got := s.Queue().History[0].Status; got != state.WorkFailed {
		t.Fatalf("status: %s", got)
	}
}

func TestCanceledWorkflowMapsToCanceled(t *testing.T) {
	s := newTestStudio(t)
	defer s.Close(context.Background())
	s.flows = WorkflowRunnerFunc(func(ctx context.Context, _ workflow.Workflow, _ workflow.Options) (*workflow.Report, error) {
		<-ctx.Done()
		return &workflow.Report{ID: "wf-1", Status: "canceled"}, ctx.Err()
	})
	if _, err := s.EnqueueWorkflow(context.Background(), workflowRequest(t)); err != nil {
		t.Fatal(err)
	}
	var id string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		q := s.Queue()
		if q.Active != nil && q.Active.WorkflowRunID != "" {
			id = q.Active.WorkflowRunID
			break
		}
		if q.Active == nil && len(q.History) > 0 {
			t.Fatalf("workflow finished before cancel: %+v", q.History)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if id == "" {
		t.Fatalf("workflow never became active: %+v", s.Queue())
	}
	if err := s.CancelWorkflowRun(id); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if q := s.Queue(); len(q.History) == 1 {
			if got := q.History[0].Status; got != state.WorkCanceled {
				t.Fatalf("status: %s", got)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("history not written: %+v", s.Queue())
}

func TestStudioForwardsRunEvents(t *testing.T) {
	s := newTestStudio(t)
	fake := s.batches.(*fakeBatchRunner)
	fake.eventCh = make(chan engine.Event, 1)
	s.flows = WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) {
		return &workflow.Report{Status: "done"}, nil
	})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	id, events := s.Subscribe()
	defer s.Unsubscribe(id)
	fake.eventCh <- engine.Event{Type: "run.started", Run: &engine.RunSummary{ID: "run-1", Status: engine.StatusRunning}}
	select {
	case event := <-events:
		if event.Type != "run.started" || event.Run == nil || event.Run.ID != "run-1" {
			t.Fatalf("%+v", event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("event not forwarded")
	}
}
