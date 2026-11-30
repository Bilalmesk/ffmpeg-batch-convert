# FFBatch v0.7.0 Hard Media Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make FFBatch competent with hardware encoders, HDR/10-bit, rotation/VFR/odd dimensions/multi-stream audio, and add `analyze` and `sheet` tools.

**Architecture:** Extend `mediainfo` into a real media fact model. Add a pure encoder matrix/selector and HDR policy in `internal/ffmpeg`, then thread capabilities through the engine, workflows and preview. Add `internal/analysis` and `internal/sheet` for the two new CLI tools. Dashboard gains encoder/HDR/bit-depth controls and Doctor hardware checks.

**Tech Stack:** Go 1.24+ standard library, FFmpeg/FFprobe, embedded HTML/CSS/ES2020. No new modules.

**Spec:** `docs/superpowers/specs/2026-11-30-hard-media-design.md`

## Global Constraints

- Go standard library only; no new module dependencies.
- One binary; embedded assets; no Node build step.
- Windows is first-class; Linux/macOS argv paths are unit-tested even without hardware.
- Never bypass temp output, verification, hashing or archive safety.
- Existing CLI commands and report fields stay backward compatible; new fields are additive.
- Nil encoder capabilities mean software only; no caller silently diverges.
- Version becomes `0.7.0`.
- This machine: Go 1.27.4 at `D:\Tools\go\bin`; FFmpeg has QSV h264/hevc and software x264/x265; no NVIDIA GPU.
- Every task ends with `gofmt`, `go vet`, the named tests, and a commit.

## Review Focus

1. **10-bit HDR + QSV** — auto must skip QSV and use software HEVC/AV1 for preserve, never silently tonemap (Tasks 3, 5, 6).
2. **Listed but failing hardware** — an encoder exposed by FFmpeg but unusable at runtime must fall back to software exactly once and warn (Tasks 6, 12).
3. **Contradictory settings** — `preserve + 8-bit` and remux video controls are rejected; `tonemap + 10-bit` is allowed; audio copy + downmix forces AAC (Tasks 1, 4, 6).
4. **Odd dimensions** — output is padded up, never cropped, and verification accepts the one-pixel growth (Tasks 4, 5).
5. **Contact sheet on a long file** — one image spans the whole file by default, explicit interval samples only a window, and short files do not fail (Task 9).

---

### Task 1: Config, flags and validation

**Files:**
- Modify: `internal/config/config.go`
- Modify: `internal/config/config_test.go`
- Modify: `internal/cli/convert.go`, `internal/cli/help.go`, `internal/cli/cli_test.go`

**Interfaces:**
- Adds fields:
```go
Encoder        string `json:"encoder"`
EncoderFallback bool  `json:"encoderFallback"`
BitDepth       string `json:"bitDepth"`
HDRMode        string `json:"hdrMode"`
ToneMap        string `json:"toneMap"`
AudioChannels  string `json:"audioChannels"`
EvenDimensions bool   `json:"evenDimensions"`
```
- Adds exported lists: `SupportedEncoders = []string{"auto","software","nvenc","qsv","amf","vaapi","videotoolbox"}`, `SupportedBitDepths = []string{"auto","8","10"}`, `SupportedHDRModes = []string{"auto","preserve","tonemap"}`, `SupportedToneMaps = []string{"hable","mobius","reinhard"}`, `SupportedAudioChannels = []string{"auto","stereo","mono"}`.
- Defaults: auto, true, auto, auto, hable, auto, true.
- Normalize lowercases/trims all new strings and fills defaults.
- Validate unknown values; in `ModeEncode`, reject `HDRMode=preserve && BitDepth=8`. In remux/rename, reject `Encoder` not `auto|software`, `BitDepth != auto`, `HDRMode != auto`, `AudioChannels != auto`.
- CLI flags: `--encoder`, `--encoder-fallback`, `--bit-depth`, `--hdr-mode`, `--tonemap`, `--audio-channels`, `--even-dimensions`; map them in `resolveConvertOptions`.

