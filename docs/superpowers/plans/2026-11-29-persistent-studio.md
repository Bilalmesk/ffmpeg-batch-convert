# FFBatch v0.6.0 Persistent Studio Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Turn FFBatch from a session-scoped converter into a durable local studio with a persistent work queue, restored watch folders and history, dashboard Workflows/Queue/Tools screens, live workflow steps, and crash-safe file replacement.

**Architecture:** A new `internal/studio` coordinator owns one execution slot shared by batch runs (`engine.Manager`) and workflow runs (`workflow.Run`). It persists work, runs, workflow snapshots and watch state through a new `internal/state` JSON store. The web dashboard becomes a thin client of the studio, adding Queue, Workflows and Tools views plus richer run detail. Shared atomic file replacement moves to `internal/fsutil`.

**Tech Stack:** Go 1.24+ standard library only, embedded HTML/CSS/ES2020, FFmpeg/FFprobe. No new modules, no Node build step.

**Spec:** `docs/superpowers/specs/2026-11-29-persistent-studio-design.md`

## Global Constraints

- Go standard library only; do not add module dependencies.
- Single binary; dashboard assets stay embedded with `go:embed`; no Node build step.
- Version becomes `0.6.0` in `internal/version/version.go`.
- Windows is first-class: every replacement path must be safe there.
- State is human-readable JSON, schema `1`; a newer schema refuses to load, a corrupt file is quarantined.
- CLI behavior and existing report fields stay backward compatible; new fields/endpoints are additive.
- Every mutation stays JSON-only with the existing same-origin, CSP, auth and `textContent` rules.
- No user-controlled HTML through `innerHTML`.
- State files are `0600` and the state directory `0700` on Unix.
- This machine: Go 1.27.4 at `D:\Tools\go\bin\go.exe`; add it to `PATH` in each shell: `$env:PATH = "D:\Tools\go\bin;$env:PATH"`.
- FFmpeg and FFprobe are on `PATH`; MKVToolNix/libvmaf may not be.
- Every task ends with `gofmt`, `go vet`, the named tests, and a commit.

## Review Focus

These are the failure modes most likely to bite a user and are not obvious from the happy-path feature list. Each is pinned by a test in the task named here.

1. **Process kill or power loss mid-run** — restart must show the item interrupted, preserve batch history and workflow steps, and never auto-resume a half-written FFmpeg output (Tasks 3, 9, 15).
2. **State save failure or disk full** — enqueue must fail cleanly without losing the queue; a finish-time failure must pause the queue and offer retry, never silently drop history (Tasks 2, 6, 10).
3. **Windows destination locked or read-only** — replacing a finished output must leave the old destination intact when the final rename fails (Task 1).
4. **Paused/full queue plus watcher restart** — settled files must not be lost, double-converted, or converted again after restart when the ledger matches (Tasks 5, 9, 15).
5. **Workflow edited, deleted or made destructive after enqueue** — a queued workflow must run the exact validated document the user confirmed, and destructive steps must be surfaced (Tasks 6, 11, 13).

---

### Task 1: Atomic file replacement

**Files:**
- Create: `internal/fsutil/replace.go`, `internal/fsutil/replace_test.go`
- Modify: `internal/config/config.go:400-429`, `internal/workflow/workflow.go:156-177`, `internal/engine/worker.go:447-527`
- Modify tests: `internal/config/config_test.go`, `internal/workflow/workflow_test.go`, `internal/engine/worker_test.go`

**Interfaces:**
- Produces:
  - `fsutil.Replace(src, dst string) error`
  - `fsutil.WriteFile(path string, data []byte, perm fs.FileMode) error`
  - `fsutil.Recover(path string) error`
  - `fsutil.BackupPath(path string) string` (returns `path + ".ffbatch-bak"`)
- `Replace` uses package vars `rename = os.Rename` and `remove = os.Remove` so tests can inject failures.

- [ ] **Step 1: Write failing tests**

```go
func TestReplaceReplacesExistingDestination(t *testing.T) {
    dir := t.TempDir()
    src := write(t, dir, "src", "new")
    dst := write(t, dir, "dst", "old")
    if err := Replace(src, dst); err != nil { t.Fatal(err) }
    assertFile(t, dst, "new")
    if _, err := os.Stat(BackupPath(dst)); !errors.Is(err, fs.ErrNotExist) { t.Fatal("backup left behind") }
}

func TestReplaceRestoresDestinationWhenFinalRenameFails(t *testing.T) {
    dir := t.TempDir()
    src := write(t, dir, "src", "new")
    dst := write(t, dir, "dst", "old")
    original := rename
    defer func() { rename = original }()
    calls := 0
    rename = func(a, b string) error {
        calls++
        if calls == 2 { return errors.New("locked") }
        return os.Rename(a, b)
    }
    if err := Replace(src, dst); err == nil { t.Fatal("expected failure") }
    assertFile(t, dst, "old")
}

func TestRecoverRestoresBackup(t *testing.T) {
    dir := t.TempDir()
    dst := filepath.Join(dir, "dst")
    if err := os.WriteFile(BackupPath(dst), []byte("old"), 0o644); err != nil { t.Fatal(err) }
    if err := Recover(dst); err != nil { t.Fatal(err) }
    assertFile(t, dst, "old")
}
```

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/fsutil -run TestReplace -v`
Expected: FAIL, `undefined: Replace`.

- [ ] **Step 3: Implement `internal/fsutil/replace.go`**

`Replace` calls `Recover(dst)` first, then tries `rename(src,dst)`. If that fails and `dst` exists, it renames `dst` to `BackupPath(dst)`, retries the rename, removes the backup on success, and restores the backup on failure. `WriteFile` creates the parent, writes to an `os.CreateTemp` file in the same directory, chmods it to `perm`, syncs, closes, calls `Replace`, and removes the temp on error.

- [ ] **Step 4: Run the new tests**

Run: `go test ./internal/fsutil -v`
Expected: PASS.

- [ ] **Step 5: Adopt the helper**

- `config.Save` becomes `fsutil.WriteFile(path, data, 0o644)` after marshal/mkdir.
- `Workflow.Save` becomes `fsutil.WriteFile(path, data, 0o644)` after validate/marshal.
- `engine.replaceFile` becomes `fsutil.Replace`.
- `engine.moveFile` uses `fsutil.Replace` for the overwrite/cross-volume commit instead of `os.Remove(dst)` + `os.Rename`.
- Add a config test that saves over an existing file, and an engine test that replaces over an existing destination (the injected-failure test stays in `internal/fsutil`, where the unexported rename hook is reachable).

- [ ] **Step 6: Run affected tests**

Run: `go test ./internal/fsutil ./internal/config ./internal/workflow ./internal/engine -v`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/fsutil internal/config internal/workflow internal/engine
git commit -m "feat: atomic file replacement across engine, config and workflows"
```

---

### Task 2: Versioned state store

**Files:**
- Create: `internal/state/types.go`, `internal/state/store.go`, `internal/state/store_test.go`
- No existing files changed.

**Interfaces:**
- Produces the exact types used by every later task:

