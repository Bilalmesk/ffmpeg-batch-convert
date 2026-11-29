package studio

import (
	"context"
	"errors"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

var (
	// ErrQueueFull means the durable queue reached its cap.
	ErrQueueFull = errors.New("queue is full")
	// ErrWorkNotFound means no queued or historical item has that id.
	ErrWorkNotFound = errors.New("work item not found")
)

// BatchRunner is the subset of engine.Manager the studio needs.
type BatchRunner interface {
	Start(context.Context, config.Config, []string) (*engine.RunSnapshot, error)
	Cancel(string) error
	Done(string) (<-chan struct{}, bool)
	Snapshot(string) (*engine.RunSnapshot, bool)
	List() []engine.RunSummary
	Active() *engine.RunSummary
	Report(string, string) ([]byte, string, error)
	Restore([]*engine.RunSnapshot) error
	Subscribe() (int, <-chan engine.Event, *engine.RunSnapshot)
	Unsubscribe(int)
	Shutdown(context.Context) error
}

// WorkflowRunner runs one typed workflow.
type WorkflowRunner interface {
	Run(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error)
}

// WorkflowRunnerFunc adapts workflow.Run.
type WorkflowRunnerFunc func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error)

// Run satisfies WorkflowRunner.
func (f WorkflowRunnerFunc) Run(ctx context.Context, wf workflow.Workflow, opts workflow.Options) (*workflow.Report, error) {
	return f(ctx, wf, opts)
}
