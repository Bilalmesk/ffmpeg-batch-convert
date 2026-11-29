package web

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/studio"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

func (s *Server) handleWorkflowList(w http.ResponseWriter, r *http.Request) {
	files, err := s.studio.WorkflowFiles()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workflows": files})
}

func (s *Server) handleWorkflowGet(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	wf, data, err := s.studio.ReadWorkflow(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, studio.ErrWorkNotFound) {
			writeError(w, http.StatusNotFound, "workflow not found")
			return
		}
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}
	_, builtin := workflow.Builtin(name)
	writeJSON(w, http.StatusOK, map[string]any{
		"name": name, "workflow": wf, "json": string(data),
		"source":   map[bool]string{true: "builtin", false: "user"}[builtin],
		"editable": !builtin,
	})
}

func (s *Server) handleWorkflowPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JSON string `json:"json"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.JSON) == "" {
		writeError(w, http.StatusBadRequest, "json is required")
		return
	}
	name := r.PathValue("name")
	wf, err := s.studio.SaveWorkflow(name, []byte(req.JSON))
	if err != nil {
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "workflow": wf})
}

func (s *Server) handleWorkflowDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := s.studio.DeleteWorkflow(name); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "workflow not found")
			return
		}
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleWorkflowRun(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input     string         `json:"input"`
		OutputDir string         `json:"outputDir"`
		Overwrite bool           `json:"overwrite"`
		KeepWork  bool           `json:"keepWork"`
		Vars      map[string]any `json:"vars"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Input) == "" {
		writeError(w, http.StatusBadRequest, "input is required")
		return
	}
	result, err := s.studio.RunWorkflow(r.Context(), r.PathValue("name"), state.WorkflowRequest{
		Input: req.Input, OutputDir: req.OutputDir, Overwrite: req.Overwrite, KeepWork: req.KeepWork, Vars: req.Vars,
	})
	if err != nil {
		switch {
		case errors.Is(err, studio.ErrWorkNotFound), errors.Is(err, os.ErrNotExist):
			writeError(w, http.StatusNotFound, "workflow not found")
		case errors.Is(err, studio.ErrQueueFull):
			writeError(w, http.StatusConflict, "%v", err)
		default:
			writeError(w, http.StatusBadRequest, "%v", err)
		}
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (s *Server) handleWorkflowRuns(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"runs": s.studio.WorkflowRuns()})
}

func (s *Server) handleWorkflowRunGet(w http.ResponseWriter, r *http.Request) {
	run, ok := s.studio.WorkflowRun(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "workflow run not found")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (s *Server) handleWorkflowReport(w http.ResponseWriter, r *http.Request) {
	data, filename, err := s.studio.WorkflowRunReport(r.PathValue("id"))
	if err != nil {
		if errors.Is(err, studio.ErrWorkNotFound) {
			writeError(w, http.StatusNotFound, "workflow run not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "%v", err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleWorkflowCancel(w http.ResponseWriter, r *http.Request) {
	if err := s.studio.CancelWorkflowRun(r.PathValue("id")); err != nil {
		if errors.Is(err, studio.ErrWorkNotFound) {
			writeError(w, http.StatusNotFound, "workflow run is not active")
			return
		}
		writeError(w, http.StatusInternalServerError, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