```go
const Schema = 1
var ErrNewerSchema = errors.New("state was written by a newer FFBatch")

type WorkKind string
const (WorkBatch WorkKind = "batch"; WorkWorkflow WorkKind = "workflow")

type WorkStatus string
const (
    WorkQueued WorkStatus = "queued"; WorkRunning WorkStatus = "running"
    WorkDone WorkStatus = "done"; WorkPartial WorkStatus = "partial"
    WorkFailed WorkStatus = "failed"; WorkCanceled WorkStatus = "canceled"
    WorkInterrupted WorkStatus = "interrupted"
)

type WorkItem struct {
    ID string
    Kind WorkKind
    Status WorkStatus
    Title string
    CreatedAt time.Time
    StartedAt, FinishedAt *time.Time
    RunID, WorkflowRunID string
    Error string
    Batch *BatchRequest
    Workflow *WorkflowRequest
}

type BatchRequest struct {
    Dir string
    Files []string
    Config config.Config
    SaveConfig bool
    FileCount int
}

type WorkflowRequest struct {
    Name string
    Workflow workflow.Workflow
    Input, OutputDir string
    Overwrite, KeepWork bool
    Vars map[string]any
}

type WatchTarget struct {
    ID, Dir string
    Recursive, Enabled bool
    AddedAt time.Time
}

type LedgerEntry struct {
    Path string
    Size int64
    Mod time.Time
}

type WorkflowRun struct {
    ID, Workflow, Status, Input, OutputDir, WorkDir string
    StartedAt time.Time
    FinishedAt *time.Time
    CurrentStep string
    Progress float64
    Steps []workflow.StepReport
    Log []engine.LogEntry
    Error string
    Report *workflow.Report
}

type WorkflowRunSummary struct {
    ID, Workflow, Status, Input, OutputDir, CurrentStep, Error string
    StartedAt time.Time
    FinishedAt *time.Time
    Progress, Score float64
}
func (r WorkflowRun) Summary() WorkflowRunSummary

type Snapshot struct {
    Schema int
    SavedAt time.Time
    Paused bool
    Active *WorkItem
    Queue []WorkItem
    History []WorkItem
    Watch []WatchTarget
    Processed []LedgerEntry
}
```

  All fields carry lower-camel JSON tags exactly as in the design. `WorkflowRun` has `Summary() WorkflowRunSummary` with `ID, Workflow, Status, Input, OutputDir, StartedAt, FinishedAt, CurrentStep, Progress, Score, Error` (Score from `Report.Steps` quality score).

- `type Store struct` with:
  - `func New(dir string) (*Store, error)`
  - `func DefaultDir() (string, error)` → `filepath.Join(os.UserConfigDir(), "ffbatch")`
  - `func (s *Store) Dir() string`, `StatePath() string`
  - `func (s *Store) Load() (Snapshot, []string, error)`
  - `func (s *Store) Save(Snapshot) error`
  - `func (s *Store) SaveRun(*engine.RunSnapshot) error`
  - `func (s *Store) LoadRuns() ([]*engine.RunSnapshot, []string, error)`
  - `func (s *Store) SaveWorkflowRun(*WorkflowRun) error`
  - `func (s *Store) LoadWorkflowRuns() ([]*WorkflowRun, []string, error)`
  - `func (s *Store) ListWorkflows() ([]WorkflowFile, error)`
  - `func (s *Store) ReadWorkflow(name string) (workflow.Workflow, []byte, error)`
  - `func (s *Store) SaveWorkflow(name string, data []byte) (workflow.Workflow, error)`
  - `func (s *Store) DeleteWorkflow(name string) error`
- `type WorkflowFile struct { Name string; Workflow workflow.Workflow; Err error }`.
- Limits: history 100, queue 50, workflow runs 100, ledger 20,000, run log 500 entries when saving.
- `New` creates `dir`, `runs`, `workflow-runs`, `workflows`; `DefaultDir` uses the OS config dir.
- `Load` returns an empty schema-1 snapshot when `state.json` is absent. A newer schema returns `ErrNewerSchema` with no state. Invalid JSON is moved to `state.corrupt-<unix>.json`, the load returns an empty snapshot plus a warning. Missing or corrupt run/report files are skipped with warnings.
- `Save` trims caps, sets `Schema` and `SavedAt`, and writes with `fsutil.WriteFile` after `MkdirAll`.
- Workflow names must match `^[a-z0-9][a-z0-9-]*$`; `SaveWorkflow` parses with `workflow.Parse`, requires `wf.Name == name`, and writes atomically.

- [ ] **Step 1: Write failing tests**

```go
func TestStoreRoundTrip(t *testing.T) {
    store, _ := New(t.TempDir())
    snap := Snapshot{Paused: true, Queue: []WorkItem{{ID: "work-1", Kind: "batch", Status: "queued"}},
        Watch: []WatchTarget{{ID: "watch-1", Dir: "D:/In", Enabled: true}},
        Processed: []LedgerEntry{{Path: "D:/In/a.ts", Size: 12, Mod: time.Unix(10, 0)}}}
    if err := store.Save(snap); err != nil { t.Fatal(err) }
    got, warnings, err := store.Load()
    if err != nil || len(warnings) != 0 { t.Fatalf("err=%v warnings=%v", err, warnings) }
    if !got.Paused || len(got.Queue) != 1 || got.Queue[0].ID != "work-1" { t.Fatalf("got %+v", got) }
}

func TestStoreRejectsNewerSchema(t *testing.T) {
    dir := t.TempDir()
    store, _ := New(dir)
    os.WriteFile(store.StatePath(), []byte(`{"schema":2}`), 0o600)
    if _, _, err := store.Load(); !errors.Is(err, ErrNewerSchema) { t.Fatalf("got %v", err) }
    if _, err := os.Stat(store.StatePath()); err != nil { t.Fatal("state must not be overwritten") }
}
```

Also test corrupt quarantine, caps, run snapshot round-trip, and workflow name/path rejection (`../evil`, uppercase, mismatched name).

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/state -v`
Expected: FAIL, package/types missing.

- [ ] **Step 3: Implement `types.go` and `store.go`**

Use `fsutil.WriteFile`, `os.ReadFile`, strict JSON only where a workflow is parsed. Quarantine uses `os.Rename`. Trim functions copy slices before slicing so callers are not mutated.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/state -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/state
git commit -m "feat: versioned persistent state store"
```

---

### Task 3: Engine restore, queue signals, missing inputs and trim correctness

**Files:**
- Modify: `internal/engine/types.go`, `internal/engine/manager.go`, `internal/engine/scan.go`, `internal/engine/worker.go`, `internal/engine/verify.go`, `internal/engine/report.go`
- Modify tests: `internal/engine/types_test.go`, `engine/scan_test.go`, `engine/worker_test.go`, `engine/verify_test.go`, `engine/report` tests if present.
- Create: `internal/engine/restore_test.go`

**Interfaces:**
- Produces:
  - `Manager.Restore(snapshots []*RunSnapshot) error` (terminal snapshots; non-terminal become canceled)
  - `Manager.Done(id string) (<-chan struct{}, bool)`
  - `Job.SourceMTime *time.Time` JSON `sourceMTime,omitempty`
  - `Job.ExecutedCommand string` JSON `executedCommand,omitempty`
  - `engine.EffectiveDurationMs(cfg config.Config, source *mediainfo.Info) int64`
- `historyLimit = 100`.
- `Run` gains `done chan struct{}`; closed at the end of `execute` after the final broadcast.
- `Plan` never returns a stat error for a missing input: it appends a `StatusFailed` job with `Error: "input is no longer available: <path>"`, a computed output path, and continues.
- `runConvert` sets `ExecutedCommand = build.Command`, passes `EffectiveDurationMs` as `RunOptions.TotalMs`, and keeps `Command` as the display command with the final output.
- `expectedDurationMs` clamps `trimEnd` to `source.DurationMs`; `EffectiveDurationMs` returns 0 when the range is empty.
- Rename mode hashes source before the move, hashes destination after, sets `OutputSHA256` to the destination hash, and fails on mismatch.
- CSV header appends `source_mtime` and `executed_command` at the end.

- [ ] **Step 1: Write failing tests**

