# FFBatch v0.6.0 — Persistent Studio

**Status:** proposed · **Date:** 2026-11-29 · **Approach:** A (Persistent Studio)

## Intent

FFBatch v0.5 is a capable converter with a good safety model, but it is still a
session. Close it and you lose the queue, the watched folders and the run
history. Most of the pro toolchain — workflows, mux, package, quality, audio,
fetch, verify — has no place in the dashboard. The next level is not another
codec; it is making FFBatch a **durable local media workstation**:

> Start a batch, queue two more, run a workflow, close the laptop, come back
> tomorrow — everything is exactly where you left it.

This release is the foundation for a 1.0. It deliberately leaves hardware
acceleration, HDR/10-bit and adaptive CRF tuning to v0.7 so the new persistence
and workflow layers get the care they need.

## The experience

- **Queue anything.** A batch or a workflow can be submitted while another job
  is running. The active job finishes, the next starts. Queued work survives a
  restart and resumes automatically.
- **Workflows in the studio.** A new Workflows screen lists built-ins and your
  own JSON recipes, shows the step pipeline, runs them with live step status and
  progress, supports cancel and report download, and keeps workflow history
  after restart.
- **Tools in the studio.** A Tools screen shows detected companions, versions,
  paths and install hints instead of hiding them in the CLI.
- **Nothing is lost.** Watched folders, the processed-file ledger, batch
  history, workflow history and queue state are stored in a versioned JSON
  state directory. A run that was active during a crash is marked interrupted,
  never silently resumed.
- **Better evidence.** Runs expose the exact command, warnings, verification
  result and hashes per job, with copy and open-folder actions.
- **The CLI is unchanged.** `ffbatch convert`, `watch`, `verify`, `workflow` and
  the pro commands keep their current behavior. Only `serve` gains state.

## Goals

1. A durable, FIFO work queue shared by batch runs and workflows, with one
   active job at a time, pause/resume, cancel, promote and automatic resume of
   queued work after restart.
2. Persistent state: queue, active item, work history, batch run snapshots,
   workflow run reports, watch targets and a processed-file ledger.
3. Dashboard parity for workflows: list, inspect, run, edit/save JSON, cancel,
   live steps, report, history.
4. A Tools screen and `/api/tools` backed by the existing `toolchain` package.
5. Trusted-core fixes: atomic replace everywhere, correct rename-mode hashing,
   missing-input handling, trim-aware progress and duration checks, health
   recheck without restart.
6. Richer per-job detail in the Runs screen.
7. Tests for execution, cancellation, persistence, HTTP/SSE and workflows; CI
   runs `go test -race ./...`.
8. Documentation, changelog and a v0.6.0 release.

## Non-goals

- Hardware encoders (NVENC/QSV/AMF/VAAPI/VideoToolbox), HDR/10-bit and
  tonemapping — v0.7.
- `ffbatch tune`, adaptive CRF search, a `fetch` workflow step — v0.7.
- Scheduler/cron, desktop notifications, webhooks.
- Library naming templates, duplicate catalog, relative-tree preservation.
- Multi-user auth, HTTPS, remote workers.
- A drag-and-drop visual pipeline builder. v0.6 ships a validated JSON editor.
- Parallel workflow branches; workflows stay sequential.
- Splitting the dashboard into a framework or build pipeline. The UI stays
  plain HTML/CSS/ES2020 embedded in the binary.

## Constraints

- Go standard library only. No new module dependencies.
- One binary; dashboard assets embedded with `go:embed`. No Node build step.
- State is human-readable JSON, not a database.
- A single `ffbatch serve` instance owns a state directory. Atomic writes
  prevent corruption; running two servers against one state dir is unsupported
  and documented.
- Backward compatibility for existing CLI flags and report schemas. New API
  fields are additive; changed endpoints are documented.
- Windows is a first-class target; all file replacement must be safe there.

## Approaches considered