- [ ] **Step 1: Write failing tests**

```go
func TestHardMediaDefaultsAndValidation(t *testing.T) {
    cfg := Default()
    if cfg.Encoder != "auto" || !cfg.EncoderFallback || cfg.BitDepth != "auto" || cfg.HDRMode != "auto" || cfg.ToneMap != "hable" || cfg.AudioChannels != "auto" || !cfg.EvenDimensions { t.Fatalf("%+v", cfg) }
    bad := cfg; bad.Encoder = "magic"
    if err := bad.Validate(); err == nil { t.Fatal("encoder accepted") }
    bad = cfg; bad.Mode = ModeEncode; bad.HDRMode = "preserve"; bad.BitDepth = "8"
    if err := bad.Validate(); err == nil { t.Fatal("preserve+8 accepted") }
    bad = cfg; bad.Mode = ModeRemux; bad.HDRMode = "tonemap"
    if err := bad.Validate(); err == nil { t.Fatal("remux tonemap accepted") }
}
```

Add a CLI test that `convert --encoder qsv --bit-depth 10 --hdr-mode tonemap --audio-channels stereo` reaches the config.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/config ./internal/cli -run 'TestHardMedia|TestConvertHardMedia' -v`
Expected: FAIL, unknown fields/flags.

- [ ] **Step 3: Implement config, flags and help**

Add the fields, lists, defaults, normalization, validation and flag mappings. Add help lines and the remux warning text in `help.go`.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/config ./internal/cli`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/config internal/cli
git commit -m "feat: hard media config and CLI flags"
```

---

### Task 2: Extended probe and analysis recommendations

**Files:**
- Modify: `internal/mediainfo/probe.go`
- Create: `internal/mediainfo/probe_fixture_test.go`
- Create: `internal/analysis/analysis.go`, `internal/analysis/analysis_test.go`

**Interfaces:**
- Extend `mediainfo.Stream` with `Profile`, `Level`, `PixFmt`, `BitDepth`, `ColorTransfer`, `ColorPrimaries`, `ColorSpace`, `ColorRange`, `FieldOrder`, `Rotation`, `ChannelLayout`, `SampleRate`, `IsVFR`.
- Extend `Info` with `Chapters`, `Attachments`, `VideoStreams`, `AudioStreams`, `HDR bool`, `HDRFormat string`.
- `probeDoc` gains the matching ffprobe entries: `profile,level,pix_fmt,color_transfer,color_primaries,color_space,color_range,field_order,channels,channel_layout,sample_rate,avg_frame_rate,r_frame_rate,side_data_list:stream_tags=rotate,language,title:stream_disposition=attached_pic:format=...` and `-show_chapters`.
- Refactor parsing into `func parseProbeDoc(doc probeDoc, path string, requireVideo bool) (*Info, error)` so fixtures need no ffprobe.
- `analysis.Report{Info *mediainfo.Info; Warnings []string; Recommendations []string}` and `func Analyze(info *mediainfo.Info) Report`.
- Warnings cover HDR, 10-bit, rotation, VFR, odd dimensions, multiple video streams, no audio, 5.1/7.1, bitmap subtitles, attachments, interlaced.
- Recommendations: "use HEVC/AV1 10-bit", "tonemap to SDR", "use MKV for bitmap subtitles", "odd dimensions will be padded", "VFR timestamps preserved".

- [ ] **Step 1: Write failing fixture tests**

```go
func TestParseHDRAndRotation(t *testing.T) {
    doc := probeDoc{}
    doc.Streams = append(doc.Streams, probeStream{Index: 0, CodecType: "video", CodecName: "hevc", Width: 1919, Height: 1080, PixFmt: "yuv420p10le", ColorTransfer: "smpte2084", ColorPrimaries: "bt2020", ColorSpace: "bt2020nc", SideDataList: []json.RawMessage{json.RawMessage(`{"rotation":-90}`)}})
    info, err := parseProbeDoc(doc, "x.mkv", true)
    if err != nil { t.Fatal(err) }
    if !info.HDR || info.HDRFormat != "HDR10" || info.Video.BitDepth != 10 || info.Video.Rotation != -90 { t.Fatalf("%+v", info) }
}
```

Add `TestAnalyzeFlagsOddHDRVFR` asserting the expected warning strings.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/mediainfo ./internal/analysis -v`
Expected: FAIL, unknown fields/package.