```go
func TestPlanMissingInputFailsOnlyThatJob(t *testing.T) {
    dir := t.TempDir()
    good := filepath.Join(dir, "good.ts")
    os.WriteFile(good, []byte("x"), 0o644)
    missing := filepath.Join(dir, "gone.ts")
    jobs, _, err := Plan(config.Default(), []string{good, missing})
    if err != nil { t.Fatal(err) }
    if len(jobs) != 2 || jobs[0].Status == StatusFailed || jobs[1].Status != StatusFailed { t.Fatalf("%+v", jobs) }
}

func TestEffectiveDurationClampsTrimEnd(t *testing.T) {
    info := &mediainfo.Info{DurationMs: 60_000}
    cfg := config.Default(); cfg.TrimStart = "00:00:10"; cfg.TrimEnd = "00:05:00"
    if got := EffectiveDurationMs(cfg, info); got != 50_000 { t.Fatalf("got %d", got) }
}

func TestDoneClosesWhenRunFinishes(t *testing.T) {
    m := NewManager(ffmpeg.Tool{})
    done, ok := m.Done("missing")
    if ok || done != nil { t.Fatal("unknown run must not have a channel") }
}
```

Add `TestRestoreImportsTerminalRuns`, `TestRestoreMarksRunningCanceled`, and `TestRenameModeRehashesDestination` (direct `runRename` on a temp source).

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/engine -run 'TestPlanMissing|TestEffective|TestDone' -v`
Expected: FAIL, missing methods/fields.

- [ ] **Step 3: Implement the engine changes**

Initialize `done` in `Start`; close once in `execute`'s defer after `run.finished`. `Restore` builds `Run` values from snapshots, sets `done` closed, cancels non-terminal jobs, and prepends newest-first without duplicating IDs. `Plan` computes the output before stat so a missing input can still be represented. Update `report.go` CSV.

- [ ] **Step 4: Run engine tests**

Run: `go test ./internal/engine -v`
Expected: PASS (FFmpeg integration tests may skip).

- [ ] **Step 5: Commit**

```bash
git add internal/engine
git commit -m "feat: engine restore, done signals, trim-aware progress and safe rename hashing"
```

---

### Task 4: Workflow events, progress and report IDs

**Files:**
- Modify: `internal/workflow/engine.go`, `internal/workflow/steps.go`, `internal/workflow/workflow.go`
- Create: `internal/workflow/events_test.go`
- Modify tests: `internal/workflow/workflow_test.go`

**Interfaces:**
- Produces:

```go
type Event struct {
    Kind, StepID, StepType, Status, Output, Path, Manifest, Error, Message string
    Score float64
    At time.Time
    Report *Report
}

type Options struct {
    // existing fields unchanged
    RunID string
    OnEvent func(Event)
    OnProgress func(stepID string, progress ffmpeg.Progress)
}
```

- `Report` gains `ID string` JSON `id,omitempty`. `Run` generates `wf-<timestamp>-<hex>` when `Options.RunID` is empty.
- `runStep` gains a `progress func(ffmpeg.Progress)` parameter; only `runConvert` uses it.
- Event kinds: `started`, `step.started`, `step.finished`, `step.skipped`, `step.failed`, `finished`. `finished` carries the final report.
- `runConvert` passes `engine.EffectiveDurationMs` into `RunOptions.TotalMs` and forwards `OnProgress`.

- [ ] **Step 1: Write failing tests**

```go
func TestWorkflowEmitsStepEvents(t *testing.T) {
    dir := t.TempDir()
    input := filepath.Join(dir, "a.mkv"); os.WriteFile(input, []byte("a"), 0o644)
    wf := Workflow{Name: "copy-test", Steps: []Step{{ID: "copy", Type: "copy", Params: map[string]any{"to": filepath.Join(dir, "out", "a.mkv")}}}}
    var kinds []string
    report, err := Run(context.Background(), wf, Options{Input: input, OutputDir: filepath.Join(dir, "out"),
        OnEvent: func(e Event) { kinds = append(kinds, e.Kind) }})
    if err != nil { t.Fatal(err) }
    want := []string{"started", "step.started", "step.finished", "finished"}
    if !reflect.DeepEqual(kinds, want) { t.Fatalf("got %v want %v", kinds, want) }
    if report.ID == "" { t.Fatal("report id is empty") }
}
```

Add a canceled-context test that asserts the running step reports `step.failed` and `finished` with a failed report.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/workflow -run TestWorkflowEmits -v`
Expected: FAIL, unknown fields.

- [ ] **Step 3: Implement events**

Emit before/after each step and at the end. Keep the existing `Log` callback behavior unchanged. Use a small `emit` helper that no-ops on nil. Pass the progress callback through `runStep` to `runConvert`.

- [ ] **Step 4: Run workflow tests**

Run: `go test ./internal/workflow -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/workflow
git commit -m "feat: typed workflow events, progress and report ids"
```

---

### Task 5: Watcher restore and processed ledger

**Files:**
- Modify: `internal/watch/watch.go`
- Modify tests: `internal/watch/watch_test.go`

**Interfaces:**
- `watch.Options.Seen func(path string, size int64, mod time.Time) bool`
- `func (w *Watcher) Restore(targets []Target) error`
- Restore keeps targets even when their folder is currently unavailable; the next scan reports the error and retries.
- In `collectAll`, a new file state is `launched: true` when `Seen(...)` matches; a size/mod change always resets `launched` to false.
- `Add` with `convertExisting=false` keeps current behavior; with `true`, seen files are suppressed.

- [ ] **Step 1: Write failing tests**

```go
func TestRestoredTargetPicksUpNewFile(t *testing.T) {
    dir := t.TempDir()
    w := New(Options{Settle: 0, Seen: func(string, int64, time.Time) bool { return false }})
    if err := w.Restore([]Target{{ID: "watch-1", Dir: dir, Enabled: true, AddedAt: time.Now()}}); err != nil { t.Fatal(err) }
    os.WriteFile(filepath.Join(dir, "new.ts"), []byte("x"), 0o644)
    batches, _ := w.collectAll(time.Now(), config.Default(), true)
    if len(batches) != 1 || len(batches[0].Files) != 1 { t.Fatalf("%+v", batches) }
}

func TestSeenFileIsMarkedLaunched(t *testing.T) {
    dir := t.TempDir()
    file := filepath.Join(dir, "old.ts"); os.WriteFile(file, []byte("x"), 0o644)
    info, _ := os.Stat(file)
    w := New(Options{Settle: 0, Seen: func(p string, s int64, m time.Time) bool {
        return p == file && s == info.Size() && m.Equal(info.ModTime())
    }})
    w.Restore([]Target{{ID: "watch-1", Dir: dir, Enabled: true}})
    batches, _ := w.collectAll(time.Now(), config.Default(), true)
    if len(batches) != 0 { t.Fatalf("seen file launched again: %+v", batches) }
}
```

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/watch -run 'TestRestored|TestSeen' -v`
Expected: FAIL, missing `Seen`/`Restore`.

- [ ] **Step 3: Implement**

Add the option, restore method, and the `launched` initialization in both `Add` and `collectAll`.

- [ ] **Step 4: Run watch tests**

Run: `go test ./internal/watch -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/watch
git commit -m "feat: restore watch targets and skip processed files"
```

---

### Task 6: Studio core — queue, persistence, pause, health and retry

**Files:**
- Create: `internal/studio/interfaces.go`, `internal/studio/studio.go`, `internal/studio/queue.go`, `internal/studio/restore.go`, `internal/studio/events.go`
- Create tests: `internal/studio/queue_test.go`, `internal/studio/restore_test.go`, `internal/studio/studio_test.go`

**Interfaces:**
- Consumes: `state.Store`, `state.Snapshot`, `state.WorkItem`, `engine.Manager`, `workflow.Run`.
- Produces:

```go
var ErrQueueFull = errors.New("queue is full")
var ErrWorkNotFound = errors.New("work item not found")

