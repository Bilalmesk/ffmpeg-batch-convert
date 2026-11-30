# Architecture

FFBatch is deliberately dependency-free: the entire backend is the Go standard
library, and the dashboard is plain HTML/CSS/JavaScript embedded with
`go:embed`. This document explains how the pieces fit together.

## Package graph

```
main.go                  release/build entry point
cmd/ffbatch/main.go      go-install entry point
        │
        └── cli
             ├── config
             ├── doctor
             ├── engine
             │    ├── disk
             │    ├── ffmpeg   (encoder matrix, HDR policy, filters)
             │    ├── hashutil
             │    ├── mediainfo (deep facts)
             │    └── units
             ├── analysis
             ├── sheet
             ├── tune
             ├── watch
             │    └── engine
             ├── state
             │    ├── engine
             │    ├── config
             │    ├── workflow
             │    └── fsutil
             ├── studio
             │    ├── state
             │    ├── engine
             │    ├── workflow
             │    └── watch
             ├── fsutil
             ├── web
             │    ├── studio
             │    ├── doctor
             │    └── config
             ├── ffmpeg
             ├── audio
             ├── hashutil
             ├── muxer
             ├── packager
             ├── quality
             ├── toolchain
             ├── workflow
             ├── ytdlp
             ├── term
             └── version
```

No package imports `cli` or `web`; the engine can be embedded in another
program without pulling in HTTP or terminal code.

## Durable studio

`internal/studio` owns one queue and one execution slot shared by batch runs and
workflow runs. `internal/state` persists a small `state.json` (queue, active
item, history index, watch targets and processed ledger) plus one JSON file per
batch snapshot and per workflow run. Writes use `internal/fsutil` (temp file,
sync, atomic replace with a backup fallback). Enqueue is durable before the API
acknowledges it; a finish-time write failure pauses the queue and exposes a
retry.

On startup the studio restores queued work, imports terminal runs, restores
watch targets, and marks any active item or running batch/workflow as
interrupted. A partial `.part` file is never auto-deleted or resumed. A newer
state schema refuses to start; corrupt state is quarantined. Workflow requests
store the validated document at enqueue, and batch requests store the exact
file list, so later edits cannot change queued work.

The dashboard is a client of the studio: `/api/queue`, `/api/workflows`,
`/api/workflow-runs`, `/api/tools` and the SSE snapshot. Workflow progress uses
`workflow.Options.OnProgress`; step transitions use `OnEvent`.

## Hard media

`ffmpeg.SelectEncoder` is a pure matrix over codec, desired bit depth, exposed
encoders and probed usable families. Auto order is NVENC → VideoToolbox → QSV →
AMF → VAAPI → software. `ProbeUsable` runs a tiny null encode per family because
`ffmpeg -encoders` lists build support, not a working driver.

`ResolveVideoPolicy` decides bit depth and HDR mode before selecting an encoder,
so a 10-bit HDR preserve request skips 8-bit-only QSV. Tonemapping uses
`zscale`/`tonemap` and writes BT.709; preserve copies colour metadata. Odd
dimensions are padded, never cropped, and verification accepts the one-pixel
growth. A hardware run that fails or verifies badly is retried once in software.

`internal/analysis` turns deep `mediainfo` facts into warnings;
`internal/sheet` builds the one-image contact sheet. Both are CLI-first.

## Adaptive tune

`internal/tune` implements `ffbatch tune`. It probes the input, computes evenly
spaced sample positions (or one whole-file sample for short files), and extracts
each as a stream-copy MKV so HDR metadata, bit depth and rotation survive. Each
window snaps to the nearest source keyframe within a 30-second probe, the trim
start constrains the search range, repeated keyframes are merged, a frame cap
bounds the window, and the probed duration (not the requested one) feeds the
estimate. Sources without a usable frame rate, or a trimmed range with no
keyframe inside it, fail before encoding rather than sampling the wrong
content. A binary search over the codec's CRF range runs `ffmpeg.Build` on
every sample with the same encoder/HDR policy as the full encode, then scores
each candidate with `quality.Measure`. The candidate score is the minimum across
samples.

`quality.Request.ReferenceFilter` applies the tonemap/pad chain to the reference
side, so an SDR candidate is scored against a tonemapped reference instead of a
raw HDR frame. `ffmpeg.AnalysisFilter` is the exported helper that builds it.