- [ ] **Step 3: Implement probe parsing and analysis**

Use a `probeStream` struct for the JSON shape; derive bit depth from pix_fmt (`10`, `12`, `p010`, `p012`), HDR from transfer/primaries, VFR when avg/r differ by >0.1%, rotation from side data/tags, counts from the stream list and chapters. `Analyze` is pure and never errors.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/mediainfo ./internal/analysis`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/mediainfo internal/analysis
git commit -m "feat: deep media probe and analysis warnings"
```

---

### Task 3: Encoder matrix and selection

**Files:**
- Create: `internal/ffmpeg/encoder.go`, `internal/ffmpeg/encoder_test.go`
- Modify: `internal/ffmpeg/args.go`, `internal/ffmpeg/codecs.go`, `internal/ffmpeg/args_test.go`

**Interfaces:**
- `type EncoderFamily string` with constants `EncoderSoftware`, `EncoderNVENC`, `EncoderQSV`, `EncoderAMF`, `EncoderVAAPI`, `EncoderVideoToolbox`.
- `type EncoderChoice struct { Family EncoderFamily; Name string; BitDepth int; Reason string }`
- `func SelectEncoder(cfg config.Config, codec string, source *mediainfo.Info, encoders map[string]bool) EncoderChoice`
- `func ResolveBitDepth(cfg config.Config, source *mediainfo.Info, codec string) int` (8/10)
- `func encoderSupports10Bit(family EncoderFamily, codec string) bool`
- `BuildRequest.Encoders map[string]bool`; `BuildResult.EncoderFamily EncoderFamily`, `EncoderName string`.
- `videoEncodeArgs(cfg, source, encoders)` uses `SelectEncoder` and family-specific preset/quality args.

- [ ] **Step 1: Write failing table tests**

```go
func TestSelectPrefersSoftwareForHDR10Bit(t *testing.T) {
    cfg := config.Default(); cfg.Mode = config.ModeEncode; cfg.VideoCodec = "h265"; cfg.Encoder = "auto"
    source := &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{BitDepth: 10}}
    choice := SelectEncoder(cfg, "h265", source, map[string]bool{"hevc_qsv": true, "libx265": true})
    if choice.Family != EncoderSoftware || choice.Name != "libx265" { t.Fatalf("%+v", choice) }
}
func TestSelectUsesQSVFor8Bit(t *testing.T) {
    cfg := config.Default(); cfg.Mode = config.ModeEncode; cfg.VideoCodec = "h264"; cfg.Encoder = "auto"
    choice := SelectEncoder(cfg, "h264", nil, map[string]bool{"h264_qsv": true, "libx264": true})
    if choice.Family != EncoderQSV || choice.Name != "h264_qsv" { t.Fatalf("%+v", choice) }
}
```

Add tests for explicit software, explicit missing family → software, NVENC preset/quality, AMF quality, VAAPI CQP, VideoToolbox `-q:v`, and QSV `-global_quality`.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/ffmpeg -run TestSelect -v`
Expected: FAIL, undefined.

- [ ] **Step 3: Implement matrix and agents**

Use the family/codec table from the spec, auto order `nvenc → videotoolbox → qsv → amf → vaapi → software`, skip missing encoders and 8-bit-only families when `ResolveBitDepth == 10`. Quality/preset argv exactly as the spec. `Build` sets `EncoderFamily`/`EncoderName`; unknown capabilities mean software.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/ffmpeg -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/ffmpeg
git commit -m "feat: hardware encoder matrix and selection"
```

