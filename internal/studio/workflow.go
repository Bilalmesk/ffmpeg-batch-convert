package studio

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

func (s *Studio) executeWorkflow(item *state.WorkItem) {
	req := item.Workflow
	if req == nil {
		s.finish(item, state.WorkFailed, "workflow request is missing")
		return
	}
	info, statErr := os.Stat(req.Input)
	id := s.newID("wfrun")
	run := &state.WorkflowRun{
		ID:        id,
		Workflow:  req.Workflow.Name,
		Status:    "running",
		Input:     req.Input,
		OutputDir: req.OutputDir,
		StartedAt: s.now(),
	}
	runCtx, cancel := context.WithCancel(s.ctx)
	s.mu.Lock()
	item.WorkflowRunID = id
	s.activeCancel = cancel
	s.workflowRuns[id] = run
	if len(s.workflowRuns) > 100 {
		var oldestID string
		var oldest time.Time
		for key, candidate := range s.workflowRuns {
			if oldestID == "" || candidate.StartedAt.Before(oldest) {
				oldestID = key
				oldest = candidate.StartedAt
			}
		}
		delete(s.workflowRuns, oldestID)
	}
	s.mu.Unlock()
	defer cancel()
	s.saveWorkflowRun(run)

	cfg := s.opts.Config()
	encoders, encoderErr := s.opts.Tool.Encoders(runCtx)
	if encoderErr != nil {
		s.opts.Logf("warn", "encoder detection failed; using software: "+encoderErr.Error())
	}
	usable := ffmpeg.ProbeUsable(runCtx, s.opts.Tool, encoders)
	opts := workflow.Options{
		Input:     req.Input,
		OutputDir: req.OutputDir,
		Overwrite: req.Overwrite,
		KeepWork:  req.KeepWork,
		Vars:      req.Vars,
		ToolPaths: cfg.Tools,
		FFmpeg:    s.opts.Tool,
		Encoders:  encoders,
		Usable:    usable,
		RunID:     id,
		Log: func(level, message string) {
			s.appendWorkflowLog(run, level, message)
		},
		OnEvent: func(event workflow.Event) {
			s.applyWorkflowEvent(run, event)
		},
		OnProgress: func(stepID string, progress ffmpeg.Progress) {
			s.applyWorkflowProgress(run, stepID, progress)
		},
	}
	report, err := s.flows.Run(runCtx, req.Workflow, opts)

	status := "failed"
	errText := ""
	if report != nil {
		status = report.Status
	}
	if err != nil {
		if runCtx.Err() != nil {
			status = "canceled"
		}
		if errText == "" {
			errText = err.Error()
		}
	}
	if report == nil && runCtx.Err() != nil {
		status = "canceled"
	}

	s.mu.Lock()
	finished := s.now()
	run.Status = status
	run.FinishedAt = &finished
	run.Error = errText
	run.CurrentStep = ""
	run.Progress = 100
	if report != nil {
		run.Report = report
	}
	s.mu.Unlock()
	s.saveWorkflowRun(run)
	s.emit(Event{Type: "workflow.finished", Workflow: s.workflowSnapshot(id)})

	if statErr == nil && (status == "done" || status == "partial") && s.inputUnderWatch(req.Input) {
		s.mu.Lock()
		s.ledger = append(s.ledger, state.LedgerEntry{Path: req.Input, Size: info.Size(), Mod: info.ModTime()})
		if len(s.ledger) > 20_000 {
			s.ledger = s.ledger[len(s.ledger)-20_000:]
		}
		s.mu.Unlock()
	}

	s.finish(item, workStatusForWorkflow(status), errText)
}