| Decision | Alternatives | Choice and why |
| --- | --- | --- |
| Where orchestration lives | Put the queue inside `engine.Manager`; or a separate `studio` service | **`internal/studio`**. Keeps the engine a batch executor, keeps the CLI unaffected, and gives one coordinator for batch + workflow + watch + persistence. |
| Persistence layout | One large state file; or a database | **Hybrid JSON**: a small `state.json` for queue/watch/ledger, one file per run snapshot and per workflow report. Avoids rewriting a huge file on every change and keeps reports inspectable. |
| Workflow UI depth | Read-only list; full runner with JSON editor | **Full runner**. This is the largest product gap; a read-only list would not change the tool. The JSON editor is small once the run path exists; a drag-drop builder is deferred. |
| Queue scope | Batches only; unified batch + workflow | **Unified**. One slot for heavy work matches the machine and makes the queue the single source of truth. |
| Frontend | Rewrite as modules/framework; extend current SPA | **Extend** the current SPA and move command preview to the backend. A rewrite would add risk without improving the new capabilities. |

## Architecture

```
CLI convert / watch / verify / workflow ──► existing engine, workflow, tools
                                             (unchanged)

CLI serve ──► web.Server ──► studio.Studio
                                ├── engine.Manager      (batch executor, one active run)
                                ├── workflow.Run        (workflow executor, one active run)
                                ├── watch.Watcher       (restored targets + ledger)
                                ├── state.Store         (state.json, runs/, workflow-runs/, workflows/)
                                └── event hub           (SSE + snapshots)
```

Dependency rule: `studio` may import `engine`, `workflow`, `watch`, `state`,
`toolchain`, `ffmpeg`; none of those import `studio`, `web` or `cli`.

### New packages

- `internal/state` — versioned JSON store and recovery.
- `internal/studio` — work queue, one-slot orchestration, workflow runs, event
  hub, persistence triggers.
- `internal/fsutil` — atomic replace/write helpers shared by engine, config,
  workflow and state.

### `internal/state`

```
<state-dir>/
  state.json                  queue, active item, history index, watch, ledger
  runs/<run-id>.json          engine.RunSnapshot
  workflow-runs/<id>.json     studio.WorkflowRunSnapshot
  workflows/<name>.json       user workflow documents
```

- Default state dir: `<os.UserConfigDir>/ffbatch`. Override with `serve
  --state DIR` or `FFBATCH_STATE`.
- `state.json` schema 1:

```json
{
  "schema": 1,
  "savedAt": "2026-11-29T12:00:00Z",
  "paused": false,
  "active": null,
  "queue": [],
  "history": [],
  "watch": [{ "id": "watch-001-...", "dir": "D:\\In", "recursive": true, "enabled": true, "addedAt": "..." }],
  "processed": [{ "path": "D:\\In\\a.ts", "size": 123, "mod": "..." }]
}
```

- Limits: 100 batch runs, 100 workflow runs, 100 work-history entries, 50
  queued items, 20,000 ledger entries (oldest pruned). Oversized logs are
  trimmed to the last 500 entries per run when persisting.
- Atomic writes: temp file in the same directory, `Sync`, close, then
  `fsutil.Replace`. State files are `0600` and the state directory `0700` on
  Unix; Windows uses the default ACL.
- Corruption: if `state.json` cannot be parsed, move it to
  `state.corrupt-<timestamp>.json`, start clean, and surface a warning in
  `/api/status` and the UI. A corrupt run/report file is skipped and reported,
  never fatal.
- Versioning: a state file with a **newer** schema than this build is not
  loaded, migrated or overwritten. `serve` refuses to start with a clear error
  explaining that a newer FFBatch wrote the state and pointing at `--state` to
  use a separate directory. This is the only safe choice; silently dropping
  unknown fields would destroy another version’s queue and history. Older
  known schemas are migrated in place (currently identity for schema 1).
- Saving is triggered by lifecycle changes (enqueue, start, finish, pause,
  watch add/remove/patch, ledger update), not by progress events. Every
  persisted mutation is a full atomic rewrite of `state.json`; per-run files
  are written atomically as well.
- Enqueue is durable-before-ack. A failed save rolls back the in-memory queue
  item and returns an error. A failed finish-time save pauses the queue and
  surfaces a retry action rather than pretending the work is stored.

### `internal/studio`

Domain types:

```go
type WorkKind string   // "batch" | "workflow"
type WorkStatus string // "queued" | "running" | "done" | "partial" | "failed" | "canceled" | "interrupted"

type WorkItem struct {
    ID         string
    Kind       WorkKind
    Status     WorkStatus
    Title      string
    CreatedAt  time.Time
    StartedAt  *time.Time
    FinishedAt *time.Time
    Position   int
    RunID      string // batch
    WorkflowID string // workflow run
    Error      string
    Batch      *BatchRequest
    Workflow   *WorkflowRequest
}

type BatchRequest struct {
    Dir        string        // display root
    Files      []string      // frozen at enqueue
    Config     config.Config
    SaveConfig bool
    FileCount  int           // preview when the list is capped
}

type WorkflowRequest struct {
    Name      string
    Workflow  workflow.Workflow // validated snapshot, frozen at enqueue
    Input     string
    OutputDir string
    Overwrite bool
    KeepWork  bool
    Vars      map[string]any
}
```

**Freeze at enqueue, not at start.** A batch request stores the exact file list
the user saw. If only a directory is supplied, `studio` runs the normal scan at
enqueue time and stores the resulting files (up to 10,000; the UI warns when
truncated). The queue therefore shows a real file count, a later folder change
cannot alter queued work, and a restart replays exactly the same batch. To pick
up new files, submit another batch or remove/re-add the watch folder.

**Freeze the workflow document too.** A queued workflow stores the validated
`workflow.Workflow` value, not just a name. Editing or deleting the user JSON
after enqueue cannot change or break a queued run, and a workflow confirmed as
non-destructive cannot become destructive before it starts. The editor still
works on the named file; the queued run is reproducible.

`partial` is a first-class status: a batch with some failed jobs or a workflow
with an `onError: continue` failure maps to `partial`, never silently to `done`.
History and the UI show it distinctly; the processed ledger still records the
jobs that actually succeeded.

Coordinator behavior:

- Exactly one active item. FIFO queue. `paused` stops starting the next item;
  the active item is allowed to finish.
- `EnqueueBatch` and `EnqueueWorkflow` validate the request, persist, then call
  `pump`. The pump runs on a dedicated goroutine and is idempotent.
- Batch execution calls `engine.Manager.Start`, saves the initial snapshot,
  and waits on `Manager.Done(runID)`. Workflow execution calls `workflow.Run`
  with the studio context and event callbacks.
- On finish: update the item, append to history, persist, save the final run
  snapshot/report, update the processed ledger for successful jobs, then pump.
- Cancel active: `Manager.Cancel(runID)` for a batch; cancel the workflow
  context for a workflow. Cancel queued: remove and add a canceled history
  entry. Promote: move a queued item to the front.
- Retry a finished item: `RetryWork(id)` looks up the stored request in history
  and enqueues a new item. Batch retries reuse the original file list; workflow
  retries reuse the frozen workflow document. Interrupted and failed items are
  retryable; done/partial items are retryable only through a new submission
  (the UI does not offer it for done).
- Health gate: before starting an item, the pump asks the injected health
  function. If FFmpeg/FFprobe is unavailable, the pump **holds** the queue
  (does not fail items), sets a queue warning, and retries every 30 seconds
  with jitter. The UI shows “Waiting for FFmpeg”. This prevents a bad startup
  from draining a restored queue into history. A missing drive/share or a
  deleted input is item-specific: `Manager.Start` (or workflow probe) fails
  that item, which moves to history with a clear error, and the pump continues
  with the next item.
- Persistence failure: enqueue only returns success after `state.json` has been
  written durably. If that write fails, the in-memory item is rolled back and
  the API returns `500` with the cause; the queue is unchanged. A failure while
  saving a finish-time state sets `stateWarning`, emits `state.error`, and
  **pauses the queue** so work is not accepted into a state that cannot be
  persisted. The UI shows a banner with “Retry save”, backed by
  `POST /api/state/save`. Existing in-memory history is not discarded.
- Shutdown: stop the watcher, cancel the active item, wait for it to settle,
  persist, then `Manager.Shutdown`.
- Restore:
  - queued items stay queued and auto-start unless `paused`;
  - a running item becomes `interrupted` with a clear error;
  - a running batch snapshot becomes canceled with pending/running jobs marked
    canceled (`"interrupted by restart"`); it is never auto-resumed and is
    imported into Runs so the evidence is not lost;
  - a running workflow snapshot becomes `interrupted`; its last known steps are
    kept, and a synthetic failed report (`"interrupted by restart"`) is stored
    so the history entry and report download still work;
  - completed runs/reports are imported into history;
  - watch targets are restored and the ledger marks previously completed files
    as launched. Files that arrived while the server was down are treated as
    new and go through the normal settle window; the ledger only suppresses
    files whose fingerprint was completed.