---

### Task 4: HDR filters, odd dimensions, audio channels

**Files:**
- Create: `internal/ffmpeg/filters.go`, `internal/ffmpeg/filters_test.go`
- Modify: `internal/ffmpeg/args.go`, `internal/ffmpeg/args_test.go`

**Interfaces:**
- `type VideoPolicy struct { BitDepth int; HDRMode string; PixelFormat string; ToneMap string; EvenDimensions bool }`
- `func ResolveVideoPolicy(cfg config.Config, source *mediainfo.Info) VideoPolicy`
- `func videoFilters(cfg config.Config, source *mediainfo.Info, policy VideoPolicy, family EncoderFamily) []string`
- `Build` appends `-vf` when filters exist, `-color_primaries/-color_trc/-colorspace/-color_range` from source (preserve) or bt709 (tonemap), and `-pix_fmt` from the encoder choice.
- `audioChannels` modifies audio args; `copy` + stereo/mono forces AAC and adds a warning.

- [ ] **Step 1: Write failing tests**

```go
func TestTonemapFilter(t *testing.T) {
    cfg := config.Default(); cfg.Mode = config.ModeEncode; cfg.VideoCodec = "h264"; cfg.HDRMode = "tonemap"; cfg.ToneMap = "hable"
    src := &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{Width: 1919, Height: 1081, BitDepth: 10, ColorTransfer: "smpte2084", ColorPrimaries: "bt2020"}}
    build := Build(BuildRequest{Cfg: cfg, Input: "in.mkv", Output: "out.mp4", Info: src, Encoders: map[string]bool{"libx264": true}})
    joined := strings.Join(build.Args, " ")
    for _, want := range []string{"tonemap=tonemap=hable", "zscale=t=linear", "pad=ceil(iw/2)*2", "-pix_fmt yuv420p", "-color_trc bt709"} {
        if !strings.Contains(joined, want) { t.Fatalf("missing %s in %s", want, joined) }
    }
}
func TestDownmixForcesAAC(t *testing.T) {
    cfg := config.Default(); cfg.Mode = config.ModeEncode; cfg.AudioChannels = "stereo"
    build := Build(BuildRequest{Cfg: cfg, Input: "in.mkv", Output: "out.mp4", Encoders: map[string]bool{"libx264": true}})
    if !strings.Contains(strings.Join(build.Args, " "), "-c:a aac") || !strings.Contains(strings.Join(build.Args, " "), "-ac 2") { t.Fatalf("%v", build.Args) }
}
```