type BatchRunner interface {
    Start(context.Context, config.Config, []string) (*engine.RunSnapshot, error)
    Cancel(string) error
    Done(string) (<-chan struct{}, bool)
    Snapshot(string) (*engine.RunSnapshot, bool)
    List() []engine.RunSummary
    Active() *engine.RunSummary
    Report(string, string) ([]byte, string, error)
    Restore([]*engine.RunSnapshot) error
    Subscribe() (int, <-chan engine.Event, *engine.RunSnapshot)
    Unsubscribe(int)
    Shutdown(context.Context) error
}
type WorkflowRunner interface {
    Run(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error)
}
type WorkflowRunnerFunc func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error)
func (f WorkflowRunnerFunc) Run(ctx context.Context, wf workflow.Workflow, opts workflow.Options) (*workflow.Report, error) { return f(ctx, wf, opts) }

type Options struct {
    Store *state.Store
    Batches BatchRunner
    Workflows WorkflowRunner
    Tool ffmpeg.Tool
    Config func() config.Config
    Health func() error
    WatchInterval, WatchSettle time.Duration
    Logf func(level, message string)
    Now func() time.Time
}

type WorkView struct {
    state.WorkItem
    Run *engine.RunSummary `json:"run,omitempty"`
    Workflow *state.WorkflowRunSummary `json:"workflow,omitempty"`
    Position int `json:"position,omitempty"`
}
type QueueSnapshot struct {
    Paused bool; Warning string
    Active *WorkView; Queued []WorkView; History []WorkView
}
type EnqueueResult struct { Work WorkView; Run *engine.RunSnapshot }

func New(Options) (*Studio, error)
func (s *Studio) Start(context.Context) error
func (s *Studio) Close(context.Context) error
func (s *Studio) EnqueueBatch(context.Context, state.BatchRequest) (EnqueueResult, error)
func (s *Studio) EnqueueWorkflow(context.Context, state.WorkflowRequest) (EnqueueResult, error)
func (s *Studio) Queue() QueueSnapshot
func (s *Studio) SetPaused(bool) error
func (s *Studio) DeleteQueued(string) error
func (s *Studio) Promote(string) error
func (s *Studio) Retry(string) (EnqueueResult, error)
func (s *Studio) CancelActive() error
func (s *Studio) SaveState() error
func (s *Studio) Warnings() []string
func (s *Studio) StatePath() string
```

- `WorkItem.Kind` uses `state.WorkBatch`/`state.WorkWorkflow`; statuses use the `state.Work*` constants.
- Queue is FIFO, max 50 queued items. `Enqueue*` assigns `work-<timestamp>-<hex>`, sets `WorkQueued`, persists, then pumps. A failed persist rolls back the in-memory item and returns the error.
- `pump` holds `pumpMu`; it starts at most one item, holds while `Health() != nil`, retries every 30 s (+0–10 s jitter) with a timer, and sets `QueueSnapshot.Warning` to `"waiting for FFmpeg: <err>"`. A successful health check clears it.
- `SetPaused` persists and does not stop the active item. Paused blocks the pump, not manual enqueue.
- `DeleteQueued` moves the item to history as canceled. `Promote` moves it to index 0.
- `Retry` finds a failed/interrupted history item, clones its request, and enqueues a new item.
- `SaveState` persists and, on success, clears `stateWarning` and unpauses.
- A finish-time save failure sets `stateWarning`, pauses, and emits `state.error`; it does not discard in-memory history.
- `New` (Task 9 will complete restore) loads state, restores completed runs, marks any `Active`/running item interrupted, restores queue/history/watch, and starts no goroutines. `Start` starts the watcher and pump.
- Tests use `fakeBatchRunner` and `fakeWorkflowRunner`; `save` is an unexported field defaulting to `Store.Save` so tests can force failures.

- [ ] **Step 1: Write failing tests**

```go
func TestQueueFIFO(t *testing.T) {
    s := newTestStudio(t)
    first, _ := s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts"))
    second, _ := s.EnqueueBatch(context.Background(), batchRequest(t, "b.ts"))
    q := s.Queue()
    if q.Queued[0].ID != first.Work.ID || q.Queued[1].ID != second.Work.ID { t.Fatalf("%+v", q.Queued) }
}

func TestFinishSaveFailurePausesQueue(t *testing.T) {
    s := newTestStudio(t)
    s.save = func(state.Snapshot) error { return errors.New("disk full") }
    s.finish(workItem(), state.WorkDone, "")
    if !s.Queue().Paused || s.Queue().Warning == "" { t.Fatalf("%+v", s.Queue()) }
}
```

Add `TestHealthGateHoldsQueue`, `TestEnqueueRollsBackOnSaveFailure`, `TestPauseStopsStarting`, `TestPromote`, `TestDeleteQueued`, `TestRetryFromHistory`, `TestNewRestoresQueueAndInterruptsActive`.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/studio -v`
Expected: FAIL, package missing.

- [ ] **Step 3: Implement the core**

Keep locking coarse: `mu` for queue/history/active, `saveMu` for writes, `pumpMu` for one starter. Copy snapshots under `mu`, write outside it. `emit` never blocks.

- [ ] **Step 4: Run studio tests**

Run: `go test ./internal/studio -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/studio
git commit -m "feat: durable studio queue with health gate and save-failure handling"
```

---

### Task 7: Studio batch execution and ledger

**Files:**
- Create: `internal/studio/batch.go`, `internal/studio/ledger.go`, `internal/studio/batch_test.go`
- Modify: `internal/studio/studio.go` only if wiring needs it.

**Interfaces:**
- `executeBatch(context.Context, *state.WorkItem)` calls `Batches.Start`, saves the initial run snapshot, waits on `Batches.Done`, reads the final snapshot, maps status, saves the final snapshot, records the ledger, and finishes the item.
- Status mapping: `done → WorkDone`, `partial → WorkPartial`, `failed → WorkFailed`, `canceled → WorkCanceled`.
- `recordLedger(snapshot *engine.RunSnapshot)`: for each job with status `done` or `skipped` (reason output exists) append `state.LedgerEntry{Path: job.Input, Size: job.SizeBytes, Mod: *job.SourceMTime}`; dedupe by `filepath.Clean` path; keep newest 20,000.
- `ledgerSeen(path string, size int64, mod time.Time) bool` exact match on cleaned path, size and `mod.Equal`.

- [ ] **Step 1: Write failing tests**

```go
func TestBatchWorkItemCompletes(t *testing.T) {
    s := newTestStudio(t)
    s.Batches.(*fakeBatchRunner).final = &engine.RunSnapshot{RunSummary: engine.RunSummary{ID: "run-1", Status: engine.StatusDone}}
    _, _ = s.EnqueueBatch(context.Background(), batchRequest(t, "a.ts"))
    waitFor(t, func() bool { return len(s.Queue().History) == 1 && s.Queue().History[0].Status == state.WorkDone })
    if s.Queue().History[0].RunID != "run-1" { t.Fatalf("empty run id: %+v", s.Queue().History[0]) }
}

func TestLedgerRecordsDoneAndSkippedOnly(t *testing.T) {
    s := newTestStudio(t)
    mod := time.Unix(100, 0)
    s.recordLedger(&engine.RunSnapshot{RunSummary: engine.RunSummary{Jobs: []*engine.Job{
        {Input: "D:/a.ts", Status: engine.StatusDone, SizeBytes: 10, SourceMTime: &mod},
        {Input: "D:/b.ts", Status: engine.StatusSkipped, Reason: "output already exists", SizeBytes: 20, SourceMTime: &mod},
        {Input: "D:/c.ts", Status: engine.StatusFailed},
    }}})
    if !s.ledgerSeen("D:/a.ts", 10, mod) || !s.ledgerSeen("D:/b.ts", 20, mod) || s.ledgerSeen("D:/c.ts", 0, mod) { t.Fatal("ledger mismatch") }
}
```

