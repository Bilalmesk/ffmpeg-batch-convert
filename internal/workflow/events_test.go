package workflow

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWorkflowEmitsStepEvents(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "a.mkv")
	if err := os.WriteFile(input, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	wf := Workflow{
		Schema: Schema,
		Name:   "copy-test",
		Steps: []Step{{
			ID:   "copy",
			Type: "copy",
			Params: map[string]any{
				"to": filepath.Join(dir, "out", "a.mkv"),
			},
		}},
	}
	var kinds []string
	report, err := Run(context.Background(), wf, Options{
		Input:     input,
		OutputDir: filepath.Join(dir, "out"),
		OnEvent:   func(event Event) { kinds = append(kinds, event.Kind) },
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"started", "step.started", "step.finished", "finished"}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("events: got %v want %v", kinds, want)
	}
	if report.ID == "" {
		t.Fatal("report id is empty")
	}
}

func TestWorkflowReportUsesProvidedID(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "a.mkv")
	if err := os.WriteFile(input, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	wf := Workflow{Name: "copy-test", Steps: []Step{{ID: "copy", Type: "copy", Params: map[string]any{"to": filepath.Join(dir, "out", "a.mkv")}}}}
	report, err := Run(context.Background(), wf, Options{Input: input, OutputDir: filepath.Join(dir, "out"), RunID: "wfrun-1"})
	if err != nil {
		t.Fatal(err)
	}
	if report.ID != "wfrun-1" {
		t.Fatalf("id: %q", report.ID)
	}
}