- Interfaces for testability:

```go
type BatchRunner interface {
    Start(ctx context.Context, cfg config.Config, paths []string) (*engine.RunSnapshot, error)
    Cancel(id string) error
    Done(id string) (<-chan struct{}, bool)
    Snapshot(id string) (*engine.RunSnapshot, bool)
}
type WorkflowRunner interface {
    Run(ctx context.Context, wf workflow.Workflow, opts workflow.Options) (*workflow.Report, error)
}
```

The production adapters wrap `*engine.Manager` and the `workflow` package.
Tests use fakes for deterministic queue tests.

#### Workflow snapshots

`workflow.Report` is the final audit document. The live view needs more, so
`studio` owns an envelope:

```go
type WorkflowRunSnapshot struct {
    ID          string
    Workflow    string
    Status      string // running | done | partial | failed | canceled | interrupted
    Input       string
    OutputDir   string
    WorkDir     string
    StartedAt   time.Time
    FinishedAt  *time.Time
    CurrentStep string
    Progress    float64
    Steps       []workflow.StepReport
    Log         []LogEntry
    Error       string
    Report      *workflow.Report // final or synthetic
}
```

- Written when the workflow starts, on every step transition (`started`,
  `finished`, `skipped`, `failed`), and when it finishes. Progress events only
  update memory; a progress-only persist is throttled to once per second so a
  long encode does not rewrite the file 50 times a minute.
- A crash leaves the last snapshot with status `running`; restore rewrites it to
  `interrupted`, keeps the steps seen so far, and synthesizes a failed report.
- `GET /api/workflow-runs/{id}` serves the snapshot; the report download route
  serves `Report` when present and the snapshot otherwise.
- `workflow.Event` for `finished` carries the final `*Report` so an embedder
  does not need the return value; the CLI can ignore it.

#### Watch ledger and watcher interaction

The ledger is `{path, size, mod}` and is deduplicated by absolute path. A source
is recorded when a batch job finishes as `done` or `skipped` (skipped means the
output already existed), or when a workflow run finishes and its input still
exists under a watched folder. Failed/canceled jobs are not recorded. The
fingerprint is the **pre-conversion** size and modification time captured at
plan/probe time (`Job.SizeBytes` plus a new `Job.SourceMTime`); recording a
post-change fingerprint could wrongly suppress a source that changed during
conversion. An archived or deleted source stays in the ledger harmlessly
because the path no longer matches a scan.

- On restore, the watcher treats every existing candidate as pending unless its
  fingerprint matches the ledger. Completed files are therefore suppressed;
  files that arrived while the server was down are converted after the normal
  settle window.
- While a batch or workflow is active, the watcher still enqueues one settled
  batch per tick. It marks files launched only after `EnqueueBatch` succeeds.
  If the queue is full (50 items) or paused, the watcher leaves files pending
  and retries with its normal backoff; nothing is lost.
- A paused queue blocks watch submissions as well as manual starts. Pending
  files stay in the watcher’s in-memory pending count and are enqueued when the
  queue resumes. This keeps a maintenance pause from filling the queue.
- Ledger entries are pruned to 20,000, oldest first, on save.

### Engine additions (`internal/engine`)

- `Manager.Restore(snapshots []*RunSnapshot)` imports terminal snapshots,
  newest first, de-duplicates by ID and respects the history limit (raised to
  100). It never sets an active run.
- `Manager.Done(id) (<-chan struct{}, bool)` returns a channel closed when the
  run leaves the active slot. `Run` gains an unexported `done chan struct{}`.
- Planning: a missing input becomes a failed job with a clear error instead of
  aborting the whole batch. A file that disappears between plan and probe still
  fails only its own job.
- `Job` gains `sourceMTime` persistence (`SourceMTime *time.Time`, JSON
  `sourceMTime`) captured at plan time for the watch ledger, and
  `ExecutedCommand string` (JSON `executedCommand`) holding the real argv with
  the `.part` temp path. The existing `Command` stays the human-facing command
  with the final output path, so report compatibility is preserved; the UI
  copies `ExecutedCommand` and labels it as writing through the safe temp file.
  There is no per-stage timeline in v0.6: `Stage`, `StartedAt`, `FinishedAt`
  and the log describe the job without bloating every snapshot.