Add `TestBatchPartialStatus`, `TestBatchFailureContinuesQueue`, and `TestCanceledBatchMapsToCanceled`.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/studio -run 'TestBatch|TestLedger' -v`
Expected: FAIL.

- [ ] **Step 3: Implement batch execution and ledger**

Use `s.ctx` for `Start` (cancellation is via `Batches.Cancel`). On `Start` error, finish failed and continue the queue. Capture the run ID under `mu` before waiting.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/studio -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/studio
git commit -m "feat: studio batch execution and processed-file ledger"
```

---

### Task 8: Studio workflow execution, snapshots and events

**Files:**
- Create: `internal/studio/workflow.go`, `internal/studio/workflow_test.go`
- Create: `internal/studio/events.go` (event hub), `internal/studio/events_test.go`
- Modify: `internal/studio/studio.go` to subscribe to engine events.

**Interfaces:**
- `executeWorkflow(context.Context, *state.WorkItem)` creates `state.WorkflowRun{ID: "wfrun-<timestamp>-<hex>"}`, stores it in `s.workflowRuns`, saves the initial snapshot, runs `Workflows.Run` with `workflow.Options{Input, OutputDir, Overwrite, KeepWork, Vars, ToolPaths: Config().Tools, FFmpeg: Tool, OnEvent: ..., OnProgress: ...}`, then stores the report and finishes.
- `WorkflowRun` snapshots update in memory on every event. Persist on `started`, `step.*`, `finished`; progress persists at most once per second.
- Final status mapping: report `done → WorkDone`, `partial → WorkPartial`, `failed → WorkFailed`; context cancellation → canceled; any error → failed.
- `WorkflowRuns() []state.WorkflowRunSummary` sorted newest first; `WorkflowRun(id) (*state.WorkflowRun, bool)`; `WorkflowRunReport(id) ([]byte, string, error)` returns the persisted/synthetic report as indented JSON named `ffbatch-<id>.json`.
- Studio event:

```go
type Event struct {
    Type string `json:"type"`
    At time.Time `json:"at"`
    Run *engine.RunSummary `json:"run,omitempty"`
    Job *engine.Job `json:"job,omitempty"`
    Work *state.WorkItem `json:"work,omitempty"`
    Workflow *state.WorkflowRun `json:"workflow,omitempty"`
    Queue *QueueSnapshot `json:"queue,omitempty"`
    Message string `json:"message,omitempty"`
    Level string `json:"level,omitempty"`
}
func (s *Studio) Subscribe() (uint64, <-chan Event)
func (s *Studio) Unsubscribe(uint64)
```

- `New` subscribes to `Batches.Subscribe()` and a goroutine forwards engine events as `run.*`, `job.*`, `log`; `Close` unsubscribes.
- Studio emits `work.started`, `work.finished`, `queue.updated`, `workflow.started`, `workflow.step`, `workflow.progress`, `workflow.log`, `workflow.finished`, `state.error`.
- `workflow.Run` event `finished` carries the report; Studio uses the returned report.

- [ ] **Step 1: Write failing tests**

```go
func TestWorkflowWorkItemStreamsSteps(t *testing.T) {
    s := newTestStudio(t)
    fake := s.Workflows.(*fakeWorkflowRunner)
    fake.run = func(_ context.Context, _ workflow.Workflow, opts workflow.Options) (*workflow.Report, error) {
        opts.OnEvent(workflow.Event{Kind: "started"})
        opts.OnEvent(workflow.Event{Kind: "step.started", StepID: "probe", StepType: "probe"})
        opts.OnProgress("probe", ffmpeg.Progress{Percent: 50})
        opts.OnEvent(workflow.Event{Kind: "step.finished", StepID: "probe", StepType: "probe"})
        return &workflow.Report{ID: "wf-1", Status: "done"}, nil
    }
    res, _ := s.EnqueueWorkflow(context.Background(), workflowRequest(t))
    waitFor(t, func() bool { return s.Queue().History[0].Status == state.WorkDone })
    run, ok := s.WorkflowRun(res.Work.WorkflowRunID)
    if !ok || len(run.Steps) != 1 || run.Status != "done" { t.Fatalf("%+v", run) }
}
```

Add `TestWorkflowFailureMapsToFailed`, `TestCanceledWorkflowMapsToCanceled`, `TestWorkflowProgressThrottledPersist` (use a fake clock), and `TestStudioForwardsRunEvents` (subscribe, start fake run, assert event types).

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/studio -run 'TestWorkflow|TestStudioForwards' -v`
Expected: FAIL.

- [ ] **Step 3: Implement workflow execution and the event hub**

Update `state.WorkflowRun` under `mu`; persist outside. Use a `lastProgressSave time.Time` per run guarded by `mu`. The event hub has a 256-buffer and non-blocking send. The engine forwarding goroutine stops on `Close`.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/studio -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/studio
git commit -m "feat: studio workflow execution with live snapshots and events"
```

---

### Task 9: Studio restore, watch wiring and shutdown

**Files:**
- Modify: `internal/studio/restore.go`, `internal/studio/studio.go`
- Create: `internal/studio/watch.go`, `internal/studio/restore_test.go`
- Create: `internal/studio/integration_test.go` (real FFmpeg, skips if absent)

**Interfaces:**
- `New` loads state, runs, workflow runs, watch targets and ledger:
  - queued items stay queued;
  - an `Active` item becomes `WorkInterrupted` with `Error: "FFBatch stopped before this item finished"` and is prepended to history;
  - a loaded batch snapshot with non-terminal status is rewritten to canceled, pending/running jobs canceled, and saved; `Batches.Restore` receives terminal snapshots only;
  - a loaded workflow run with `running` becomes `interrupted`, keeps its steps, gets a synthetic `workflow.Report{ID, Status:"failed", Error:"interrupted by restart", Steps: run.Steps, StartedAt, FinishedAt}`, and is saved;
  - watch targets are restored with `Watcher.Restore`; `Seen` uses `ledgerSeen`.
- Watcher wiring: `Config` uses `opts.Config`, `Busy` is `!acceptingWatch()` (`paused || len(queue) >= 50`), `Launch` calls `EnqueueBatch` with the current config and the ready files, `OnEvent` emits a `watch.event`, `Seen` uses the ledger.
- Watch API: `Watch() watch.Status`, `AddWatch(dir string, recursive, convertExisting bool) (watch.Target, error)`, `RemoveWatch(id string) error`, `SetWatchEnabled(id string, enabled bool) (watch.Target, error)`. Add/remove/patch persist the stable target fields.
- `Start(ctx)` stores `s.ctx`, starts the watcher, and calls `pump`.
- `Close(ctx)` stops the watcher, cancels the active item, waits for it to finish (bounded by ctx), persists, unsubscribes and calls `Batches.Shutdown(ctx)`.

- [ ] **Step 1: Write failing tests**

