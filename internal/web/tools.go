package web

import (
	"net/http"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/toolchain"
)

func (s *Server) handleTools(w http.ResponseWriter, r *http.Request) {
	refresh := r.URL.Query().Get("refresh") == "1"
	s.toolsMu.Lock()
	if !refresh && !s.toolsAt.IsZero() && time.Since(s.toolsAt) < time.Minute {
		tools := s.tools.List()
		s.toolsMu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"tools": tools, "cached": true})
		return
	}
	s.toolsMu.Unlock()

	cfg, _ := s.currentConfig()
	registry := toolchain.Detect(r.Context(), cfg.Tools)
	s.toolsMu.Lock()
	s.tools = registry
	s.toolsAt = time.Now()
	s.toolsMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"tools": registry.List(), "cached": false})
}