- Trim-aware progress: the progress parser and ETA use the effective duration
  (`min(trimEnd, source duration) - trimStart`) rather than the full source.
  `expectedDurationMs` clamps `trimEnd` to the source and rejects a start beyond
  the source with a clear error.
- Rename mode: stat and hash the source before moving; after the move, verify
  the destination size and (when hashing is on) re-hash the destination and
  compare with the source hash. Never copy a hash without checking the bytes.
- `historyLimit` becomes 100 to match persistence.

### Workflow additions (`internal/workflow`)

- `Report` gains `ID string` and `Status` remains `done|partial|failed`.
- `Options` gains:

```go
OnEvent    func(Event)
OnProgress func(stepID string, progress ffmpeg.Progress)
```

```go
type Event struct {
    Kind     string // started | step.started | step.finished | step.skipped | step.failed | log | finished
    StepID   string
    StepType string
    Status   string
    Output   string
    Score    float64
    Error    string
    Message  string
    At       time.Time
}
```

- Emit `step.started` before each attempt, `step.finished` after success,
  `step.skipped` for false conditions, `step.failed` after the final failure,
  and `finished` with the report.
- Convert steps pass `OnProgress` into `ffmpeg.RunOptions` with the effective
  duration. Other steps emit status only.
- Cancellation remains context-driven; a canceled report is marked `failed`
  with `context canceled` and the step that was running.
- Existing CLI logging keeps working; `OnEvent` is additive.

### Web layer (`internal/web`)

- `web.Options` takes a `*studio.Studio` instead of a bare manager; the watcher
  moves behind the studio. The server keeps auth, security middleware and
  static assets.
- All mutations remain JSON-only with same-origin checks.
- New endpoints:

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/api/queue` | paused, active, queued, recent history |
| `POST` | `/api/queue/pause` | `{paused: bool}` |
| `DELETE` | `/api/queue/{id}` | cancel queued work |
| `POST` | `/api/queue/{id}/promote` | move to front |
| `POST` | `/api/state/save` | retry a failed state save; unpauses on success |
| `POST` | `/api/work/{id}/retry` | enqueue a failed/interrupted history item from its stored request |
| `POST` | `/api/runs` | enqueue a batch; `202` when queued, `201` when it starts immediately |
| `POST` | `/api/runs/{id}/retry` | enqueue failed inputs from a batch run |
| `GET` | `/api/workflows` | built-ins + user workflows + validation state |
| `GET` | `/api/workflows/{name}` | full workflow JSON |
| `PUT` | `/api/workflows/{name}` | `{json: "..."}` validate and save a user workflow |
| `DELETE` | `/api/workflows/{name}` | delete a user workflow |
| `POST` | `/api/workflows/{name}/run` | enqueue a workflow run (freezes the document) |
| `GET` | `/api/workflow-runs` | persisted workflow history |
| `GET` | `/api/workflow-runs/{id}` | live or persisted workflow snapshot |
| `GET` | `/api/workflow-runs/{id}/report` | download the final or synthetic report |
| `POST` | `/api/workflow-runs/{id}/cancel` | cancel the active workflow run |
| `GET` | `/api/tools` | detected toolchain, cached for 60 s; `?refresh=1` |
| `POST` | `/api/preview` | authoritative FFmpeg command preview |
| `GET` | `/api/fs?path=...&files=1` | folder browser that can include files |

- Existing batch endpoints stay: `/api/runs`, `/api/runs/{id}`, cancel, report,
  `/api/watch`, `/api/doctor`, `/api/config`, `/api/status`, `/api/capabilities`.
- `/api/status` adds `statePath`, `stateWarning`, `queue` counts and
  `workflow` counts.
- Workflow names are slugs (`[a-z0-9][a-z0-9-]*`), cannot collide with built-in
  names, and `..` is rejected. Saves are restricted to the state workflows
  directory.
- `/api/preview` accepts `{config, input?, output?}`. If `input` exists it is
  probed; otherwise the builder runs with no probe info and placeholder paths.
  It returns `{command, warnings}`. This removes the duplicated argv logic in
  `app.js`.
- Health is rechecked by `/api/doctor` and, at most once every 10 seconds,
  when a start is requested while the cached health is bad. Installing FFmpeg
  no longer requires a server restart.
- Auth: the `?token=` query is honored even when a stale cookie exists; a valid
  query token replaces the cookie.

### SSE

- One studio event stream. On connect the server sends a `snapshot` event with
  status, queue, active run and active workflow. This is the resync point.
- Event types: existing `run.*`, `job.*`, `log`; new `queue.updated`,
  `work.started`, `work.finished`, `workflow.started`, `workflow.step`,
  `workflow.progress`, `workflow.log`, `workflow.finished`, `state.error`.
- Slow clients still never block work. The UI refetches the active
  run/workflow on reconnect and when the tab becomes visible, so a dropped
  delta cannot leave a stale percentage forever.
- Each SSE write uses `http.ResponseController.SetWriteDeadline` (15 s) so a
  stalled client cannot hold a goroutine indefinitely.

### UI

Navigation becomes: **Convert · Queue · Workflows · Watch · Runs · Tools ·
Doctor** (7 items, existing sidebar patterns).

**Queue**

```
Queue                                      [Pause queue]
─────────────────────────────────────────────────────────
ACTIVE  Remux → MP4 · 4 files          running   62%
        D:\Recordings → D:\Converted   [Cancel] [Open run]

