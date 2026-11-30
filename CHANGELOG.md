# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [0.8.0] - 2026-11-30

### Added

- **`ffbatch tune`**: samples the real file, searches CRF against a VMAF, SSIM
  or PSNR target with a binary search, then runs the normal verified encode at
  the chosen value.
- Every candidate CRF, its minimum sample score, mean sample bytes and the
  estimated full size are reported; `--search-only` stops before the full encode
  and `--json` includes the report (plus the final `run` snapshot at the top
  level when encoding).
- **HDR-aware reference scoring**: `quality.Request.ReferenceFilter` applies the
  same tonemap/pad chain to the reference, so an SDR candidate is scored against
  a tonemapped reference while sample extraction stays stream-copy.
- Hardware latch: a failed hardware sample retries in software, the search
  re-measures every candidate on software and the full encode is pinned to
  `encoder=software`; the report records `latched` and a warning.
- Samples honour trimming, snap to nearby keyframes, merge repeated windows,
  use one whole-file sample for short inputs, are frame-capped to the requested
  window, and report their actual keyframe start and probed duration.
- `--keep-samples` preserves the temporary clips and their paths in the report.

### Changed

- `ffmpeg.AnalysisFilter` is exported for building the reference filter.
- `runBatchWithResult` exposes the final engine snapshot for combined JSON.

### Fixed

- The dashboard no longer overflows on narrow screens; the folder picker fits
  the mobile viewport, the workflow list scrolls instead of shrinking its
  descriptions, and the launch card stops covering the command preview on short
  viewports.
- `Delete sources after success` now asks for confirmation and shows the scope
  before a batch starts.
- Loopback dashboard requests reject non-loopback `Host` headers, closing a
  DNS-rebinding path to the local API.
- Action buttons have contextual accessible names, selected filters/workflows
  expose their state, view changes move focus to the new heading, and form
  failures appear in an inline alert as well as a toast.
- Primary actions and the skip link use contrast-safe colors.
- Card hierarchy now keeps Doctor’s install help attached to its environment panel,
  uses an inset Tools list instead of nested mini-cards, and gives empty Queue,
  Finished, Workflows, Runs and Watch cards an icon, explanation and next action.
- Empty queues disable the pause control, and finished queue rows expose an Open
  action.
- Doctor reports absent optional hardware as informational rather than warnings;
  toolchain detection runs with bounded concurrency, Doctor results are cached
  briefly with **Re-run checks** bypassing the cache, and version probes retry
  once after a transient launch failure.
- The README dashboard screenshots now show the current seven-view v0.8 shell.

### Notes

- Tune is CLI-only: there is no dashboard/workflow tune step, target-size mode
  or two-pass encoding.
- Defaults: 3 × 8-second samples; VMAF 93, SSIM 0.95, PSNR 40; H.264 CRF 16–36,
  H.265 18–38, AV1 20–50.

## [0.7.0] - 2026-11-30

### Added

- **Hardware encoding** for NVENC, QSV, AMF, VAAPI and VideoToolbox with
  capability probing, family-aware presets/quality and one automatic software
  retry when hardware fails or produces a bad output.
- **HDR and 10-bit** probing, auto preserve/tonemap policy, HDR10/HLG
  detection, BT.709 tonemapping (`hable`, `mobius`, `reinhard`), colour
  metadata preservation, 8/10-bit output control and colour/depth verification.
- **Real-world source handling**: odd dimensions are padded to even, rotation
  and VFR are reported, multi-video/no-audio/5.1 tracks are surfaced, audio
  downmix forces AAC when needed, and malformed/odd sources are explained.
- **`ffbatch analyze`**: deep media report with warnings and recommendations,
  human-readable or `--json`.
- **`ffbatch sheet`**: one contact-sheet image spanning the whole file by
  default, with explicit interval/grid/width controls, dry-run and JSON.
- Dashboard controls for encoder, bit depth, HDR mode, tonemap, audio channels
  and even-dimension padding; Doctor reports usable hardware families.
- New config fields and CLI flags for all of the above.

### Changed

- `ffmpeg.Build` now takes encoder capabilities and records the selected
  family/encoder in the result.
- Hardware is only auto-selected after a tiny null-encode probe; a listed but
  unusable encoder is not trusted.
- H.264 + HDR auto tonemaps; HEVC/AV1 + HDR auto preserves 10-bit.
- Remux/rename reject explicit video controls that stream copy cannot apply.
- Workflows and the dashboard preview share the same encoder capabilities.

### Fixed

- Odd dimensions no longer fail verification after padding.
- Tonemapped output is rejected if it still reports a PQ/HLG transfer.
- A failed hardware encode no longer fails the job when fallback is enabled.