Add preserve 10-bit color flags, SDR no-tonemap, even-dimension pad, and QSV nv12 tests.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/ffmpeg -run 'TestTonemap|TestDownmix' -v`
Expected: FAIL.

- [ ] **Step 3: Implement policy, filters and args**

Tonemap chain exactly as the spec; append `pad=ceil(iw/2)*2:ceil(ih/2)*2:(ow-iw)/2:(oh-ih)/2` when needed; preserve color metadata; force AAC on downmix with a warning; add VAAPI `format=nv12,hwupload` when applicable. Do not add filters for remux.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/ffmpeg`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/ffmpeg
git commit -m "feat: HDR tonemap, bit depth and odd-dimension handling"
```

---

### Task 5: Verification for colour, depth and even padding

**Files:**
- Modify: `internal/engine/verify.go`, `internal/engine/verify_test.go`

**Interfaces:**
- `validateOutput` accepts output dimensions equal to source or source rounded up to even when `cfg.EvenDimensions`.
- Encode-only checks: requested bit depth matches; tonemap output is bt709; preserve output keeps source transfer/primaries when known.
- Remux/rename keep the existing checks only.

- [ ] **Step 1: Write failing tests**

```go
func TestOddDimensionsPadAccepted(t *testing.T) {
    cfg := config.Default(); cfg.Mode = config.ModeEncode; cfg.EvenDimensions = true
    src := &mediainfo.Info{Video: &mediainfo.Stream{Width: 1919, Height: 1081, Codec: "h264", BitDepth: 8}}
    out := &mediainfo.Info{Video: &mediainfo.Stream{Width: 1920, Height: 1082, Codec: "h264", BitDepth: 8}}
    if err := validateOutput(cfg, src, out); err != nil { t.Fatal(err) }
}
func TestTonemapRequiresBT709(t *testing.T) {
    cfg := config.Default(); cfg.Mode = config.ModeEncode; cfg.HDRMode = "tonemap"
    src := &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{Width: 1920, Height: 1080, BitDepth: 10, ColorTransfer: "smpte2084", ColorPrimaries: "bt2020"}}
    out := &mediainfo.Info{Video: &mediainfo.Stream{Width: 1920, Height: 1080, BitDepth: 8, ColorTransfer: "smpte2084", ColorPrimaries: "bt2020"}}
    if err := validateOutput(cfg, src, out); err == nil { t.Fatal("PQ output accepted as tonemap") }
}
```

Add 10-bit preservation tests and remux ignoring the new checks.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/engine -run 'TestOddDimensions|TestTonemapRequires' -v`
Expected: FAIL.

- [ ] **Step 3: Implement checks**

Use `ffmpeg.ResolveVideoPolicy` (exported helper) or a local `expectedBitDepth` helper; avoid an import cycle (engine already imports ffmpeg). Fail only when metadata is known; add warnings otherwise.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/engine -run 'TestVerify|TestOdd|TestTonemap'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/engine
git commit -m "feat: verify HDR, bit depth and even-dimension output"
```

---

### Task 6: Engine capability cache and hardware fallback

**Files:**
- Modify: `internal/engine/manager.go`, `internal/engine/worker.go`
- Create: `internal/engine/fallback_test.go`
- Modify: `internal/engine/integration_test.go`

**Interfaces:**
- `Manager.encoderMap(ctx) map[string]bool` caches `tool.Encoders(ctx)`; nil on error.
- `runConvert` builds with `Encoders: m.encoderMap(ctx)`.
- `attemptConvert` runs FFmpeg and verification; on failure when `build.EncoderFamily != software && cfg.EncoderFallback`, removes temp, rebuilds with `cfgCopy.Encoder = "software"`, records `job.Warnings` ("hardware encoder X failed: ...; retrying with software"), and runs once more.
- If software also fails, the job fails with both errors.

- [ ] **Step 1: Write failing test**

```go
func TestHardwareFailureFallsBackToSoftware(t *testing.T) {
    dir := t.TempDir(); input := filepath.Join(dir, "a.mkv")
    // generate a 1s clip with ffmpeg; skip if absent
    cfg := config.Default(); cfg.Mode = config.ModeEncode; cfg.VideoCodec = "h264"; cfg.Encoder = "nvenc"; cfg.EncoderFallback = true; cfg.OutputDir = filepath.Join(dir, "out"); cfg.Workers = 1
    m := NewManager(toolWithFFmpeg(t))
    snapshot, _ := m.Start(context.Background(), cfg, []string{input})
    <-done; final := m.Snapshot(snapshot.ID)
    if final.Status != StatusDone { t.Fatalf("status %s error %s", final.Status, final.Error) }
    if !strings.Contains(strings.Join(final.Jobs[0].Warnings, " "), "retrying with software") { t.Fatalf("warnings %v", final.Jobs[0].Warnings) }
}
```

This test is meaningful on a machine where `h264_nvenc` is listed but unusable. If NVENC actually works, use `av1_nvenc` on the Intel machine or skip; document the chosen fake family.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/engine -run TestHardwareFailure -v`
Expected: FAIL, job failed.

- [ ] **Step 3: Implement cache and fallback**

