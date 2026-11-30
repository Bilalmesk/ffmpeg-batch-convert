package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkflowListIncludesBuiltins(t *testing.T) {
	server, _ := testServer(t)
	rec := request(t, server.Handler(), http.MethodGet, "/api/workflows", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"name":"ts-repair"`) {
		t.Fatalf("builtins missing: %s", rec.Body.String())
	}
}

func TestWorkflowSaveRejectsReservedAndTraversal(t *testing.T) {
	server, _ := testServer(t)
	handler := server.Handler()
	body := map[string]any{"json": `{"schema":1,"name":"ts-repair","steps":[{"id":"probe","type":"probe"}]}`}
	rec := request(t, handler, http.MethodPut, "/api/workflows/ts-repair", body, "application/json")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("reserved: %d: %s", rec.Code, rec.Body.String())
	}
	rec = request(t, handler, http.MethodPut, "/api/workflows/"+url.PathEscape("../evil"), map[string]any{"json": "{}"}, "application/json")
	if rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
		t.Fatalf("traversal: %d: %s", rec.Code, rec.Body.String())
	}
	rec = request(t, handler, http.MethodPut, "/api/workflows/bad-json", map[string]any{"json": "{nope"}, "application/json")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad json: %d", rec.Code)
	}
}

func TestWorkflowRunFreezesDocument(t *testing.T) {
	server, _ := testServer(t)
	handler := server.Handler()
	doc := `{"schema":1,"name":"my-flow","description":"test","steps":[{"id":"probe","type":"probe"}]}`
	rec := request(t, handler, http.MethodPut, "/api/workflows/my-flow", map[string]any{"json": doc}, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("save: %d: %s", rec.Code, rec.Body.String())
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "a.mkv")
	if err := os.WriteFile(input, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec = request(t, handler, http.MethodPost, "/api/workflows/my-flow/run", map[string]any{
		"input": input, "outputDir": filepath.Join(dir, "out"),
	}, "application/json")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("run: %d: %s", rec.Code, rec.Body.String())
	}
	rec = request(t, handler, http.MethodGet, "/api/queue", nil, "")
	var queue struct {
		Active *struct {
			Workflow *struct {
				Workflow struct {
					Name string `json:"name"`
				} `json:"workflow"`
			} `json:"workflow"`
		} `json:"active"`
		Queued []struct {
			Workflow *struct {
				Name string `json:"name"`
			} `json:"workflow"`
		} `json:"queued"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range queue.Queued {
		if item.Workflow != nil && item.Workflow.Name == "my-flow" {
			found = true
		}
	}
	if !found {
		t.Fatalf("frozen workflow missing: %s", rec.Body.String())
	}
}

func TestWorkflowReportUnknown(t *testing.T) {
	server, _ := testServer(t)
	rec := request(t, server.Handler(), http.MethodGet, "/api/workflow-runs/missing/report", nil, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("report: %d", rec.Code)
	}
}

func TestToolsEndpoint(t *testing.T) {
	server, _ := testServer(t)
	rec := request(t, server.Handler(), http.MethodGet, "/api/tools", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("tools: %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"tools"`) || !strings.Contains(body, `"downloadUrl"`) || !strings.Contains(body, `"install"`) {
		t.Fatalf("tools payload missing install metadata: %s", body)
	}
}

func TestPreviewEndpoint(t *testing.T) {
	server, _ := testServer(t)
	rec := request(t, server.Handler(), http.MethodPost, "/api/preview", map[string]any{"config": map[string]any{
		"mode": "encode", "format": "mp4", "videoCodec": "h264", "crf": 22, "preset": "fast", "overwrite": "skip",
	}}, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ffmpeg") || !strings.Contains(rec.Body.String(), "libx264") {
		t.Fatalf("preview payload: %s", rec.Body.String())
	}
}

func TestPreviewUsesHardwareCapabilities(t *testing.T) {
	server, _ := testServer(t)
	server.encoders = map[string]bool{"h264_qsv": true, "libx264": true}
	rec := request(t, server.Handler(), http.MethodPost, "/api/preview", map[string]any{"config": map[string]any{
		"mode": "encode", "format": "mp4", "videoCodec": "h264", "encoder": "qsv",
		"crf": 22, "preset": "fast", "overwrite": "skip", "audioCodec": "copy", "subtitleCodec": "auto",
	}}, "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "h264_qsv") {
		t.Fatalf("hardware preview: %s", rec.Body.String())
	}
}

func TestBrowseFiles(t *testing.T) {
	server, _ := testServer(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.mkv"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := request(t, server.Handler(), http.MethodGet, "/api/fs?files=1&path="+url.QueryEscape(dir), nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("browse: %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"a.mkv"`) {
		t.Fatalf("file missing: %s", rec.Body.String())
	}
}