## [0.6.0] - 2026-11-30

### Added

- **Durable studio state** (`internal/state`): versioned JSON for the queue,
  active item, work history, watch folders, processed-file ledger, batch run
  snapshots and workflow reports. State lives under the user config folder;
  `serve --state DIR` and `FFBATCH_STATE` override it. A newer schema refuses
  to load; corrupt state is quarantined.
- **Unified work queue** shared by batches and workflows, with pause, resume,
  promote, cancel, retry and automatic resume of queued work after a restart.
  The dashboard gets a Queue screen with active progress, next items and
  finished work.
- **Workflows and Tools in the dashboard**: run built-ins or user workflows,
  watch live steps and FFmpeg progress, cancel, download reports and keep
  history. A validated JSON editor creates and edits user workflows. Tools
  shows every companion as installed or missing, with version, path,
  capabilities, an official download link and an install command; a summary
  and a missing-only filter make the check quick.
- **Workflow events and progress** (`workflow.Event`, `OnEvent`, `OnProgress`)
  and report IDs.
- **Restored watched folders** and a processed-file ledger so `serve` keeps
  converting new files without re-converting completed ones.
- **Richer run evidence**: each job exposes the executed command (safe `.part`
  path), the display command, warnings, verification, hashes and archive path.
- **Atomic `fsutil.Replace`/`WriteFile`** with backup restore and crash
  recovery, adopted by output commits, configuration, workflows and state.
- Engine restore/done signals, missing-input isolation, trim-aware progress
  and rename destination re-hashing.
- CI now runs `go test -race ./...` and uploads coverage.

### Changed

- `serve` uses a studio coordinator instead of a bare manager; the CLI
  conversion commands are unchanged.
- Dashboard SSE sends a full snapshot on connect and uses write deadlines.
- The command preview is generated by the backend (`/api/preview`), removing
  the duplicated JavaScript argv builder.
- Installing FFmpeg after startup is detected without restarting the server.
- A valid `?token=` replaces a stale authentication cookie.

### Fixed

- Replacing an existing output no longer removes the destination before the
  final rename; a failed retry restores the old file.
- Rename mode re-hashes the destination instead of trusting the source hash.
- Trimmed jobs use the trimmed duration for progress and ETA.
- A missing input fails only its own job instead of aborting the batch.
- The cancel button label resets for a new run.
- AV1 has a quick-start chip and the trim help text matches output-side seeking.
- Missing tool dots use the styled failure state instead of an unstyled value.
- The workflow live-run status uses the same tone treatment as the queue, and
  the queue active card shows its percentage and current stage.

### Upgrade notes

- The queue and watch folders are now persistent under the user config folder.
  Use `--state` for a separate profile.
- A run active during shutdown is marked interrupted and is not resumed; its
  partial `.part` file is left for inspection and can be removed manually.
- Workflow runs store the validated document at enqueue time; later JSON edits
  do not alter queued work.

## [0.5.0] - 2026-11-26

### Added

- **Multi-step workflow engine** (`ffbatch workflow`) with typed steps: `probe`,
  `convert`, `quality`, `mux`, `package`, `audio`, `copy` and `delete`.
- **Built-in mashup workflows**: `ts-repair`, `av1-quality`, `mkv-preserve`,
  `hls-delivery`, `dash-delivery`, `audio-delivery` and `multi-delivery`.
- **Workflow document format** with schema validation, `{{input}}`/`{{base}}`/
  `{{work}}`/`{{steps.ID.output}}` templates, structured conditions
  (`equals`, `in`, `contains`, `exists`, `greaterThan`, `all`/`any`/`not`),
  per-step retries and `onError: continue`.
- **`ffbatch workflow list|show|init|run`**, `--json` reports, editable JSON
  recipes and a per-run work directory.
- Exported `engine.VerifyOutput` so workflow conversions use the same truncation,
  codec, resolution and audio-track checks as the batch engine.
- `docs/WORKFLOWS.md` with the schema, step reference, templates, conditions,
  safety rules and examples.

### Changed

- Workflow `convert`, `mux` and `audio` steps write temporary files and commit
  atomically, with the same overwrite and cross-volume copy protections as the
  batch engine.
- `multi-delivery` produces H.264 MP4, AV1 with a VMAF gate, and normalized FLAC
  from one input in one command.

## [0.4.0] - 2026-11-26

### Added

- **AV1 encoding** with SVT-AV1, libaom-av1 and rav1e through the normal verified
  pipeline. AV1 CRF uses the 0–63 scale, presets map to each encoder's speed
  scale, and the dashboard exposes an AV1 encoder selector.