Keep the original source hash and source info. Implement `attemptConvert(ctx, run, job, cfg, info, temp)` returning the final build and error; hardware failure or verification failure triggers one software attempt. Update `job.Command`/`ExecutedCommand`/warnings to the successful attempt.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/engine -v`
Expected: PASS (integration tests may skip).

- [ ] **Step 5: Commit**

```bash
git add internal/engine
git commit -m "feat: hardware encode with one software fallback"
```

---

### Task 7: Propagate capabilities to workflows, studio and preview

**Files:**
- Modify: `internal/workflow/engine.go`, `internal/workflow/steps.go`, `internal/workflow/integration_test.go`
- Modify: `internal/studio/workflow.go`
- Modify: `internal/web/preview.go`, `internal/web/server.go`
- Modify: `internal/cli/workflow.go`

**Interfaces:**
- `workflow.Options.Encoders map[string]bool`; `runConvert` passes it to `BuildRequest`.
- CLI workflow loads `tool.Encoders(ctx)` once and passes it.
- Studio `executeWorkflow` calls `s.opts.Tool.Encoders(ctx)` and passes the map; log a warning on failure and use nil.
- Web `Server` caches `encoders map[string]bool` at startup or lazily; `handlePreview` passes it.
- `GET /api/capabilities` adds `hardwareEncoders` (family map) derived from the cache.

- [ ] **Step 1: Write failing test**

```go
func TestWorkflowConvertUsesHardwareConfig(t *testing.T) {
    // a copy of the convert argv path with cfg.Encoder=qsv and a QSV-capable map
    build := ffmpeg.Build(ffmpeg.BuildRequest{Cfg: cfg, Input: "a.mkv", Output: "b.mp4", Encoders: map[string]bool{"h264_qsv": true}})
    if !strings.Contains(strings.Join(build.Args, " "), "h264_qsv") { t.Fatalf("%v", build.Args) }
}
```
Add a preview HTTP test asserting the JSON command contains the selected hardware encoder when capabilities are injected.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/workflow ./internal/web -run 'TestWorkflowConvert|TestPreview.*Hardware' -v`
Expected: FAIL.

- [ ] **Step 3: Thread the map**

Add the fields, load capabilities in CLI/studio/server, pass them to every BuildRequest. Nil remains software-only.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/workflow ./internal/web`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/workflow internal/studio internal/web internal/cli
git commit -m "feat: share encoder capabilities across workflows and preview"
```

---

### Task 8: `ffbatch analyze`

**Files:**
- Create: `internal/cli/analyze.go`
- Modify: `internal/cli/cli.go`, `internal/cli/help.go`, `internal/cli/cli_test.go`

**Interfaces:**
- `ffbatch analyze FILE... [--json]` probes each file and prints `analysis.Report`.
- Human output uses a tabwriter with container, duration, bitrate, video profile/codec/pix_fmt/depth/HDR/colour/rotation/field order, audio tracks, subtitles, chapters, attachments, warnings and recommendations.
- Exit 1 if any file cannot be probed; exit 0 with warnings otherwise.

- [ ] **Step 1: Write failing CLI test**

```go
func TestAnalyzeCommandJSON(t *testing.T) {
    // generate a tiny clip with ffmpeg; skip if absent
    code, out := runCLI(t, []string{"analyze", input, "--json"})
    if code != 0 { t.Fatalf("code %d: %s", code, out) }
    var report analysis.Report
    if err := json.Unmarshal([]byte(out), &report); err != nil { t.Fatal(err) }
    if report.Info.Video == nil { t.Fatal("no video") }
}
```

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/cli -run TestAnalyze -v`
Expected: FAIL, unknown command.

- [ ] **Step 3: Implement command and help**

Register `analyze` in `cli.go`; add usage and help text. Use `mediainfo.Probe` (or `ProbeAny`) with a 2-minute context per file.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/cli -run TestAnalyze -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/cli
git commit -m "feat: analyze media command"
```

