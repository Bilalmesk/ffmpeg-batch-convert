// Package state persists FFBatch's durable studio state as versioned JSON.
package state

import (
	"errors"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

// Schema is the current on-disk state version.
const Schema = 1

// ErrNewerSchema is returned when the state was written by a newer build.
var ErrNewerSchema = errors.New("state was written by a newer FFBatch")

// WorkKind identifies a queued unit of work.
type WorkKind string

const (
	WorkBatch    WorkKind = "batch"
	WorkWorkflow WorkKind = "workflow"
)

// WorkStatus is the lifecycle of a work item.
type WorkStatus string

const (
	WorkQueued      WorkStatus = "queued"
	WorkRunning     WorkStatus = "running"
	WorkDone        WorkStatus = "done"
	WorkPartial     WorkStatus = "partial"
	WorkFailed      WorkStatus = "failed"
	WorkCanceled    WorkStatus = "canceled"
	WorkInterrupted WorkStatus = "interrupted"
)

// WorkItem is one durable queue/history entry.
type WorkItem struct {
	ID            string           `json:"id"`
	Kind          WorkKind         `json:"kind"`
	Status        WorkStatus       `json:"status"`
	Title         string           `json:"title"`
	CreatedAt     time.Time        `json:"createdAt"`
	StartedAt     *time.Time       `json:"startedAt,omitempty"`
	FinishedAt    *time.Time       `json:"finishedAt,omitempty"`
	RunID         string           `json:"runId,omitempty"`
	WorkflowRunID string           `json:"workflowRunId,omitempty"`
	Error         string           `json:"error,omitempty"`
	Batch         *BatchRequest    `json:"batch,omitempty"`
	Workflow      *WorkflowRequest `json:"workflow,omitempty"`
}

// BatchRequest freezes the exact inputs of a queued batch.
type BatchRequest struct {
	Dir        string        `json:"dir"`
	Files      []string      `json:"files"`
	Config     config.Config `json:"config"`
	SaveConfig bool          `json:"saveConfig,omitempty"`
	FileCount  int           `json:"fileCount,omitempty"`
	Truncated  bool          `json:"truncated,omitempty"`
}

// WorkflowRequest freezes a validated workflow document and its run inputs.
type WorkflowRequest struct {
	Name      string            `json:"name"`
	Workflow  workflow.Workflow `json:"workflow"`
	Input     string            `json:"input"`
	OutputDir string            `json:"outputDir"`
	Overwrite bool              `json:"overwrite,omitempty"`
	KeepWork  bool              `json:"keepWork,omitempty"`
	Vars      map[string]any    `json:"vars,omitempty"`
}

// WatchTarget is the durable part of a watched folder.
type WatchTarget struct {
	ID        string    `json:"id"`
	Dir       string    `json:"dir"`
	Recursive bool      `json:"recursive"`
	Enabled   bool      `json:"enabled"`
	AddedAt   time.Time `json:"addedAt"`
}

// LedgerEntry records a source file that was completed by FFBatch.
type LedgerEntry struct {
	Path string    `json:"path"`
	Size int64     `json:"size"`
	Mod  time.Time `json:"mod"`
}

// WorkflowRun is a live or completed workflow execution.
type WorkflowRun struct {
	ID          string                `json:"id"`
	Workflow    string                `json:"workflow"`
	Status      string                `json:"status"`
	Input       string                `json:"input"`
	OutputDir   string                `json:"outputDir"`
	WorkDir     string                `json:"workDir,omitempty"`
	StartedAt   time.Time             `json:"startedAt"`
	FinishedAt  *time.Time            `json:"finishedAt,omitempty"`
	CurrentStep string                `json:"currentStep,omitempty"`
	Progress    float64               `json:"progress,omitempty"`
	Steps       []workflow.StepReport `json:"steps,omitempty"`
	Log         []engine.LogEntry     `json:"log,omitempty"`
	Error       string                `json:"error,omitempty"`
	Report      *workflow.Report      `json:"report,omitempty"`
}

// WorkflowRunSummary is the small list view of a workflow run.
type WorkflowRunSummary struct {
	ID          string     `json:"id"`
	Workflow    string     `json:"workflow"`
	Status      string     `json:"status"`
	Input       string     `json:"input"`
	OutputDir   string     `json:"outputDir"`
	CurrentStep string     `json:"currentStep,omitempty"`
	Error       string     `json:"error,omitempty"`
	StartedAt   time.Time  `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty"`
	Progress    float64    `json:"progress,omitempty"`
	Score       float64    `json:"score,omitempty"`
}

// Summary returns the list view.
func (r WorkflowRun) Summary() WorkflowRunSummary {
	summary := WorkflowRunSummary{
		ID:          r.ID,
		Workflow:    r.Workflow,
		Status:      r.Status,
		Input:       r.Input,
		OutputDir:   r.OutputDir,
		CurrentStep: r.CurrentStep,
		Error:       r.Error,
		StartedAt:   r.StartedAt,
		FinishedAt:  r.FinishedAt,
		Progress:    r.Progress,
	}
	if r.Report != nil {
		for _, step := range r.Report.Steps {
			if step.Score > 0 {
				summary.Score = step.Score
			}
		}
	}
	return summary
}

// Snapshot is the small state.json document.
type Snapshot struct {
	Schema    int           `json:"schema"`
	SavedAt   time.Time     `json:"savedAt"`
	Paused    bool          `json:"paused"`
	Active    *WorkItem     `json:"active,omitempty"`
	Queue     []WorkItem    `json:"queue"`
	History   []WorkItem    `json:"history"`
	Watch     []WatchTarget `json:"watch,omitempty"`
	Processed []LedgerEntry `json:"processed,omitempty"`
}