```go
func TestRestoreInterruptsRunningBatch(t *testing.T) {
    dir := t.TempDir()
    store, _ := state.New(dir)
    store.Save(state.Snapshot{Active: &state.WorkItem{ID: "work-1", Kind: state.WorkBatch, Status: state.WorkRunning}})
    s, err := New(Options{Store: store, Batches: newFakeBatchRunner(), Workflows: WorkflowRunnerFunc(func(context.Context, workflow.Workflow, workflow.Options) (*workflow.Report, error) { return nil, nil })})
    if err != nil { t.Fatal(err) }
    q := s.Queue()
    if len(q.History) != 1 || q.History[0].Status != state.WorkInterrupted { t.Fatalf("%+v", q) }
}

func TestRestoreWatchTargetsAndLedger(t *testing.T) {
    dir := t.TempDir(); os.WriteFile(filepath.Join(dir, "a.ts"), []byte("x"), 0o644)
    info, _ := os.Stat(filepath.Join(dir, "a.ts"))
    store, _ := state.New(filepath.Join(dir, "state"))
    store.Save(state.Snapshot{Watch: []state.WatchTarget{{ID: "watch-1", Dir: dir, Enabled: true}},
        Processed: []state.LedgerEntry{{Path: filepath.Join(dir, "a.ts"), Size: info.Size(), Mod: info.ModTime()}}})
    s, _ := New(testOptions(store))
    if !s.ledgerSeen(filepath.Join(dir, "a.ts"), info.Size(), info.ModTime()) { t.Fatal("ledger not restored") }
}
```

Add `TestRestoreQueuedWork`, `TestRestoreInterruptsRunningWorkflow`, and `TestClosePersists`.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/studio -run TestRestore -v`
Expected: FAIL.

- [ ] **Step 3: Implement restore/watch/close**

Use `state.Store.LoadRuns`, `LoadWorkflowRuns`, `Load`. Apply `WorkflowRun.Summary` without dropping steps. Persist transformed snapshots before returning.

- [ ] **Step 4: Add a real integration smoke test**

`TestStudioRunsBatchWithRealFFmpeg` generates a 1-second clip, enqueues one batch with one worker, waits for history, and asserts the run is done and the output exists. Skip when `ffmpeg`/`ffprobe` are missing. The full kill/restart acceptance test lives in Task 15.

- [ ] **Step 5: Run tests**

Run: `go test ./internal/studio -v`
Expected: PASS (integration skips if FFmpeg missing).

- [ ] **Step 6: Commit**

```bash
git add internal/studio
git commit -m "feat: restore studio state, watch targets and ledger on restart"
```

---

### Task 10: Web backend core — studio wiring, queue, SSE and health

**Files:**
- Modify: `internal/web/server.go`, `internal/web/api.go`, `internal/web/sse.go`, `internal/web/auth.go`
- Create: `internal/web/queue.go`, `internal/web/state.go`
- Modify tests: `internal/web/server_test.go`, `internal/web/auth_test.go`
- Update: `internal/cli/serve.go` (construct `state.Store` + `studio.Studio`, pass to web)

**Interfaces:**
- `web.Options` replaces `Manager *engine.Manager` with `Studio *studio.Studio`; `Server` fields use `studio`.
- `POST /api/runs` returns `201` with the run snapshot when `EnqueueResult.Run != nil`, else `202` with `{"work": ...}`. Errors: `409` full queue? Use `503` for queue full? Define `409` for `ErrQueueFull`; `422` no files; `500` other.
- New endpoints: `GET /api/queue`, `POST /api/queue/pause`, `DELETE /api/queue/{id}`, `POST /api/queue/{id}/promote`, `POST /api/state/save`, `POST /api/work/{id}/retry`.
- Existing run endpoints delegate to studio (`Runs`, `RunSnapshot`, `CancelRun`, `RetryRun`, `RunReport`).
- `GET /api/status` adds `statePath`, `stateWarning`, `paused`, `queueCount`, `workflowCount`, `warnings`.
- SSE uses `studio.Subscribe`, sends a `snapshot` event with `{status, queue, run, workflow}`, then events. Each write sets a 15s write deadline via `http.ResponseController`.
- Health: `Server.checkHealth(ctx)` calls `s.tool.Check` and stores the result; `/api/doctor` and a start when cached health is bad (rate-limited to once per 10s) refresh it.
- Auth: a valid `?token=` is checked before the cookie; it always sets a fresh cookie and redirects. A stale cookie no longer blocks a new query token.

- [ ] **Step 1: Write failing tests**

```go
func TestEnqueueReturns202WhenBusy(t *testing.T) {
    srv, fake := newWebTestServer(t)
    fake.active = true
    body := `{"dir":"D:/in","files":["D:/in/a.ts"],"config":{}}`
    res := postJSON(t, srv, "/api/runs", body)
    if res.Code != http.StatusAccepted { t.Fatalf("got %d: %s", res.Code, res.Body.String()) }
}

func TestTokenQueryReplacesStaleCookie(t *testing.T) {
    srv := newAuthServer(t, "new-secret")
    req := httptest.NewRequest(http.MethodGet, "/?token=new-secret", nil)
    req.AddCookie(&http.Cookie{Name: authCookieName, Value: "stale"})
    res := httptest.NewRecorder()
    srv.Handler().ServeHTTP(res, req)
    if res.Code != http.StatusSeeOther { t.Fatalf("got %d", res.Code) }
}
```

Add queue pause/delete/promote, state save, retry, status fields, and SSE snapshot tests.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/web -run 'TestEnqueue|TestTokenQuery|TestQueue' -v`
Expected: FAIL, `Options.Studio` missing.

- [ ] **Step 3: Refactor the server**

Keep the router/security middleware. Replace manager calls with studio calls. Construct the studio in `cli/serve.go`:

```go
store, err := state.New(stateDir) // stateDir from --state / FFBATCH_STATE / state.DefaultDir()
st, err := studio.New(studio.Options{Store: store, Batches: manager, Workflows: studio.WorkflowRunnerFunc(workflow.Run),
    Tool: tool, Config: func() config.Config { return cfg }, Health: func() error { ... },
    WatchInterval: ..., WatchSettle: ...})
```

Add `--state` to `serve` flags and print the state path at startup. `server.StartWatcher()` is replaced by `studio.Start(ctx)`; shutdown calls `studio.Close(ctx)` only, because `Close` already stops the watcher and shuts the manager down.

- [ ] **Step 4: Implement queue/state/SSE handlers**

`queue.go` contains handlers for queue, pause, delete, promote, retry work. `state.go` contains `POST /api/state/save`. `sse.go` sends the snapshot event and studio events with a write deadline.

- [ ] **Step 5: Run web tests**

Run: `go test ./internal/web -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/web internal/cli/serve.go
git commit -m "feat: dashboard queue, studio-backed API and resumable SSE"
```

---

### Task 11: Web backend workflows, tools, preview and file browse

**Files:**
- Create: `internal/web/workflows.go`, `internal/web/tools.go`, `internal/web/preview.go`
- Modify: `internal/web/server.go`, `internal/web/api.go` (`handleBrowse`)
- Create tests: `internal/web/workflows_test.go`, `internal/web/tools_test.go`, `internal/web/preview_test.go`

**Interfaces:**
- Studio adds:
  - `WorkflowFiles() ([]WorkflowInfo, error)` where `WorkflowInfo{Name, Description string; StepCount int; Source string; Editable bool; Error string; Steps []workflow.Step}`
  - `ReadWorkflow(name) (workflow.Workflow, []byte, error)`
  - `SaveWorkflow(name string, data []byte) error`
  - `DeleteWorkflow(name string) error`
  - `RunWorkflow(ctx, name string, req state.WorkflowRequest) (EnqueueResult, error)`
  - `WorkflowRuns() []state.WorkflowRunSummary`, `WorkflowRun(id)`, `WorkflowRunReport(id)`, `CancelWorkflowRun(id)`
- Endpoints exactly as the spec table, including `GET /api/workflow-runs/{id}/report`.
- Workflow save body `{"json": "<text>"}`; rejects invalid JSON, unknown fields, reserved built-in names, bad slug, path traversal.
- `GET /api/tools` calls `toolchain.Detect(ctx, cfg.Tools)` and caches for 60s; `?refresh=1` bypasses. Response includes `{tools: []Tool, ffmpeg: ...}`.
- `POST /api/preview` accepts `{config, input, output}`; probes `input` when it exists, calls `ffmpeg.Build`, returns `{command, warnings}`.
- `GET /api/fs?files=1` adds regular files (not just dirs) to `entries`, still sorted dirs first.