If a hardware sample fails and the software retry succeeds, the search records
`latched` plus a warning, re-measures every candidate on software (hardware
scores are never reused), and the CLI pins the full run to software. The full
encode is not a second encoder path: `runBatchWithResult` runs the normal engine
and returns the final `RunSnapshot` for the combined `--json` document.
Search-only mode returns the tune report only. Tuning is deliberately CLI-only.

## Lifecycle of a batch

```
Start(ctx, cfg, paths)
  ├─ validate config
  ├─ collectInputs: expand folders, de-duplicate, sort
  ├─ Plan: choose output paths, apply overwrite policy, mark initial skips
  ├─ create Run + context, register in Manager.history
  ├─ broadcast run.started (with a full job snapshot)
  └─ go execute(runCtx, run)
        ├─ N worker goroutines read from jobsCh
        │    ├─ probe with ffprobe
        │    ├─ hash the source (when requested or required)
        │    ├─ build argv
        │    ├─ write to a .part temp file
        │    ├─ parse -progress pipe:1
        │    ├─ verify the temp output (codec/resolution/duration/audio)
        │    ├─ hash the output
        │    ├─ commit with rename
        │    └─ optionally archive or delete the source
        └─ producer feeds pending jobs, handles cancellation
```

The Manager allows **one active run** at a time. A second `Start` returns
`ErrBusy`; the dashboard surfaces this as HTTP 409. History keeps the last 30
runs in memory.

## Concurrency and locking

- `Manager.mu` guards all run/job fields and the subscriber map. Every mutation
  and every snapshot happens under it.
- Job mutations are wrapped in `setJob`, which copies the job and the run
  summary **inside** the lock, then broadcasts **outside** it. This prevents
  deadlocks and data races.
- Progress events are emitted at most every 500 ms per job by `ffmpeg.Run` and
  are sent to subscribers with a non-blocking `select`. A slow browser can
  never stall FFmpeg.
- `run.started` and `run.finished` carry the full job list so a client that
  missed progress messages can still converge.
- Work is distributed through an unbuffered channel. When the context is
  cancelled, the producer and workers mark remaining jobs `canceled`, and
  `exec.CommandContext` kills the FFmpeg process.

## Watch folders

`internal/watch` is independent of HTTP and the terminal. It is constructed
with four injected functions: current config, busy check, launcher and event
callback. The dashboard uses the live server config and the shared Manager;
the CLI uses the parsed flags and blocks inside the launcher while its renderer
follows the run.

On every poll it scans each enabled folder and keeps a small state machine per
file:

```
new → settling(size/mtime stable for N seconds) → launched → (unchanged) ignored
                                                        └─ source changes → settling
```

Only one batch is returned per tick, so multiple watched folders cannot race
into `ErrBusy`; the others remain pending. Files under the configured output or
archive folder and files already in the target container are excluded.
Overlapping folders are rejected at add time. A failed launch backs the target
off before retrying. Watched folders and their state live in memory for the life
of the process.

## Trim and audio selection

Trim uses **output-side** `-ss` followed by `-t duration`. Input-side seeking is
tempting (it is faster) but on a transport stream whose first keyframe is after
the seek point, FFmpeg can lose the video stream entirely. Output-side seeking
is reliable for both copy and encode. For MP4 stream copy it also adds
`-copyinkf` so the first packets at the cut are not dropped; the trade-off is a
possible brief non-keyframe at the start, which is why Encode mode is documented
as the frame-accurate option.

`audioTracks` is resolved after `ffprobe`: all streams, the first stream, or
every stream matching an ISO 639 language tag. A missing preferred language
falls back to the first stream with a job warning. The selected indices are
mapped explicitly, so dropped tracks are never decoded.

## Progress parsing

FFmpeg is invoked with:

```
-progress pipe:1 -nostats -stats_period 0.5
```

`stdout` carries key=value blocks terminated by `progress=continue|end`.
`stderr` is captured into a 64 KiB tail buffer so a failure can be summarised
without holding an unbounded log in memory.

`ffmpeg.Parser` turns the keys into a `Progress` sample:

- `out_time_us` / `out_time_ms` (both are microseconds in FFmpeg) → elapsed
- probed duration → percentage
- `speed=1.5x` + remaining media → wall-clock ETA
- `progress=end` → 100 %

The percentage is clamped below 100 % until the process actually exits, so a
job cannot look finished while it is still muxing.

## Output commit

