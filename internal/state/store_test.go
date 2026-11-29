package state

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

func TestStoreRoundTrip(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{
		Paused: true,
		Queue:  []WorkItem{{ID: "work-1", Kind: WorkBatch, Status: WorkQueued, Title: "Batch"}},
		Watch:  []WatchTarget{{ID: "watch-1", Dir: "D:/In", Enabled: true}},
		Processed: []LedgerEntry{{
			Path: "D:/In/a.ts", Size: 12, Mod: time.Unix(10, 0),
		}},
	}
	if err := store.Save(snap); err != nil {
		t.Fatal(err)
	}
	got, warnings, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if !got.Paused || len(got.Queue) != 1 || got.Queue[0].ID != "work-1" {
		t.Fatalf("got %+v", got)
	}
	if len(got.Watch) != 1 || got.Watch[0].Dir != "D:/In" {
		t.Fatalf("watch: %+v", got.Watch)
	}
	if len(got.Processed) != 1 || got.Processed[0].Size != 12 {
		t.Fatalf("ledger: %+v", got.Processed)
	}
}

func TestStoreRejectsNewerSchema(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.StatePath(), []byte(`{"schema":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Load(); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(store.StatePath()); err != nil {
		t.Fatal("state must not be overwritten")
	}
}

func TestStoreQuarantinesCorruptState(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.StatePath(), []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, warnings, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) == 0 {
		t.Fatal("expected a warning")
	}
	matches, err := filepath.Glob(filepath.Join(dir, "state.corrupt-*.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("quarantine: %v %v", matches, err)
	}
}

func TestStoreCapsQueueHistoryAndLedger(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snap := Snapshot{}
	for i := 0; i < 130; i++ {
		snap.History = append(snap.History, WorkItem{ID: "h"})
	}
	for i := 0; i < 80; i++ {
		snap.Queue = append(snap.Queue, WorkItem{ID: "q"})
	}
	for i := 0; i < 25000; i++ {
		snap.Processed = append(snap.Processed, LedgerEntry{Path: "p"})
	}
	if err := store.Save(snap); err != nil {
		t.Fatal(err)
	}
	got, _, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.History) != 100 || len(got.Queue) != 50 || len(got.Processed) != 20000 {
		t.Fatalf("caps: history=%d queue=%d ledger=%d", len(got.History), len(got.Queue), len(got.Processed))
	}
}

func TestStoreRunSnapshots(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	run := &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1", Status: engine.StatusDone, StartedAt: now}}
	run.Jobs = []*engine.Job{{ID: "job-1", Status: engine.StatusDone}}
	if err := store.SaveRun(run); err != nil {
		t.Fatal(err)
	}
	runs, warnings, err := store.LoadRuns()
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 || len(runs) != 1 || runs[0].ID != "run-1" || len(runs[0].Jobs) != 1 {
		t.Fatalf("runs: %+v warnings=%v", runs, warnings)
	}
}

func TestStorePrunesOldRunFiles(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 105; i++ {
		run := &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-" + strconv.Itoa(i), StartedAt: time.Now()}}
		if err := store.SaveRun(run); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(store.Dir(), "runs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 100 {
		t.Fatalf("run files: %d", len(entries))
	}
}

func TestStoreWorkflowDocumentValidation(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	doc := []byte(`{"schema":1,"name":"my-flow","steps":[{"id":"probe","type":"probe"}]}`)
	if _, err := store.SaveWorkflow("my-flow", doc); err != nil {
		t.Fatal(err)
	}
	wf, data, err := store.ReadWorkflow("my-flow")
	if err != nil {
		t.Fatal(err)
	}
	if wf.Name != "my-flow" || len(data) == 0 {
		t.Fatalf("workflow: %+v", wf)
	}
	for _, name := range []string{"../evil", "Bad Name", ""} {
		if _, err := store.SaveWorkflow(name, doc); err == nil {
			t.Fatalf("%q accepted", name)
		}
	}
	if _, err := store.SaveWorkflow("other-name", doc); err == nil {
		t.Fatal("name mismatch accepted")
	}
}

func TestStoreListsAndDeletesWorkflows(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	doc := []byte(`{"schema":1,"name":"a-flow","steps":[{"id":"probe","type":"probe"}]}`)
	if _, err := store.SaveWorkflow("a-flow", doc); err != nil {
		t.Fatal(err)
	}
	files, err := store.ListWorkflows()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name != "a-flow" || files[0].Err != nil {
		t.Fatalf("files: %+v", files)
	}
	if err := store.DeleteWorkflow("a-flow"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ReadWorkflow("a-flow"); err == nil {
		t.Fatal("deleted workflow still readable")
	}
}

func TestWorkflowRunRoundTrip(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := &WorkflowRun{ID: "wfrun-1", Workflow: "demo", Status: "done", StartedAt: time.Now()}
	run.Report = &workflow.Report{Status: "done"}
	if err := store.SaveWorkflowRun(run); err != nil {
		t.Fatal(err)
	}
	runs, warnings, err := store.LoadWorkflowRuns()
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 || len(runs) != 1 || runs[0].ID != "wfrun-1" || runs[0].Report == nil {
		t.Fatalf("runs: %+v warnings=%v", runs, warnings)
	}
}