- [ ] **Step 1: Write failing tests**

```go
func TestWorkflowSaveRejectsReservedAndTraversal(t *testing.T) {
    srv := newWebTestServer(t)
    for _, name := range []string{"ts-repair", "../evil", "Bad Name"} {
        res := putJSON(t, srv, "/api/workflows/"+url.PathEscape(name), `{"json":"{}"}`)
        if res.Code != http.StatusBadRequest && res.Code != http.StatusNotFound { t.Fatalf("%s: got %d", name, res.Code) }
    }
}

func TestWorkflowRunFreezesDocument(t *testing.T) {
    srv, fake := newWebTestServer(t)
    saveTestWorkflow(t, srv, "my-flow")
    postJSON(t, srv, "/api/workflows/my-flow/run", `{"input":"D:/a.ts","outputDir":"D:/out"}`)
    req := fake.lastWorkflowRequest()
    if req.Workflow.Name != "my-flow" || len(req.Workflow.Steps) == 0 { t.Fatalf("%+v", req) }
}
```

Add list, report download, tools, preview, browse-files tests.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/web -run 'TestWorkflow|TestTools|TestPreview|TestBrowseFiles' -v`
Expected: FAIL.

- [ ] **Step 3: Implement studio workflow methods and handlers**

Use the store workflow directory; built-ins win reserved names. `RunWorkflow` looks up built-in or user file, validates, freezes it in the request, then calls `EnqueueWorkflow`.

- [ ] **Step 4: Implement tools/preview/browse**

Cache the registry in `Server` with `toolsMu` and `toolsAt`. Preview uses `ffmpeg.Build` with `Info` from `mediainfo.Probe` when possible. Browse files mode keeps directories first.

- [ ] **Step 5: Run tests**

Run: `go test ./internal/web -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/web
git commit -m "feat: workflow, tools, preview and file-browse APIs"
```

---

### Task 12: Dashboard Queue view

**Files:**
- Modify: `internal/web/assets/index.html`, `internal/web/assets/app.js`, `internal/web/assets/app.css`
- Modify tests: `internal/web/server_test.go` (assert new view IDs)

**Interfaces:**
- `state` gains `queue: null`, `queueBusy: false`.
- `VIEW_COPY` gains `queue` with title “Queue” and subtitle “Active work, what is next, and what just finished.”
- `switchView("queue")` calls `refreshQueue()`.
- `refreshQueue()` calls `GET /api/queue`; `renderQueue(data)` renders:
  - active card: kind badge, title, status, progress, input/output, Cancel, Open run/workflow;
  - paused banner with Pause/Resume;
  - state-warning banner with Retry save;
  - health-warning banner;
  - queued rows with position, kind, title, Remove, Promote;
  - history rows with status, result, Retry for failed/interrupted.
- EventSource handles `queue.updated`, `work.started`, `work.finished`, `state.error` by calling `refreshQueue()`.
- Nav adds a Queue button and count badge; `switchView` supports it; hash `#/queue`.

- [ ] **Step 1: Write the failing static test**

Add to `internal/web/server_test.go`:

```go
func TestDashboardHasQueueView(t *testing.T) {
    srv := newWebTestServer(t)
    res := httptest.NewRecorder()
    srv.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/", nil))
    body := res.Body.String()
    for _, want := range []string{`data-view="queue"`, `data-view-panel="queue"`, `id="queueList"`, `id="queuePauseBtn"`} {
        if !strings.Contains(body, want) { t.Fatalf("missing %s", want) }
    }
}
```

Run: `go test ./internal/web -run TestDashboardHasQueueView -v`
Expected: FAIL, missing `data-view="queue"`.

- [ ] **Step 2: Add the navigation and section skeleton**

Add `data-view="queue"` with an icon, and a `<section class="view" data-view-panel="queue" hidden>` containing `#queueBanner`, `#queueActive`, `#queueList`, `#queueHistory`, `#queuePauseBtn`.

- [ ] **Step 3: Add state and view wiring**

Add `queue` to `VIEW_COPY`, `state.queue`, `switchView` refresh, and `bindChrome` cases. No innerHTML for user paths.

- [ ] **Step 4: Implement rendering and actions**

Use `textContent` and DOM nodes. Pause calls `POST /api/queue/pause`; remove calls `DELETE /api/queue/{id}`; promote calls `POST .../promote`; retry calls `POST /api/work/{id}/retry`; save calls `POST /api/state/save`. Errors show a toast.

- [ ] **Step 5: Add CSS**

Reuse card/table tokens. Add `.queue-row`, `.queue-kind`, `.queue-position`, `.queue-banner`, and responsive stacking at 900px. Touch targets at least 40px.

- [ ] **Step 6: Verify**

Run: `go test ./internal/web -v`, then `go build -o dist/ffbatch.exe .`.
Start `dist/ffbatch.exe serve --port 0 --open` and use the browser tool to confirm: queue empty state, start a batch, queue a second, pause/resume, remove/promote, full refresh after SSE. Check light/dark and 375px width.

- [ ] **Step 7: Commit**

```bash
git add internal/web/assets internal/web/server_test.go
git commit -m "feat: durable queue dashboard"
```

---

### Task 13: Dashboard Workflows view and JSON editor

**Files:**
- Modify: `internal/web/assets/index.html` (nav, section, editor dialog), `app.js`, `app.css`
- Modify tests: `internal/web/server_test.go`

**Interfaces:**
- `VIEW_COPY.workflows`; state `workflows: []`, `selectedWorkflow: ""`, `workflowRun: null`, `workflowHistory: []`.
- `refreshWorkflows()` → `GET /api/workflows`; `renderWorkflowList` groups Built-in/My workflows.
- `selectWorkflow(name)` → `GET /api/workflows/{name}`, renders description, step chips, source, destructive warning, input/output fields, Run button.
- `runSelectedWorkflow()` validates input, calls `POST /api/workflows/{name}/run`, refreshes queue and selects the run.
- Live run panel: step list with status icons, current step, percent, cancel, report download; listens to `workflow.*` events and refreshes `GET /api/workflow-runs/{id}` on `finished`.
- Editor dialog `#workflowDialog`: textarea, Validate (`PUT` with `{json}`), Save, error line. Built-ins “Duplicate to edit” pre-fills a user name.
- History: `GET /api/workflow-runs`, status/score/duration, report link.
- Input browse uses the existing browser dialog with mode `workflowInput` and `files=1`; output uses directory mode.

- [ ] **Step 1: Write the failing static test**

```go
func TestDashboardHasWorkflowsView(t *testing.T) {
    srv := newWebTestServer(t)
    res := httptest.NewRecorder()
    srv.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/", nil))
    body := res.Body.String()
    for _, want := range []string{`data-view="workflows"`, `data-view-panel="workflows"`, `id="workflowList"`, `id="workflowDialog"`, `id="workflowEditorText"`} {
        if !strings.Contains(body, want) { t.Fatalf("missing %s", want) }
    }
}
```

Run: `go test ./internal/web -run TestDashboardHasWorkflowsView -v`
Expected: FAIL.

- [ ] **Step 2: Add nav/section/dialog skeleton**

Add `data-view="workflows"`, the two-column layout (`#workflowList`, `#workflowDetail`, `#workflowRunPanel`, `#workflowHistory`), and `<dialog id="workflowDialog">` with `#workflowEditorText`, `#workflowEditorError`, `#workflowValidateBtn`, `#workflowSaveBtn`.

- [ ] **Step 3: Implement list/detail/run**