FFmpeg writes to a hidden temporary file in the destination folder:

```
.episode.ffbatch-job-003.part.mp4
```

The extension is preserved so FFmpeg can infer the muxer. On success:

1. If verification is enabled (the default), `ffprobe` the temp file and compare
   it with the source and the plan: video codec, resolution, duration within a
   bounded tolerance, and the expected audio-track count. A failure deletes the
   temp file and fails the job.
2. When hashing is enabled (or forced by archive/delete), stream SHA-256 over the
   source before conversion and over the temp output after verification.
3. If the destination appeared during the run, apply the overwrite policy again.
4. `replaceFile` renames over the destination (removing it first on Windows,
   where `os.Rename` refuses to replace).
5. The output size is recorded, then the source is archived or deleted only if
   requested and only after its size/mtime are re-checked.

On failure or cancellation the temporary file is removed. Cross-device renames
(in rename mode) fall back to copy + fsync + replace + size check + delete.

## Pro toolchain

The optional integrations are deliberately outside the engine:

- `internal/toolchain` detects tools, versions, capabilities and install hints.
  It only uses `exec.LookPath` and short `--version` calls.
- `internal/muxer` builds MKVToolNix argv. It never runs a shell and does not
  re-encode.
- `internal/packager` builds HLS/DASH plans. FFmpeg is the default backend;
  MP4Box and Bento4 are opt-in.
- `internal/quality` runs FFmpeg filters (`libvmaf`, `ssim`, `psnr`) against a
  reference and parses the result. VMAF writes its JSON log into a temporary
  working directory so Windows paths never need filter escaping.
- `internal/ytdlp` builds yt-dlp argv, including a persistent download archive.
- `internal/audio` builds audio-only extraction commands and output paths.
- AV1 is part of the normal `ffmpeg.Build` path and therefore inherits
  verification, hashing, archiving and reports.

No package imports `cli` or `web`. Optional tools are only executed by the
commands that need them; `convert` still works with FFmpeg alone.

## Workflows

`internal/workflow` is a sequential, typed pipeline engine. A workflow is JSON,
validated with `DisallowUnknownFields`, and each step is one of `probe`,
`convert`, `quality`, `mux`, `package`, `audio`, `copy` or `delete`. There is no
shell step.

- The engine builds a context from `input`, `base`, `ext`, `work`, `outputDir`,
  `probe.*` and `steps.ID.*`, resolves `{{...}}` templates recursively and
  evaluates structured conditions.
- `convert` reuses `ffmpeg.Build`, `engine.VerifyOutput`, the same SHA-256 helper
  and an atomic commit, so workflow outputs get the same guarantees as batch
  outputs.
- `mux`, `package` and `audio` reuse the same command builders as the standalone
  commands; `package` runs FFmpeg DASH with its working directory set to the
  output folder so segment templates stay next to the manifest.
- Work happens in a temporary directory that is removed unless `--keep-work` is
  set. Cross-volume copies are fsynced and size-checked before rename.
- Built-in workflows live in `builtins.go`; users can `init` a copy and edit the
  JSON without recompiling.

## Trusted pipeline

The verification, hashing and archive logic lives in `engine/verify.go` and
`engine/safety.go`:

- `verificationRequired` is true for the default `verifyOutput`, and is forced
  when a source will be archived or deleted. `hashingRequired` is forced for the
  same destructive operations.
- `ensureOutputSpace` asks `internal/disk` for the free bytes on the destination
  volume and compares them with a conservative estimate (source size plus
  headroom, more for encode).
- `archiveSource` preserves the path relative to the run root, refuses to
  overwrite the source, creates the destination tree, and delegates to the
  crash-safe `moveFile`.
- Reports contain a schema number and generator version, plus `verified`,
  `verification`, `sourceSha256`, `outputSha256` and `sourceArchivedTo`.
  `ffbatch verify --manifest` reads the same JSON and checks size, output hash
  and the source hash at the original or archived path.

## Overwrite planning

| Policy | At plan time | At commit time |
| --- | --- | --- |
| `skip` | Mark `skipped` with a reason | Clean temp, mark skipped |
| `number` | Find `name (n).ext` that is free on disk | Re-number if needed |
| `overwrite` | Keep the path | Remove and replace |
| `fail` | Mark `failed` | Fail the job |

Two inputs that resolve to the same output are disambiguated with a numbered
suffix and a warning, regardless of policy.