- **`ffbatch quality`** compares a candidate encode with a reference using VMAF,
  SSIM or PSNR, supports `--min` quality gates and JSON output.
- **`ffbatch tools`** detects optional tools, versions, capabilities and install
  hints. Paths can be overridden with the new `tools` config map.
- **`ffbatch mux`** uses MKVToolNix to preserve MKV tracks, chapters, tags,
  attachments, languages and track names without re-encoding.
- **`ffbatch package`** creates HLS or DASH output using FFmpeg by default, with
  optional MP4Box and Bento4 backends and `--dry-run` command previews.
- **`ffbatch fetch`** downloads with yt-dlp, supports playlists, cookies,
  audio-only extraction, aria2c and a persistent download archive.
- **`ffbatch audio`** extracts one audio track to FLAC, Opus, MP3, M4A or WAV,
  with optional EBU R128 loudness normalization, output probing and atomic
  replacement.
- **`docs/TOOLCHAIN.md`** explains which ecosystem tools are integrated, which
  are detected companions, and why libav/GStreamer/MLT/PyAV/MoviePy/OpenCV and
  the JS wrappers stay outside the Go binary.

### Changed

- `/api/capabilities` now reports `videoCodecs` and `av1Encoders`.
- The dashboard exposes AV1 and its encoder selector; the CRF slider expands to
  63 for AV1.
- The encode recipe list includes "Re-encode to AV1".
- `ffbatch.example.json` and the README document `av1Encoder` and `tools`.

## [0.3.1] - 2026-11-25

### Fixed

- The release workflow now uses the supported `actions/attest` action for SBOM
  attestations instead of the deprecated `actions/attest-sbom` wrapper. Release
  assets and behavior are unchanged.

## [0.3.0] - 2026-11-25

### Added

- **Verified commits** (`verifyOutput`, on by default): before a temporary output
  is renamed into place, FFBatch probes it and checks video codec, resolution,
  duration and the expected audio-track count. A mismatch deletes the temporary
  file and fails the job, leaving the source untouched.
- **Chain-of-custody hashes** (`--hash-files`, `hashFiles`): streamed SHA-256 for
  every source and output, embedded in JSON and CSV reports. Hashing is forced
  whenever a source will be archived or deleted.
- **Safe source archiving** (`--archive DIR`, `archiveDir`): move verified
  originals into a mirror tree instead of deleting them. The source is re-checked
  for size/mtime changes first, archive/delete are mutually exclusive, and the
  watcher ignores the archive folder.
- **`ffbatch verify`**: re-check a JSON report manifest by existence, size,
  SHA-256 and source integrity, or probe arbitrary files with ffprobe. Exits 1 on
  any failure, so it can gate backups or publishing.
- **Disk-space preflight** before each job, using platform free-space probes on
  Windows and Unix.
- **Dashboard authentication**: `serve --token` / `FFBATCH_TOKEN` with a
  constant-time comparison, HttpOnly SameSite=Strict cookie after a `?token=`
  login, and `Authorization: Bearer` / `X-FFBatch-Token` for API clients.
- **Supply-chain hardening**: release archives now receive signed build
  provenance and SBOM attestations plus an SPDX SBOM asset; CI runs
  `govulncheck` and CodeQL.

### Changed

- The web dashboard exposes archive folder, output verification and SHA-256
  hashing controls. Job rows show `verified` and `source archived`.
- CLI summaries report the number of verified outputs.
- A non-loopback `serve --host` now requires a token unless `--insecure` is
  passed explicitly.
- `ffbatch.example.json`, README, API and architecture docs describe the trusted
  pipeline and authentication.

### Fixed

- Archive folders are excluded from Watch scans, preventing archived originals
  from being converted again.
- The duration check uses a bounded tolerance so short trimmed outputs cannot
  pass with a badly truncated result.

### Upgrade notes

- Output verification is enabled by default. If an existing workflow produces
  structurally different files on purpose (for example a deliberate resolution
  change), pass `--verify-output=false` or set `"verifyOutput": false`.
- A dashboard bound beyond loopback now refuses to start without `--token` or
  `FFBATCH_TOKEN` unless `--insecure` is supplied.

## [0.2.2] - 2026-11-21

### Fixed

- `go install` now uses the `cmd/ffbatch` entry point, so it installs a binary
  named `ffbatch` (not `ffmpeg-batch-convert`) and reports the release version.
  CI verifies the install and version.
- README install instructions point at `.../cmd/ffbatch@latest`; the development
  tree and architecture docs include the new entry point.