NEXT
1  AV1 quality · master.mov            workflow   [Remove] [Promote]
2  Encode → HEVC · 12 files            batch      [Remove] [Promote]
3  HLS delivery · movie.mp4            workflow   [Remove] [Promote]
```

- Empty state: “Queue is empty. Start a batch or a workflow and it will wait
  here.”
- Paused banner explains that the active job continues but nothing new starts.
  A separate banner appears when the queue paused itself because state could
  not be saved, with a “Retry save” action.
- “Waiting for FFmpeg” banner when the health gate holds the queue.
- History below the queue with the last 20 work items and their result;
  failed/interrupted items offer “Retry” and use their frozen request.

**Workflows**

```
Built-in                   multi-delivery                    [Edit JSON] [Run]
multi-delivery             H.264 MP4 + AV1 + VMAF + FLAC
ts-repair                  ───────────────────────────────────────────────
av1-quality                probe → h264 → av1 → vmaf → flac → copy
...                        [Input file............] [Browse]
My workflows               [Output folder......... ] [Browse]
my-archive                 [ ] Overwrite existing outputs
                           [Run workflow]

LIVE RUN  wfrun-...  running  step 3 of 6
✓ probe       0.4s
✓ h264        2m 14s   100%
● av1         38%      1.9x   ETA 4m 02s
○ vmaf
○ flac
○ copy
[Cancel] [Download report] [Open output]
```

- Clicking a workflow shows its steps, description, source (built-in/user) and
  a destructive-step warning if it contains `delete`.
- The JSON editor is a modal with a monospace textarea, “Validate”, “Save” and
  the server’s parse error. Built-ins are duplicated into a user workflow
  before editing.
- Workflow history lists persisted runs with status, duration, score and a
  report download.

**Tools**

```
FFmpeg        ready    7.1.1    C:\ffmpeg\bin\ffmpeg.exe
ffprobe       ready    7.1.1    C:\ffmpeg\bin\ffprobe.exe
mkvmerge      missing           install MKVToolNix
MP4Box        missing           optional HLS/DASH backend
yt-dlp        ready    2026...  C:\Tools\yt-dlp.exe
libvmaf       ready            VMAF quality gates
[Refresh]
```

**Runs**

- Each job row expands to show: stage and timings, the executed command with
  copy (the safe `.part` command), warnings, verification result and reason,
  source/output SHA-256 with copy, archive path, output size, and “Open output
  folder”. The display command with the final path stays available separately
  for reading, not for blind copy-and-run.
- A run header shows queued/active status and a link back to the queue.
- Fix the cancel button label reset, AV1 recipe chip, trim help text, and
  add `aria-pressed`/`aria-live` where the audit found them missing.

**Shared UI behavior**

- No `innerHTML` with user data; keep `textContent`.
- New views use the existing card/token system; light and dark themes.
- Mobile: the new views stack, queue actions remain reachable, workflow editor
  goes full-screen, touch targets at least 40 px.
- Poll `/api/queue` and `/api/workflows` only on view entry and SSE events, not
  on a timer, except the existing Watch poll.

## Safety and atomicity

### `internal/fsutil`

```go
func Replace(src, dst string) error          // safe replace with backup fallback
func WriteFile(path string, data []byte, perm fs.FileMode) error
func Recover(path string) error              // restore <path>.ffbatch-bak if <path> is missing
```

`Replace`:

1. Try `os.Rename(src, dst)`; on success, fsync the parent directory on Unix.
2. If the destination exists, rename it to `dst + ".ffbatch-bak"`; retry the
   rename; on success remove the backup; on failure restore the backup and
   return the error.
3. If a stale `.ffbatch-bak` exists, `Recover` runs first.

Used by the engine commit path (`replaceFile`, `moveFile` overwrite), config
save, workflow save and state save. This closes the current remove-then-rename
window where a failed retry loses the old file.

### Other safety work

- Rename mode hashes and compares the destination before reporting success.
- A batch with missing inputs fails those jobs, not the run.
- Trim duration validation is bounded and explicit; no silent skip when the
  start is beyond EOF.
- The processed ledger prevents watched sources from being converted again
  after restart.
- An interrupted run is never resumed mid-FFmpeg. Partial `.part` files are
  left in place for inspection and are documented; they are never blindly
  deleted.
- Workflow editing is limited to the state workflows directory. Running a
  workflow that contains `delete` requires a confirmation in the UI; the API
  documents that workflow JSON is trusted input.
- State files use restrictive permissions and contain paths, not secrets.

## Testing

### Unit

- `state`: round-trip, caps, corrupt quarantine, atomic save, run/report file
  load/save, ledger pruning.
- `fsutil`: replace over existing, backup fallback failure preserves the old
  file, recover after a simulated crash, write permissions.
- `studio`: queue order, pause, promote, cancel queued, cancel active, failure
  moves to history, partial status mapping, frozen batch input lists and frozen
  workflow documents, persistence snapshots, restore of queued/interrupted
  items, health gate hold/backoff, state-save rollback and pause, retry from
  history, ledger update, one-slot guarantee with fake runners.
- `engine`: `Restore`, `Done`, missing input planning, trim-aware duration and
  progress, rename hash comparison, source mtime and executed command fields.
- `workflow`: event sequence, progress forwarding, cancellation, report ID,
  finished-event report.
- `watch`: restore targets, ledger marking, files that arrived while offline
  are pending, paused/full queue leaves files pending, no duplicate launch after
  restart.
- `state`: newer-schema refusal, corrupt quarantine, save failure injection,
  run/report persistence.

### HTTP

- Queue endpoints, workflow list/show/save/delete/run, workflow report, retry,
  state save, tools, preview, files mode, status fields.
- Workflow save rejects invalid JSON, unknown fields, reserved names, path
  traversal.
- Enqueue while active returns `202` and a queue item; cancel/promote work.
- A failed state save returns `500` and leaves the queue unchanged; a
  finish-time save failure pauses the queue and `POST /api/state/save` recovers.
- SSE sends a `snapshot` event and workflow events.
- Auth still wraps every new route.
- Token query replaces a stale cookie.

### Integration / E2E

- Generate a small clip with FFmpeg, enqueue two batches through the studio
  with one worker, assert FIFO execution and persisted history.
- Run a tiny user workflow (probe → convert) through the studio and assert step
  events, output, report and cancellation.
- Kill and rebuild the studio from the same state dir: queued work resumes,
  running work is interrupted, watch targets return, history is intact.
- Existing engine/workflow integration tests keep running; CI gets
  `go test -race ./...` and uploads coverage.

### Manual acceptance

1. Start `ffbatch serve`, queue three batches, watch them run in order.
2. Kill the process mid-batch; restart; confirm history, interrupted state,
   restored watch folder and resumed queue.
3. Run `multi-delivery` from the dashboard; watch steps and progress; cancel a
   second run; download a report.
4. Edit a workflow, save invalid JSON, see the error, fix and save.
5. Remove a destination file while a job is committing (or use the failure
   test) and confirm the old output survives.
6. Check light/dark, keyboard focus, screen-reader labels, and a 375 px
   viewport.

## Migration and compatibility

- First launch creates the state directory; existing config is untouched.
- On upgrade, no existing runs exist to migrate. Reports from v0.5 remain valid
  manifests.
- API additions are additive. `POST /api/runs` gains a `202` queued response;
  the dashboard handles both. Document this in `docs/API.md`.
- `workflow.Report` gains `id`; existing JSON fields are unchanged.
- `ffbatch serve` gains `--state`; `FFBATCH_STATE` is honored.
- Existing CLI flags, output formats and exit codes are unchanged.
- Version becomes `0.6.0`; `CHANGELOG.md` gets a full entry.

## Risks and mitigations

| Risk | Mitigation |
| --- | --- |
| Queue/persistence bugs lose work | Fake-runner unit tests, restart E2E, atomic state writes, no auto-resume of running work |
| Windows replace fallback deletes a good file | Backup-first algorithm, failure-injection test, `Recover` on load |
| Workflow UI creates a large frontend change | New views isolated by section, existing helpers reused, manual viewport/theme pass |
| State file grows without bound | Per-run files, log trimming, caps, ledger pruning |
| Two servers share a state dir | Documented single-instance rule; atomic writes prevent torn files; lock file deferred |
| Workflow JSON edits allow destructive paths | Slug/path restrictions, destructive badge + confirm, docs |
| SSE deltas dropped | Snapshot on connect, refetch on reconnect/visibility, write deadlines |
| Scope creep into GPU/HDR | Explicit non-goals; v0.7 design starts after this release |

## Acceptance criteria

- [ ] A queued batch or workflow survives restart and starts automatically
      unless the queue is paused.
- [ ] A queued batch keeps the exact file list it showed, and a queued workflow
      keeps the exact validated document, even if the folder or JSON changes.
- [ ] An active run killed by a restart is shown as interrupted, with no
      silent resume and no lost history or workflow steps.
- [ ] Watch folders and the processed ledger survive restart; completed files
      are not converted again; files that arrived while offline are.
- [ ] Workflows can be listed, run, canceled, edited, saved, reports
      downloaded, and history survives restart.
- [ ] Live workflow steps and convert progress appear in the dashboard.
- [ ] A partial batch or workflow is labeled partial, not done.
- [ ] When state cannot be saved, enqueue fails cleanly or the queue pauses
      with a retry action; nothing is silently dropped.
- [ ] Tools appear in the dashboard with versions, paths and hints.
- [ ] Runs expose command, warnings, verification and hashes per job.
- [ ] Atomic replace preserves the old destination when the final rename fails.
- [ ] Trimmed jobs reach 100 % and verification accepts a clamped trim end.
- [ ] Installing FFmpeg after launch is detected without a restart.
- [ ] `go test ./...`, `go test -race ./...`, `go vet ./...` and the build pass
      on Windows and Linux CI.
- [ ] README, API, ARCHITECTURE, WORKFLOWS and CHANGELOG describe v0.6.0.

## Builder calls recorded

These are decisions made during design, not user requirements:

- The queue is FIFO with promote-to-front; no arbitrary reorder in v0.6.
- Running work is marked interrupted, not resumed, because resuming a partially
  written FFmpeg output is unsafe.
- Workflows and batches share one execution slot to keep CPU/disk predictable.
- Built-in workflow names are reserved; user workflows get a slug and live in
  the state directory.
- The dashboard stays a single `app.js` in this release; command preview moves
  to the backend to remove duplicated argv logic.
- State-directory locking is deferred; single-instance use is documented.
- Batch file lists are frozen at enqueue by scanning once; the queue count is
  real and a later folder change cannot alter the work.
- Queued workflows store the validated workflow document; name-only references
  would let edits or deletions change work after confirmation.
- A missing FFmpeg/ffprobe holds the queue with a 30 s retry; item-specific
  failures (missing drive/input) fail only that item.
- `partial` is a first-class work status and is never folded into `done`.
- The watch ledger fingerprints the pre-conversion size/modtime, records
  `done` and output-skipped jobs only, and is deduplicated by path.
- The watcher still enqueues while work is active, up to the queue cap; a paused
  queue blocks submissions and leaves files pending.
- Workflow snapshots are a `studio` envelope around the final report, persisted
  on step transitions and throttled progress, not only at finish.
- Enqueue is durable-before-ack; finish-time save failure pauses the queue and
  offers a retry rather than silently losing history.
- The Runs detail shows the executed safe command and no per-stage timeline;
  it reuses the existing stage/timing fields.
- A newer state schema refuses to start instead of quarantining or overwriting;
  only corrupt files are quarantined.
- The workflow report download route and the extra job fields are additive;
  existing v0.5 report fields and endpoints keep their meaning.
