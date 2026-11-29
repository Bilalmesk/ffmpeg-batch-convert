package studio

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

// WorkflowInfo is the dashboard list entry for a built-in or user workflow.
type WorkflowInfo struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	StepCount   int             `json:"stepCount"`
	Source      string          `json:"source"`
	Editable    bool            `json:"editable"`
	Error       string          `json:"error,omitempty"`
	Steps       []workflow.Step `json:"steps,omitempty"`
}

// WorkflowFiles lists built-ins plus user workflows.
func (s *Studio) WorkflowFiles() ([]WorkflowInfo, error) {
	builtins := workflow.Builtins()
	reserved := make(map[string]bool, len(builtins))
	out := make([]WorkflowInfo, 0, len(builtins)+4)
	for _, wf := range builtins {
		reserved[wf.Name] = true
		out = append(out, WorkflowInfo{
			Name: wf.Name, Description: wf.Description, StepCount: len(wf.Steps),
			Source: "builtin", Editable: false, Steps: wf.Steps,
		})
	}
	users, err := s.store.ListWorkflows()
	if err != nil {
		return nil, err
	}
	for _, file := range users {
		info := WorkflowInfo{Name: file.Name, Source: "user", Editable: true}
		if reserved[file.Name] {
			info.Error = "name is reserved by a built-in workflow"
		}
		if file.Err != nil {
			info.Error = file.Err.Error()
		} else {
			info.Description = file.Workflow.Description
			info.StepCount = len(file.Workflow.Steps)
			info.Steps = file.Workflow.Steps
		}
		out = append(out, info)
	}
	return out, nil
}

// ReadWorkflow returns a built-in or user workflow and its JSON.
func (s *Studio) ReadWorkflow(name string) (workflow.Workflow, []byte, error) {
	if wf, ok := workflow.Builtin(name); ok {
		data, err := wf.Marshal()
		return wf, data, err
	}
	return s.store.ReadWorkflow(name)
}

// SaveWorkflow stores a user workflow; built-in names are reserved.
func (s *Studio) SaveWorkflow(name string, data []byte) (workflow.Workflow, error) {
	if _, ok := workflow.Builtin(name); ok {
		return workflow.Workflow{}, fmt.Errorf("%q is a built-in workflow name", name)
	}
	return s.store.SaveWorkflow(name, data)
}

// DeleteWorkflow removes a user workflow; built-ins are not editable.
func (s *Studio) DeleteWorkflow(name string) error {
	if _, ok := workflow.Builtin(name); ok {
		return fmt.Errorf("%q is a built-in workflow name", name)
	}
	return s.store.DeleteWorkflow(name)
}

// RunWorkflow freezes the named workflow and enqueues it.
func (s *Studio) RunWorkflow(ctx context.Context, name string, req state.WorkflowRequest) (EnqueueResult, error) {
	wf, _, err := s.ReadWorkflow(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return EnqueueResult{}, ErrWorkNotFound
		}
		return EnqueueResult{}, err
	}
	req.Name = name
	req.Workflow = wf
	return s.EnqueueWorkflow(ctx, req)
}
