package studio

import (
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
)

// WorkView is a work item plus the live run/workflow summary.
type WorkView struct {
	state.WorkItem
	Run         *engine.RunSummary        `json:"run,omitempty"`
	WorkflowRun *state.WorkflowRunSummary `json:"workflowRun,omitempty"`
	Position    int                       `json:"position,omitempty"`
}

// QueueSnapshot is the dashboard queue view.
type QueueSnapshot struct {
	Paused  bool       `json:"paused"`
	Warning string     `json:"warning,omitempty"`
	Active  *WorkView  `json:"active,omitempty"`
	Queued  []WorkView `json:"queued"`
	History []WorkView `json:"history"`
}

// EnqueueResult tells the caller whether work started immediately.
type EnqueueResult struct {
	Work WorkView            `json:"work"`
	Run  *engine.RunSnapshot `json:"run,omitempty"`
}