---

### Task 9: `ffbatch sheet`

**Files:**
- Create: `internal/sheet/sheet.go`, `internal/sheet/sheet_test.go`
- Create: `internal/cli/sheet.go`
- Modify: `internal/cli/cli.go`, `internal/cli/help.go`, `internal/cli/cli_test.go`

**Interfaces:**
- `type Options struct { Input, Output string; Interval time.Duration; Columns, Rows, Width int; Force bool }`
- `type Plan struct { Args []string; Command string; Interval time.Duration }`
- `func BuildPlan(opts Options, durationMs int64) (Plan, error)`
- `func Run(ctx context.Context, tool ffmpeg.Tool, opts Options, durationMs int64) (string, error)` writes to a temp extension-preserving file and commits with `fsutil.Replace`.
- Default interval 0 means auto: `max(duration/(columns*rows), 1s)`. Always `-frames:v 1`.

- [ ] **Step 1: Write failing tests**

```go
func TestSheetAutoCoversWholeFile(t *testing.T) {
    plan, err := BuildPlan(Options{Input: "in.mp4", Output: "sheet.jpg", Columns: 4, Rows: 4, Width: 320}, 120000)
    if err != nil { t.Fatal(err) }
    if plan.Interval != 7500*time.Millisecond { t.Fatalf("interval %s", plan.Interval) }
    joined := strings.Join(plan.Args, " ")
    if !strings.Contains(joined, "tile=4x4") || !strings.Contains(joined, "-frames:v 1") { t.Fatalf("%v", plan.Args) }
}
```
Add an actual run test with a 2-second clip that checks the output is non-empty, and short-duration clamping.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/sheet -v`
Expected: FAIL.

- [ ] **Step 3: Implement package and CLI**

Build `-vf fps=1/<seconds>,scale=<width>:-2,tile=<cols>x<rows>`, `-frames:v 1`; use `-y` only when `Force`; print the command on `--dry-run`; JSON reports the interval and output.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/sheet ./internal/cli -run TestSheet`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/sheet internal/cli
git commit -m "feat: contact sheet command"
```

---

### Task 10: Doctor and capabilities

**Files:**
- Modify: `internal/doctor/doctor.go`, `internal/doctor/doctor_test.go`
- Modify: `internal/web/api.go` (`handleCapabilities`, `handleStatus`)

**Interfaces:**
- `doctor.Report.Hardware map[string]bool` keyed by family (`nvenc|qsv|amf|vaapi|videotoolbox`), derived from `tool.Encoders` and the static family map.
- Checks for each family: pass with encoder names when present, warn when absent. Required libx264/aac checks stay.
- `/api/capabilities` adds `hardwareEncoders` and `encoders` (raw map); `/api/status` includes `hardwareEncoders`.

- [ ] **Step 1: Write failing test**

```go
func TestDoctorHardwareFamilies(t *testing.T) {
    // use a fake Tool that returns a map? Refactor detectHardware(encoders map[string]bool) map[string]bool
    got := detectHardware(map[string]bool{"h264_qsv": true, "hevc_qsv": true, "libx264": true})
    if !got["qsv"] || got["nvenc"] { t.Fatalf("%v", got) }
}
```

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/doctor -run TestDoctorHardware -v`
Expected: FAIL.

- [ ] **Step 3: Implement detection and API fields**

Refactor a pure `detectHardware` helper; add checks and report fields. Add capability JSON.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/doctor ./internal/web`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/doctor internal/web
git commit -m "feat: hardware encoder diagnostics"
```

---

### Task 11: Dashboard controls

**Files:**
- Modify: `internal/web/assets/index.html`, `app.js`, `app.css`
- Modify: `internal/web/server_test.go`

