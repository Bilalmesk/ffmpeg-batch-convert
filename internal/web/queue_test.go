package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
)

func markHealthy(s *Server) {
	s.healthMu.Lock()
	s.health = ffmpeg.Health{OK: true}
	s.healthAt = time.Now()
	s.healthMu.Unlock()
}

func workID(t *testing.T, body []byte) string {
	t.Helper()
	var payload struct {
		Work struct {
			ID string `json:"id"`
		} `json:"work"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Work.ID == "" {
		t.Fatalf("missing work id: %s", body)
	}
	return payload.Work.ID
}

func TestStatusIncludesState(t *testing.T) {
	server, _ := testServer(t)
	rec := request(t, server.Handler(), http.MethodGet, "/api/status", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d", rec.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["statePath"] == "" || payload["statePath"] == nil {
		t.Fatalf("statePath missing: %+v", payload)
	}
}

func TestEnqueueReturns202WhenPaused(t *testing.T) {
	server, _ := testServer(t)
	markHealthy(server)
	handler := server.Handler()
	rec := request(t, handler, http.MethodPost, "/api/queue/pause", map[string]any{"paused": true}, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("pause: %d: %s", rec.Code, rec.Body.String())
	}
	rec = request(t, handler, http.MethodPost, "/api/runs", map[string]any{
		"files": []string{"/tmp/a.ts"},
	}, "application/json")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("enqueue: %d: %s", rec.Code, rec.Body.String())
	}
}

func TestQueueDeleteAndPromote(t *testing.T) {
	server, _ := testServer(t)
	markHealthy(server)
	handler := server.Handler()
	_ = request(t, handler, http.MethodPost, "/api/queue/pause", map[string]any{"paused": true}, "application/json")
	first := request(t, handler, http.MethodPost, "/api/runs", map[string]any{"files": []string{"/tmp/a.ts"}}, "application/json")
	second := request(t, handler, http.MethodPost, "/api/runs", map[string]any{"files": []string{"/tmp/b.ts"}}, "application/json")
	if first.Code != http.StatusAccepted || second.Code != http.StatusAccepted {
		t.Fatalf("enqueue: %d %d", first.Code, second.Code)
	}
	id := workID(t, second.Body.Bytes())
	rec := request(t, handler, http.MethodPost, "/api/queue/"+id+"/promote", nil, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("promote: %d: %s", rec.Code, rec.Body.String())
	}
	rec = request(t, handler, http.MethodDelete, "/api/queue/"+id, nil, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSSESendsSnapshot(t *testing.T) {
	server, _ := testServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/events", nil)
	req.Host = "127.0.0.1:8737"
	ctx, cancel := context.WithCancel(req.Context())
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		server.Handler().ServeHTTP(rec, req)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	body := rec.Body.String()
	if !strings.Contains(body, "event: snapshot") {
		t.Fatalf("no snapshot: %s", body)
	}
}