Use existing `api()` and `svgIcon()`. Freeze is server-side; the UI does not resend the document on run. Disable Run while the queue is full or FFmpeg is unhealthy.

- [ ] **Step 4: Implement the JSON editor**

Open with the current document JSON. Validate/save calls `PUT /api/workflows/{name}`. Show the server error verbatim. Reject saving over a built-in name; “Duplicate” creates `<name>-copy`.

- [ ] **Step 5: Implement live steps and history**

Map `workflow.Event` payloads to step rows; on `workflow.finished` fetch the snapshot, update status, show report download. Keep the last completed run visible.

- [ ] **Step 6: Add CSS and responsive behavior**

Step chips, connectors, status tones, editor textarea, full-screen editor below 700px.

- [ ] **Step 7: Verify**

Run tests/build, then browser-test: run `multi-delivery` on a generated clip (or `ts-repair` if VMAF absent), see steps/progress, cancel a second run, edit JSON, save invalid and valid JSON, reload and confirm history.

- [ ] **Step 8: Commit**

```bash
git add internal/web/assets internal/web/server_test.go
git commit -m "feat: workflow runner and JSON editor in the dashboard"
```

---

### Task 14: Tools view, richer runs, quick fixes and accessibility

**Files:**
- Modify: `internal/web/assets/index.html`, `app.js`, `app.css`
- Modify: `internal/web/api.go` (if a payload field is missing)
- Modify tests: `internal/web/server_test.go`

**Interfaces:**
- `VIEW_COPY.tools`; `refreshTools()` → `GET /api/tools`; renders name, status dot, version, path, install hint, `libvmaf` capability.
- Runs job rows gain a details toggle with executed command + copy, display command, warnings list, verification/reason, source/output SHA-256 + copy, archive path, output size, timings, “Open folder”.
- Quick fixes:
  - AV1 quick-start chip; `ffbatch help` AV1 line (if not already present).
  - Trim help says output-side seeking (not input).
  - Cancel label resets on a new run (`renderRunDetail` sets it from `canceling`).
  - `aria-pressed` on mode and run-filter buttons; `aria-live="polite"` on the live pill; at least 40px touch targets on primary controls.
  - Preview uses `POST /api/preview` (debounced 250ms) instead of `commandGroups()`; remove the duplicate JS encoder mapping. Store the last preview in `state.previewCommand` so `copyCommand` copies the server-rendered command.
- Version label comes from `/api/status`.

- [ ] **Step 1: Write the failing static tests**

```go
func TestDashboardHasToolsAndJobDetails(t *testing.T) {
    srv := newWebTestServer(t)
    res := httptest.NewRecorder()
    srv.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/", nil))
    body := res.Body.String()
    for _, want := range []string{`data-view="tools"`, `data-view-panel="tools"`, `id="toolsList"`, `id="jobDetailTemplate"`} {
        if !strings.Contains(body, want) { t.Fatalf("missing %s", want) }
    }
}
```

Run: `go test ./internal/web -run TestDashboardHasTools -v`
Expected: FAIL.

- [ ] **Step 2: Add Tools view**

Nav + section + renderer. Refresh button calls `?refresh=1`. Empty/loading/error states.

- [ ] **Step 3: Add job details**

Store the expanded job IDs in a `Set` on state. Build details with `textContent`. Copy buttons use `navigator.clipboard` with the existing fallback.

- [ ] **Step 4: Apply the quick fixes**

Edit the exact strings/attributes in `index.html` and `app.js`. Remove `commandGroups`/`commandTemplate` once the preview endpoint is wired; keep `renderCommandPreview` as the formatting function.

- [ ] **Step 5: Add accessibility CSS**

Focus styles for new controls, 40px minimum height, responsive tables that become stacked cards at 700px, no horizontal scroll at 375px.

- [ ] **Step 6: Verify**

Run tests/build; browser-check the Tools page, expand a finished job, copy command/hash, toggle themes, tab through the Queue/Workflows/Tools screens with the keyboard, and check 375px width.

- [ ] **Step 7: Commit**

```bash
git add internal/web/assets internal/web
git commit -m "feat: tools view, run evidence and dashboard polish"
```

---

### Task 15: Documentation, version, CI, end-to-end verification and release prep

**Files:**
- Modify: `README.md`, `docs/API.md`, `docs/ARCHITECTURE.md`, `docs/WORKFLOWS.md`, `docs/TOOLCHAIN.md` (roadmap status), `CHANGELOG.md`, `SECURITY.md`, `internal/version/version.go`, `.github/workflows/ci.yml`
- Modify/create tests: `internal/studio/integration_test.go` (end-to-end), any failing tests.

**Interfaces:**
- Version `0.6.0`.
- README: new Queue/Workflows/Tools screens, `serve --state`, persistence behavior, v0.6.0 release links, roadmap (v0.7 GPU/HDR/tune).
- API: every new endpoint, `202` semantics, SSE snapshot, state path, error codes.
- ARCHITECTURE: package graph, studio lifecycle, state layout, restore/interrupt rules, atomic replace.
- WORKFLOWS: dashboard section, frozen documents, snapshots, report endpoint, limits.
- CHANGELOG: full v0.6.0 entry with Added/Changed/Fixed/Upgrade notes.
- CI: `go test -race ./...` in the test matrix and a coverage artifact; keep the FFmpeg smoke job.

- [ ] **Step 1: Add the end-to-end test**

`TestStudioSurvivesRestart` (in `internal/studio/integration_test.go`) must:
1. generate a 1s clip with FFmpeg;
2. create a store in `t.TempDir()`, a real manager and studio;
3. enqueue two batches with `workers=1`, wait for both to finish;
4. close the studio, reopen from the same store;
5. assert history, ledger and runs are present;
6. write a synthetic state with `Active` running, reopen, assert `interrupted`, no new run started.

Skip when FFmpeg/FFprobe are missing.

- [ ] **Step 2: Update docs and version**

Make the doc changes above. Add a short “State and recovery” section to README. Document that partial `.part` files are left for inspection and stale ones are safe to remove.

- [ ] **Step 3: Update CI**

Add `go test -race ./...` after the normal test on both matrix OSes, and `-coverprofile=coverage.out` plus an artifact upload. Keep the existing integration/security jobs.

- [ ] **Step 4: Run the full local verification**

```powershell
$env:PATH = "D:\Tools\go\bin;$env:PATH"
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
go build -o dist/ffbatch.exe .
```

Expected: no unformatted files, no vet errors, all tests pass, race clean, build succeeds.

- [ ] **Step 5: Manual acceptance**

Run the six scenarios from the design:
1. Queue three batches; they run in order.
2. Kill the server mid-batch; restart; history, interrupted state, watch folder and queue are correct.
3. Run `multi-delivery` (or `ts-repair` if VMAF absent) from the dashboard; watch steps/progress; cancel; download report.
4. Edit a workflow, save invalid JSON, see the error, fix and save.
5. Simulate a failed final replace and confirm the old output survives (unit test plus a locked-file check).
6. Light/dark, keyboard focus, screen-reader labels, 375px viewport.

- [ ] **Step 6: Update screenshots if the browser tool is available**

Capture the new Queue, Workflows and Tools screens into `docs/`, update the README image table. If capture is unavailable, leave the existing screenshots and note it in the PR.

- [ ] **Step 7: Final commit**

```bash
git add README.md docs .github internal/version/version.go internal/studio/integration_test.go
git commit -m "release: v0.6.0 persistent studio"
```

---

## Execution notes

- Work task-by-task in order; later tasks depend on earlier interfaces.
- If a task's implementation needs a new field or method that a later task consumes, update the Interfaces block first and keep names identical across tasks.
- Do not start UI work before the backend endpoints it consumes exist; the browser checks will fail.
- Do not tag or publish a release without the user's explicit request.