**Interfaces:**
- Advanced/Mode adds `#encoder`, `#bitDepth`, `#hdrMode`, `#toneMap`, `#audioChannels`, `#evenDimensions`.
- BINDINGS includes them; defaults render.
- Encoder options: Auto, Software, NVENC, QSV, AMF, VAAPI, VideoToolbox. Bit depth: Auto, 8-bit, 10-bit. HDR: Auto, Preserve, Tonemap to SDR. Tonemap: Hable, Mobius, Reinhard. Audio: Auto, Stereo, Mono.
- Capability hint below the encoder select: "Detected: QSV, software" from `/api/capabilities`.
- Remux/rename disables the encode-only controls (or shows a short note); command preview uses the backend.

- [ ] **Step 1: Write failing static test**

```go
func TestDashboardHasHardMediaControls(t *testing.T) {
    // GET / contains ids encoder, bitDepth, hdrMode, toneMap, audioChannels, evenDimensions
}
```

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/web -run TestDashboardHasHardMediaControls -v`
Expected: FAIL.

- [ ] **Step 3: Add HTML, bindings, option lists and mode notes**

Add fields in the Advanced card near aspect; update `BINDINGS`, `writeConfigToForm`, `updateDerivedUI`, and `renderStatus`/capabilities. Keep `textContent` rules.

- [ ] **Step 4: Add CSS and accessibility**

Labels, selects, hint, disabled state; 40px controls; no overflow at 375px.

- [ ] **Step 5: Verify**

Run `go test ./internal/web`, build, serve, browser-check the selects, preview command, remux disabled state and 375px layout.

- [ ] **Step 6: Commit**

```bash
git add internal/web/assets internal/web/server_test.go
git commit -m "feat: encoder and HDR controls in the dashboard"
```

---

### Task 12: Documentation, version, end-to-end verification

**Files:**
- Modify: `README.md`, `docs/API.md`, `docs/ARCHITECTURE.md`, `docs/TOOLCHAIN.md`, `CHANGELOG.md`, `SECURITY.md`, `internal/version/version.go`
- Modify: `internal/engine/integration_test.go` if the fallback test belongs there
- Modify: `.github/workflows/ci.yml` only if new integration needs tooling

**Interfaces:**
- Version `0.7.0`.
- Docs cover analyze/sheet commands, encoder matrix, HDR policy, new flags/config, verification and limitations.
- README “What it handles” table gains HDR, hardware, analyze, sheet.
- CHANGELOG v0.7.0 Added/Changed/Fixed/Upgrade notes.

- [ ] **Step 1: Add end-to-end tests**

A real QSV test when `h264_qsv` works; a real NVENC fallback test when listed but unusable; an HDR-like 10-bit clip test that preserves depth with libx265; analyze and sheet tests. Skip hardware cases when absent.

- [ ] **Step 2: Update docs and version**

Write exact flags/fields, the fallback warning, the tonemap policy and the analyze/sheet examples.

- [ ] **Step 3: Run full verification**

```powershell
$env:PATH = "D:\Tools\go\bin;$env:PATH"
gofmt -l .
go vet ./...
go test ./...
go build -o dist/ffbatch.exe .
```

Expected: no unformatted files, no vet errors, all tests pass, build succeeds. `-race` runs on Linux CI.

- [ ] **Step 4: Manual acceptance**

- `ffbatch analyze` on a 10-bit HDR-like clip and a rotated/VFR clip.
- `ffbatch sheet` on a long clip with auto interval and on a 2-second clip.
- `ffbatch encode` with `--encoder qsv` (should succeed here), `--encoder nvenc --encoder-fallback` (should fall back on this machine), `--hdr-mode tonemap`, `--bit-depth 10`, `--audio-channels stereo`.
- Dashboard selects and preview; Doctor hardware checks.
- Confirm verification accepts even padding and rejects a wrong tonemap.

- [ ] **Step 5: Commit**

```bash
git add README.md docs CHANGELOG.md SECURITY.md internal/version/version.go internal
git commit -m "release: v0.7.0 hard media"
```
