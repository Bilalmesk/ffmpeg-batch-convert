// Package web serves the local FFmpeg dashboard and its JSON API.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/doctor"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/studio"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/toolchain"
)

//go:embed assets/*
var assetFS embed.FS

// Options configures a dashboard server.
type Options struct {
	Address    string
	Config     config.Config
	ConfigPath string
	Studio     *studio.Studio
	Tool       ffmpeg.Tool
	ToolError  string
	Version    string
	Commit     string
	// Token optionally requires a shared secret before serving the dashboard.
	Token string
}

// Server is the local dashboard.
type Server struct {
	cfgMu      sync.RWMutex
	cfg        config.Config
	configPath string
	studio     *studio.Studio
	tool       ffmpeg.Tool
	healthMu   sync.Mutex
	health     ffmpeg.Health
	healthAt   time.Time
	toolsMu    sync.Mutex
	toolsAt    time.Time
	tools      toolchain.Registry
	doctorMu   sync.Mutex
	doctorAt   time.Time
	doctor     doctor.Report
	encoderMu  sync.Mutex
	encoders   map[string]bool
	usable     map[string]bool
	version    string
	commit     string
	startedAt  time.Time
	address    string
	toolError  string
	token      string

	ctx    context.Context
	cancel context.CancelFunc
	http   *http.Server
}

// New creates a server. It never fails on a missing FFmpeg binary; the
// dashboard shows the problem instead.
func New(opts Options) (*Server, error) {
	cfg := opts.Config
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if opts.Studio == nil {
		return nil, errors.New("studio is required")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		cfg:        cfg,
		configPath: opts.ConfigPath,
		studio:     opts.Studio,
		tool:       opts.Tool,
		version:    opts.Version,
		commit:     opts.Commit,
		startedAt:  time.Now(),
		address:    opts.Address,
		toolError:  opts.ToolError,
		token:      strings.TrimSpace(opts.Token),
		ctx:        ctx,
		cancel:     cancel,
	}
	checkCtx, checkCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer checkCancel()
	if opts.Tool.FFmpeg == "" {
		message := opts.ToolError
		if message == "" {
			message = "FFmpeg is not installed or not on PATH"
		}
		s.health = ffmpeg.Health{OK: false, Error: message}
	} else {
		s.health = opts.Tool.Check(checkCtx)
	}
	s.healthAt = time.Now()

	return s, nil
}