func (s *Studio) inputUnderWatch(path string) bool {
	clean := filepath.Clean(path)
	s.mu.Lock()
	targets := append([]state.WatchTarget(nil), s.watchTargets...)
	s.mu.Unlock()
	for _, target := range targets {
		root := filepath.Clean(target.Dir)
		if filepath.Dir(clean) == root {
			return true
		}
		if target.Recursive {
			if rel, err := filepath.Rel(root, clean); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

func workStatusForWorkflow(status string) state.WorkStatus {
	switch status {
	case "done":
		return state.WorkDone
	case "partial":
		return state.WorkPartial
	case "canceled":
		return state.WorkCanceled
	default:
		return state.WorkFailed
	}
}

func (s *Studio) applyWorkflowEvent(run *state.WorkflowRun, event workflow.Event) {
	s.mu.Lock()
	if event.StepID != "" {
		run.CurrentStep = event.StepID
	}
	switch event.Kind {
	case "started":
		run.Status = "running"
	case "step.started":
		run.Steps = append(run.Steps, workflow.StepReport{
			ID: event.StepID, Type: event.StepType, Status: "running", StartedAt: event.At,
		})
	case "step.finished", "step.skipped", "step.failed":
		status := "done"
		if event.Kind == "step.skipped" {
			status = "skipped"
		} else if event.Kind == "step.failed" {
			status = "failed"
		}
		index := -1
		for i := len(run.Steps) - 1; i >= 0; i-- {
			if run.Steps[i].ID == event.StepID {
				index = i
				break
			}
		}
		if index < 0 {
			run.Steps = append(run.Steps, workflow.StepReport{ID: event.StepID, Type: event.StepType, StartedAt: event.At})
			index = len(run.Steps) - 1
		}
		run.Steps[index].Status = status
		run.Steps[index].Output = event.Output
		run.Steps[index].Path = event.Path
		run.Steps[index].Manifest = event.Manifest
		run.Steps[index].Score = event.Score
		run.Steps[index].Error = event.Error
		if !event.At.IsZero() {
			run.Steps[index].FinishedAt = event.At
		} else {
			run.Steps[index].FinishedAt = s.now()
		}
	case "finished":
		if event.Report != nil {
			run.Report = event.Report
			run.Status = event.Report.Status
		}
	}
	level := "info"
	if event.Kind == "step.failed" {
		level = "error"
	}
	message := event.Kind
	if event.StepID != "" {
		message += " " + event.StepID
	}
	if event.Error != "" {
		message += ": " + event.Error
	}
	run.Log = append(run.Log, engineLog(level, message, s.now()))
	s.mu.Unlock()

	s.saveWorkflowRun(run)
	view := s.workflowSnapshot(run.ID)
	s.emit(Event{Type: "workflow.step", Workflow: view})
}

func (s *Studio) applyWorkflowProgress(run *state.WorkflowRun, stepID string, progress ffmpeg.Progress) {
	s.mu.Lock()
	run.CurrentStep = stepID
	run.Progress = progress.Percent
	last := s.workflowProgressAt[run.ID]
	save := s.now().Sub(last) >= time.Second || progress.Percent >= 100
	if save {
		s.workflowProgressAt[run.ID] = s.now()
	}
	view := *run
	view.Steps = append([]workflow.StepReport(nil), run.Steps...)
	view.Log = append([]engine.LogEntry(nil), run.Log...)
	s.mu.Unlock()
	if save {
		s.saveWorkflowRun(&view)
	}
	s.emit(Event{Type: "workflow.progress", Workflow: &view})
}

func (s *Studio) appendWorkflowLog(run *state.WorkflowRun, level, message string) {
	s.mu.Lock()
	run.Log = append(run.Log, engineLog(level, message, s.now()))
	if len(run.Log) > 500 {
		run.Log = append([]engine.LogEntry(nil), run.Log[len(run.Log)-500:]...)
	}
	s.mu.Unlock()
	s.emit(Event{Type: "workflow.log", Level: level, Message: message})
}

func engineLog(level, message string, at time.Time) engine.LogEntry {
	return engine.LogEntry{At: at, Level: level, Message: message}
}

func (s *Studio) saveWorkflowRun(run *state.WorkflowRun) {
	s.mu.Lock()
	copy := *run
	copy.Steps = append([]workflow.StepReport(nil), run.Steps...)
	copy.Log = append([]engine.LogEntry(nil), run.Log...)
	s.mu.Unlock()
	if err := s.store.SaveWorkflowRun(&copy); err != nil {
		s.opts.Logf("warn", "save workflow snapshot: "+err.Error())
		s.snapshotFailure(err)
	}
}

// WorkflowRuns returns persisted workflow summaries newest-first.
func (s *Studio) WorkflowRuns() []state.WorkflowRunSummary {
	s.mu.Lock()
	runs := make([]state.WorkflowRun, 0, len(s.workflowRuns))
	for _, run := range s.workflowRuns {
		copy := *run
		copy.Steps = append([]workflow.StepReport(nil), run.Steps...)
		copy.Log = append([]engine.LogEntry(nil), run.Log...)
		runs = append(runs, copy)
	}
	s.mu.Unlock()
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].StartedAt.After(runs[j].StartedAt) })
	out := make([]state.WorkflowRunSummary, 0, len(runs))
	for _, run := range runs {
		out = append(out, run.Summary())
	}
	return out
}

// WorkflowRun returns one workflow snapshot.
func (s *Studio) WorkflowRun(id string) (*state.WorkflowRun, bool) {
	run := s.workflowSnapshot(id)
	return run, run != nil
}

// WorkflowRunReport renders the final or synthetic report.
func (s *Studio) WorkflowRunReport(id string) ([]byte, string, error) {
	run := s.workflowSnapshot(id)
	if run == nil {
		return nil, "", ErrWorkNotFound
	}
	var payload any = run
	if run.Report != nil {
		payload = run.Report
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, "", err
	}
	return append(data, '\n'), fmt.Sprintf("ffbatch-%s.json", id), nil
}

// CancelWorkflowRun cancels the active workflow run with this id.
func (s *Studio) CancelWorkflowRun(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil || s.active.WorkflowRunID != id {
		return ErrWorkNotFound
	}
	if s.activeCancel != nil {
		s.activeCancel()
	}
	return nil
}
