package studio

import (
	"errors"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

func (s *Studio) restore() error {
	snapshot, warnings, err := s.store.Load()
	if err != nil {
		if errors.Is(err, state.ErrNewerSchema) {
			return err
		}
		return err
	}
	s.warnings = append(s.warnings, warnings...)

	runs, runWarnings, err := s.store.LoadRuns()
	if err != nil {
		return err
	}
	s.warnings = append(s.warnings, runWarnings...)
	terminal := make([]*engine.RunSnapshot, 0, len(runs))
	for _, run := range runs {
		if run == nil {
			continue
		}
		if !run.Status.Terminal() {
			interrupted := s.interruptRun(run)
			_ = s.store.SaveRun(interrupted)
			terminal = append(terminal, interrupted)
			continue
		}
		terminal = append(terminal, run)
	}
	if err := s.batches.Restore(terminal); err != nil {
		return err
	}

	workflowRuns, workflowWarnings, err := s.store.LoadWorkflowRuns()
	if err != nil {
		return err
	}
	s.warnings = append(s.warnings, workflowWarnings...)
	for _, run := range workflowRuns {
		if run == nil {
			continue
		}
		if run.Status == "running" {
			s.interruptWorkflow(run)
			_ = s.store.SaveWorkflowRun(run)
		}
		s.workflowRuns[run.ID] = run
	}

	s.paused = snapshot.Paused
	s.ledger = append([]state.LedgerEntry(nil), snapshot.Processed...)
	s.watchTargets = append([]state.WatchTarget(nil), snapshot.Watch...)
	s.history = append(s.history, snapshot.History...)
	if snapshot.Active != nil {
		item := *snapshot.Active
		item.Status = state.WorkInterrupted
		item.Error = "FFBatch stopped before this item finished"
		now := s.now()
		item.FinishedAt = &now
		s.history = append([]state.WorkItem{item}, s.history...)
	}
	for _, item := range snapshot.Queue {
		item.Status = state.WorkQueued
		s.queue = append(s.queue, item)
	}
	if len(s.history) > 100 {
		s.history = s.history[:100]
	}
	if len(s.queue) > stateQueueLimit {
		s.queue = s.queue[:stateQueueLimit]
	}
	_ = s.saveState()
	return nil
}

func (s *Studio) interruptRun(run *engine.RunSnapshot) *engine.RunSnapshot {
	copy := *run
	copy.Status = engine.StatusCanceled
	copy.Error = "interrupted by restart"
	now := s.now()
	copy.FinishedAt = &now
	copy.Jobs = make([]*engine.Job, 0, len(run.Jobs))
	for _, job := range run.Jobs {
		if job == nil {
			continue
		}
		jobCopy := job.Clone()
		if !jobCopy.Status.Terminal() {
			jobCopy.Status = engine.StatusCanceled
			jobCopy.Stage = ""
			jobCopy.Error = "interrupted by restart"
			jobCopy.FinishedAt = &now
		}
		copy.Jobs = append(copy.Jobs, jobCopy)
	}
	return &copy
}

func (s *Studio) interruptWorkflow(run *state.WorkflowRun) {
	now := s.now()
	run.Status = "interrupted"
	run.Error = "interrupted by restart"
	run.CurrentStep = ""
	run.FinishedAt = &now
	run.Report = &workflow.Report{
		ID:         run.ID,
		Workflow:   run.Workflow,
		Input:      run.Input,
		OutputDir:  run.OutputDir,
		WorkDir:    run.WorkDir,
		Status:     "failed",
		Steps:      run.Steps,
		StartedAt:  run.StartedAt,
		FinishedAt: now,
	}
}