## [0.2.1] - 2026-11-21

### Fixed

- A finished run is now removed from the active slot before its final log
  entry and `run.finished` event. Previously a client that saw a terminal run
  could get a false `409` when immediately starting another batch or retrying.
- Added a regression test that asserts the manager reports no active run while
  emitting the "Run finished" log line.
- Removed stray UTF-8 BOMs from the Makefile, shell/PowerShell build scripts and
  embedded web assets; `scripts/build.sh` now has an executable bit and LF line
  endings.
- Improved dark/light contrast to pass WCAG AA checks, fixed navigation
  accessible names when badge counts are visible, and made the watched-folder
  list semantically valid. Axe is clean on the populated dashboard in both
  themes.

### Changed

- CI now runs an end-to-end FFmpeg smoke conversion on Ubuntu in addition to
  formatting, vet, unit/HTTP tests and builds on Windows and Ubuntu.
- The release workflow calls the CI workflow first, so a tagged release cannot
  be published unless the full matrix and FFmpeg smoke test pass.
- Singular/plural labels ("1 file", "1 worker") in the dashboard, watcher
  activity and CLI summaries.

## [0.2.0] - 2026-11-21

### Added

- **Watch folders** in the dashboard and `ffbatch watch` on the CLI. Files are
  converted after their size and modification time stop changing, with
  add/pause/remove controls, an activity feed and overlapping-folder
  protection. The dashboard watcher always uses the current Convert settings.
- **Retry failed** on the Runs screen and `POST /api/runs/{id}/retry`, which
  rebuilds a run from only the failed inputs and the original configuration.
- **Trim in/out** (`--trim-start` / `--trim-end` and Advanced settings), using
  output-side seeking so transport streams keep their video. MP4 stream copy
  adds `-copyinkf` to retain initial non-keyframes.
- **Audio track selection**: all tracks, first track, or every track matching a
  preferred language (`--audio-tracks preferred --audio-lang ara`), with a
  warning and first-track fallback when the language is absent.
- Dashboard watcher timing controls (`serve --watch-interval`, `--watch-settle`)
  and live config synchronisation so Watch sees unsaved Convert changes.
- Watch activity feed, nav badges, and a new Watch screenshot in the docs.
- `workflow_dispatch` CI, PR/issue templates, Dependabot for Actions, security
  policy and code of conduct.

### Fixed

- Trim on TS sources no longer loses the video stream; input-side seeking was
  replaced with output-side seeking plus the keyframe-aware copy flag.
- Watch launches one batch at a time instead of immediately hitting `ErrBusy`
  when several folders have ready files.
- Cancelled jobs no longer show a duplicated "cancelled" error line.

## [0.1.0] - 2026-11-21

### Added

- Single `ffbatch` binary with subcommands: `convert`, `remux`, `encode`,
  `rename`, `scan`, `probe`, `serve`, `doctor`, `config`, `version`.
- Embedded web dashboard with live Server-Sent Events, per-file progress,
  speed, ETA, filters, activity log, cancel and report downloads.
- Server-side folder picker, scan preview, per-file selection and recent
  folders.
- Conversion modes: lossless remux, x264/x265 encode, extension-only rename.
- Built-in recipes reproducing the legacy `.bat` workflows.
- Parallel workers, `skip`/`number`/`overwrite`/`fail` collision policies,
  dry runs, cancellation and graceful shutdown.
- Safe temporary-file commit, cross-volume rename fallback, optional source
  deletion after success.
- Stream-aware planning: real video stream selection, MP4 text subtitle
  conversion, bitmap subtitle warnings and AAC fallback for incompatible audio.
- JSON and CSV run reports, optional text logs, and an in-memory activity feed.
- Environment Doctor: FFmpeg/ffprobe checks, encoder detection, config
  validation and write-access checks.
- Layered JSON configuration, `ffbatch config` helpers and example config.
- CLI flags accepted before or after paths, JSON Lines event output and ANSI
  styling with Windows virtual-terminal support.
- Tests for config, FFmpeg argv, progress parsing, planning, file commits, the
  CLI argument rewriter and the HTTP API.
- GoReleaser configuration and GitHub Actions for CI and tagged releases.
- The original batch scripts preserved under `legacy/`.

### Changed

- Existing outputs are skipped by default instead of silently overwritten.
- Conversion happens through temporary files, never directly into the final
  path.
- Arabic and other Unicode filenames are handled end-to-end as UTF-8.

### Notes

- Requires FFmpeg and FFprobe on `PATH` (or explicit paths in `ffbatch.json`).
- The dashboard binds to `127.0.0.1` unless `--host` is changed.