// Listen binds the HTTP listener and prepares the server.
func (s *Server) Listen() (net.Listener, error) {
	address := s.address
	if address == "" {
		address = "127.0.0.1:8737"
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	s.address = listener.Addr().String()
	s.http = &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return listener, nil
}

// Serve blocks while serving requests.
func (s *Server) Serve(listener net.Listener) error {
	if s.http == nil {
		return errors.New("server is not initialised")
	}
	err := s.http.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown stops the dashboard and detaches the run context.
func (s *Server) Shutdown(ctx context.Context) error {
	s.cancel()
	if s.http == nil {
		return nil
	}
	return s.http.Shutdown(ctx)
}

// URL returns the browsable address for a listener.
func URL(listener net.Listener) string {
	address := listener.Addr().String()
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "http://" + address
	}
	if host == "" || host == "::" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// Handler exposes the routing table for tests and embedders.
func (s *Server) Handler() http.Handler { return s.routes() }

func (s *Server) currentHealth() ffmpeg.Health {
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	return s.health
}

func (s *Server) encoderCapabilities(ctx context.Context) map[string]bool {
	s.encoderMu.Lock()
	if s.encoders != nil {
		cached := s.encoders
		s.encoderMu.Unlock()
		return cached
	}
	s.encoderMu.Unlock()
	if s.tool.FFmpeg == "" {
		return nil
	}
	encoders, err := s.tool.Encoders(ctx)
	if err != nil {
		return nil
	}
	usable := ffmpeg.ProbeUsable(ctx, s.tool, encoders)
	s.encoderMu.Lock()
	s.encoders = encoders
	s.usable = usable
	s.encoderMu.Unlock()
	return encoders
}

func (s *Server) usableCapabilities(ctx context.Context) map[string]bool {
	s.encoderCapabilities(ctx)
	s.encoderMu.Lock()
	defer s.encoderMu.Unlock()
	return s.usable
}

func (s *Server) refreshHealth(ctx context.Context) ffmpeg.Health {
	s.healthMu.Lock()
	if time.Since(s.healthAt) < 10*time.Second {
		health := s.health
		s.healthMu.Unlock()
		return health
	}
	s.healthMu.Unlock()

	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	health := s.tool.Check(checkCtx)
	s.healthMu.Lock()
	s.health = health
	s.healthAt = time.Now()
	s.healthMu.Unlock()
	return health
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/config", s.handleGetConfig)
	mux.HandleFunc("PUT /api/config", s.handlePutConfig)
	mux.HandleFunc("GET /api/capabilities", s.handleCapabilities)
	mux.HandleFunc("POST /api/scan", s.handleScan)
	mux.HandleFunc("GET /api/fs", s.handleBrowse)
	mux.HandleFunc("POST /api/reveal", s.handleReveal)
	mux.HandleFunc("GET /api/doctor", s.handleDoctor)

	mux.HandleFunc("GET /api/watch", s.handleWatchStatus)
	mux.HandleFunc("POST /api/watch", s.handleWatchAdd)
	mux.HandleFunc("DELETE /api/watch/{id}", s.handleWatchRemove)
	mux.HandleFunc("PATCH /api/watch/{id}", s.handleWatchPatch)

	mux.HandleFunc("GET /api/queue", s.handleQueue)
	mux.HandleFunc("POST /api/queue/pause", s.handleQueuePause)
	mux.HandleFunc("DELETE /api/queue/{id}", s.handleQueueDelete)
	mux.HandleFunc("POST /api/queue/{id}/promote", s.handleQueuePromote)
	mux.HandleFunc("POST /api/state/save", s.handleStateSave)
	mux.HandleFunc("POST /api/work/{id}/retry", s.handleWorkRetry)
	mux.HandleFunc("GET /api/workflows", s.handleWorkflowList)
	mux.HandleFunc("GET /api/workflows/{name}", s.handleWorkflowGet)
	mux.HandleFunc("PUT /api/workflows/{name}", s.handleWorkflowPut)
	mux.HandleFunc("DELETE /api/workflows/{name}", s.handleWorkflowDelete)
	mux.HandleFunc("POST /api/workflows/{name}/run", s.handleWorkflowRun)
	mux.HandleFunc("GET /api/workflow-runs", s.handleWorkflowRuns)
	mux.HandleFunc("GET /api/workflow-runs/{id}", s.handleWorkflowRunGet)
	mux.HandleFunc("GET /api/workflow-runs/{id}/report", s.handleWorkflowReport)
	mux.HandleFunc("POST /api/workflow-runs/{id}/cancel", s.handleWorkflowCancel)
	mux.HandleFunc("GET /api/tools", s.handleTools)
	mux.HandleFunc("POST /api/preview", s.handlePreview)
	mux.HandleFunc("GET /api/runs", s.handleListRuns)
	mux.HandleFunc("POST /api/runs", s.handleStartRun)
	mux.HandleFunc("GET /api/runs/{id}", s.handleGetRun)
	mux.HandleFunc("POST /api/runs/{id}/cancel", s.handleCancelRun)
	mux.HandleFunc("POST /api/runs/{id}/retry", s.handleRetryRun)
	mux.HandleFunc("GET /api/runs/{id}/report", s.handleReport)
	mux.HandleFunc("GET /api/events", s.handleEvents)

	sub, err := fs.Sub(assetFS, "assets")
	if err != nil {
		panic(err)
	}
	assets := http.FileServer(http.FS(sub))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/index.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			data, err := fs.ReadFile(sub, "index.html")
			if err != nil {
				http.Error(w, "dashboard assets missing", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write(data)
		default:
			w.Header().Set("Cache-Control", "no-cache")
			assets.ServeHTTP(w, r)
		}
	})

	return s.auth(s.security(mux))
}

func (s *Server) security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'")

		if s.loopbackOnly() && !loopbackHost(r.Host) {
			writeError(w, http.StatusForbidden, "dashboard host must be loopback; open 127.0.0.1 or localhost")
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
				writeError(w, http.StatusUnsupportedMediaType, "requests must use application/json")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(origin, r.Host) {
				writeError(w, http.StatusForbidden, "cross-origin request blocked")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// loopbackOnly reports whether this server was deliberately bound to a
// loopback address. An empty address is the default and is also loopback-only.
func (s *Server) loopbackOnly() bool {
	host, _, err := net.SplitHostPort(s.address)
	if err != nil {
		host = strings.Trim(s.address, "[]")
	}
	if host == "" || strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackHost validates the request Host against the addresses the default
// dashboard prints. This stops DNS-rebinding origins from borrowing a matching
// Host/Origin pair to reach the local API.
func loopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
	}
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func sameOrigin(origin, host string) bool {
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Host, host)
}

func (s *Server) currentConfig() (config.Config, string) {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg, s.configPath
}

func (s *Server) storeConfig(cfg config.Config, save bool) error {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return err
	}
	_, path := s.currentConfig()
	if save && path != "" {
		if err := config.Save(path, cfg); err != nil {
			return fmt.Errorf("save config: %w", err)
		}
	}
	s.cfgMu.Lock()
	s.cfg = cfg
	s.cfgMu.Unlock()
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
}

func writeError(w http.ResponseWriter, status int, format string, args ...any) {
	writeJSON(w, status, map[string]string{"error": fmt.Sprintf(format, args...)})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: %v", err)
		return false
	}
	return true
}