## Configuration

`config.Config` is flat, so partial JSON files and CLI overrides merge
predictably. Loading starts from `Default()`, unmarshals over it, then
normalises and validates. Validation is strict enough to catch typos in
enums, CRF ranges, audio bitrate syntax, aspect ratios and extension lists.
Video codecs are `h264`, `h265` and `av1`; AV1 CRF has its own 0–63 range.
`Tools` maps optional tool IDs to explicit executable paths.

The web server owns the mutable copy (`cfgMu`). A start request may carry its
own config; it is validated, used for that run, and optionally persisted.

## Web layer

- `http.ServeMux` with Go 1.22 method/wildcard patterns.
- Middleware enforces JSON content type and same-origin for mutations, and sets
  CSP, `X-Frame-Options`, `X-Content-Type-Options` and `Referrer-Policy`.
- Optional bearer authentication wraps the whole router. The `?token=` flow sets
  a hashed-comparison, HttpOnly, SameSite=Strict cookie and redirects to the
  dashboard root. A non-loopback bind is rejected by the CLI unless a token or
  `--insecure` is present. A loopback bind also rejects non-loopback `Host`
  headers, so DNS-rebinding pages cannot reach the local API.
- SSE uses a subscriber channel per client, a 15-second keepalive comment and
  `retry: 3000`.
- `GET /api/fs` is a server-side folder browser because browsers cannot expose
  absolute local paths through a file picker.
- **Watch** endpoints are thin wrappers over `internal/watch`; the UI polls
  `/api/watch` every three seconds while the Watch tab is open, and refreshes
  immediately on run start/finish events.
- **Retry** rebuilds a new run from the failed inputs of an existing run via
  `Manager.Start`, reusing the original configuration.
- The UI holds a single copy of the active run, merges job deltas by id and
  rebuilds rows only when the run changes. Progress events update a row in
  place, keeping thousands of jobs responsive.
- Every dynamic string is written with `textContent`; no user-controlled HTML
  is injected.

## Testing

- Table-driven tests for config validation, argv generation, progress parsing,
  frame-rate parsing, path planning, collision numbering, file commit and
  rename fallbacks.
- Verification tests cover truncation, resolution changes, audio loss, audio
  policies, codec mismatch and trim durations without needing FFmpeg.
- Manifest tests cover passing outputs, skipped jobs, missing files, exact-size
  mismatches and tampered hashes.
- HTTP tests use `httptest` against the real router, covering static assets,
  token authentication, config updates, scanning, traversal-free folder browsing
  and security middleware.
- An optional end-to-end test generates a real clip with FFmpeg, converts it with
  verification and hashing forced on, archives the source and checks the report.
  It skips automatically when FFmpeg is not installed; CI runs it on Ubuntu.
- AV1 tests cover SVT-AV1, libaom and rav1e argv plus the MP4 tag and TS warning.
- Quality tests cover VMAF JSON parsing, SSIM/PSNR output parsing and a real
  identical-clip measurement that skips when libvmaf is absent.
- MKVToolNix, HLS/DASH and yt-dlp tests cover argv construction; integration
  tests run real muxing/packaging when those tools are installed.
- Audio tests cover format/bitrate/normalization argv and a real FLAC extraction
  that probes the result with `ProbeAny`.
- Workflow tests cover strict parsing, templates, conditions, built-in validation
  and real runs for `ts-repair`, `mkv-preserve`, `hls-delivery`, audio extraction
  and AV1 → SSIM gate → copy. Event tests cover step ordering, report IDs and
  the finished report.
- Tune tests cover sample positions, stream-copy extraction, binary search,
  impossible targets, defaults, HDR reference filtering and the CLI
  search-only/full JSON paths.
- Hard-media tests cover HDR10/HLG/10-bit probe fixtures, rotation/VFR/chapter/
  attachment parsing, analysis warnings, encoder selection, hardware argv,
  tonemap/pad/downmix filters, colour/depth verification, a real NVENC→software
  fallback, analyze JSON, and a rendered contact sheet.
- State tests cover round-trip, newer-schema refusal, corruption quarantine,
  caps, run snapshots and workflow document validation. Studio tests use fake
  runners for queue order, pause, promote, cancel, retry, health gating,
  save-failure rollback/pause, restore of queued and interrupted work, the
  processed ledger and one shared execution slot. File utilities test backup
  restore after an injected final-rename failure.
