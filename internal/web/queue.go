package web

import (
	"errors"
	"net/http"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/studio"
)

func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.studio.Queue())
}

func (s *Server) handleQueuePause(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paused *bool `json:"paused"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Paused == nil {
		writeError(w, http.StatusBadRequest, "paused is required")
		return
	}
	if err := s.studio.SetPaused(*req.Paused); err != nil {
		writeError(w, http.StatusInternalServerError, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, s.studio.Queue())
}

func (s *Server) handleQueueDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.studio.DeleteQueued(r.PathValue("id")); err != nil {
		if errors.Is(err, studio.ErrWorkNotFound) {
			writeError(w, http.StatusNotFound, "%v", err)
			return
		}
		writeError(w, http.StatusInternalServerError, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, s.studio.Queue())
}

func (s *Server) handleQueuePromote(w http.ResponseWriter, r *http.Request) {
	if err := s.studio.Promote(r.PathValue("id")); err != nil {
		if errors.Is(err, studio.ErrWorkNotFound) {
			writeError(w, http.StatusNotFound, "%v", err)
			return
		}
		writeError(w, http.StatusInternalServerError, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, s.studio.Queue())
}

func (s *Server) handleStateSave(w http.ResponseWriter, r *http.Request) {
	if err := s.studio.SaveState(); err != nil {
		writeError(w, http.StatusInternalServerError, "%v", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "warning": s.studio.StateWarning()})
}

func (s *Server) handleWorkRetry(w http.ResponseWriter, r *http.Request) {
	result, err := s.studio.Retry(r.PathValue("id"))
	if err != nil {
		if errors.Is(err, studio.ErrWorkNotFound) {
			writeError(w, http.StatusNotFound, "%v", err)
			return
		}
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}
