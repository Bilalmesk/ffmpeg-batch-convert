package web

import (
	"net/http"
	"path/filepath"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Config *config.Config `json:"config"`
		Input  string         `json:"input"`
		Output string         `json:"output"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	cfg, _ := s.currentConfig()
	if req.Config != nil {
		cfg = *req.Config
	}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, "%v", err)
		return
	}
	input := req.Input
	if input == "" {
		ext := "ts"
		if len(cfg.Extensions) > 0 {
			ext = cfg.Extensions[0]
		}
		input = "input." + ext
	}
	output := req.Output
	if output == "" {
		output = filepath.Join("output", "input"+cfg.ExtFor())
	}

	var info *mediainfo.Info
	if req.Input != "" {
		if probe, err := mediainfo.Probe(r.Context(), s.tool.FFprobe, req.Input); err == nil {
			info = probe
		}
	}
	build := ffmpeg.Build(ffmpeg.BuildRequest{Cfg: cfg, Input: input, Output: output, Info: info, Encoders: s.encoderCapabilities(r.Context()), Usable: s.usableCapabilities(r.Context())})
	writeJSON(w, http.StatusOK, map[string]any{
		"command":  build.Command,
		"warnings": build.Warnings,
	})
}
