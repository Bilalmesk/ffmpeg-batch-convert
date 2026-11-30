# FFBatch v0.8.0 Adaptive Tune Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add `ffbatch tune`, which samples a file, binary-searches CRF against VMAF/SSIM/PSNR, and runs the normal verified encode at the chosen CRF.

**Architecture:** `internal/tune` owns sample extraction, the search and a JSON report. It uses `ffmpeg.Build` for sample encodes and `quality.Measure` for scores. The CLI delegates the full encode to the existing engine through a small `runBatchWithResult` refactor. `quality.Request` gains a reference-side filter so tonemapped candidates are scored against a tonemapped reference.

**Tech Stack:** Go 1.24+ standard library, FFmpeg/FFprobe, existing engine/quality packages. No new modules.

**Spec:** `docs/superpowers/specs/2026-11-30-adaptive-tune-design.md`

## Global Constraints

- Go standard library only; no new module dependencies.
- One binary; no dashboard/workflow tune integration in v0.8.
- The full encode must use the normal verified engine.
- Sample files are temporary and removed unless `--keep-samples`.
- `quality.Measure` keeps its existing candidate path; reference-side filtering is additive.
- Version becomes `0.8.0`.
- Every task ends with `gofmt`, the named tests, and a commit.

## Review Focus

1. **HDR → SDR tune** — an SDR candidate must be scored against a tonemapped reference, never raw HDR (Tasks 1, 3, 5).
2. **Hardware sample fallback** — if hardware fails during sampling, the whole search and the full encode pin to software; CRF must not be measured on one encoder and applied to another (Tasks 3, 4, 5).
3. **Unknown duration** — `tune` fails clearly instead of sampling the whole file or reporting a bogus size (Task 2).
4. **Report truthfulness** — minimum score, mean sample bytes, estimated full size and sample paths mean exactly what the JSON says (Tasks 3, 4).
5. **Full encode path** — search-only, human, and JSON full-encode paths all return the right exit code and report (Task 4).

---

### Task 1: Reference-side quality filter and analysis helper

**Files:**
- Modify: `internal/quality/quality.go`, `internal/quality/quality_test.go`
- Modify: `internal/ffmpeg/filters.go`, `internal/ffmpeg/filters_test.go`

**Interfaces:**
- `quality.Request.ReferenceFilter string`; `buildFilter` writes `[1:v]setpts=PTS-STARTPTS,<filter>[ref]` when set.
- `ffmpeg.AnalysisFilter(cfg config.Config, source *mediainfo.Info) string` exports the non-hardware video filter chain (tonemap + pad) for reference comparisons.

- [ ] **Step 1: Write failing tests**

```go
func TestReferenceFilterIsApplied(t *testing.T) {
    filter, _, _ := buildFilter(Request{ReferenceFilter: "zscale=t=linear"})
    if !strings.Contains(filter, "[1:v]setpts=PTS-STARTPTS,zscale=t=linear[ref]") { t.Fatalf("%s", filter) }
}
func TestAnalysisFilterTonemapsHDR(t *testing.T) {
    cfg := config.Default(); cfg.Mode = config.ModeEncode; cfg.VideoCodec = "h264"; cfg.HDRMode = "tonemap"
    src := &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{Width: 1920, Height: 1080, BitDepth: 10}}
    if got := AnalysisFilter(cfg, src); !strings.Contains(got, "tonemap=tonemap=hable") { t.Fatalf("%q", got) }
}
```

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/quality ./internal/ffmpeg -run 'TestReferenceFilter|TestAnalysisFilter' -v`
Expected: FAIL.

- [ ] **Step 3: Implement**

Add the request field, append the filter in `buildFilter`, and export `AnalysisFilter` by joining `videoFilters` for the software family. No tonemap is applied for SDR sources.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/quality ./internal/ffmpeg`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/quality internal/ffmpeg
git commit -m "feat: reference-side analysis filters for tuning"
```

---

### Task 2: Tune sample positions and extraction

**Files:**
- Create: `internal/tune/tune.go`, `internal/tune/sample.go`, `internal/tune/sample_test.go`

**Interfaces:**
- Types: `Options`, `Sample{StartMs, DurationMs int64; Path string; Info *mediainfo.Info `json:"-"`}`, `SampleScore`, `Score`, `Report`, `Event`.
- `func samplePositions(durationMs int64, sampleSeconds float64, count int) []int64` (clamped starts; one sample when the file is short).
- `func extractSamples(ctx, opts Options, info *mediainfo.Info) ([]Sample, string, error)` writes copies named `sample-<n>.mkv` and returns the work directory.
- Unknown duration returns `"cannot tune a file with unknown duration"`.

- [ ] **Step 1: Write failing tests**

```go
func TestSamplePositionsShort(t *testing.T) {
    got := samplePositions(5000, 8, 3)
    if len(got) != 1 || got[0] != 0 { t.Fatalf("%v", got) }
}
func TestSamplePositionsLong(t *testing.T) {
    got := samplePositions(120000, 8, 3)
    if len(got) != 3 || got[0] < 0 || got[2] > 112000 { t.Fatalf("%v", got) }
}
```

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/tune -run TestSample -v`
Expected: FAIL, package missing.

- [ ] **Step 3: Implement**

Use `info.Video.Index` for `-map 0:<index>`, copy video only, `-ss` before `-i`, `-t` after, and `.mkv` samples. Probe each sample and store its Info. Remove the work dir unless `KeepSamples`.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/tune -run TestSample -v`
Expected: PASS (extraction test skips without FFmpeg).

- [ ] **Step 5: Commit**

```bash
git add internal/tune
git commit -m "feat: tune sample extraction and positions"
```

---

### Task 3: Binary CRF search

**Files:**
- Create: `internal/tune/search.go`, `internal/tune/search_test.go`
- Modify: `internal/tune/tune.go`

**Interfaces:**
- `func Search(ctx context.Context, opts Options) (*Report, error)`
- `func searchCRF(low, high int, evaluate func(int) (Score, error)) (int, []Score, error)` pure binary-search helper.
- `func DefaultTarget(metric quality.Metric) float64` (VMAF 93, SSIM 0.95, PSNR 40).
- `func DefaultCRFRange(codec string) (int, int)` (h264 16–36, h265 18–38, av1 20–50).

- [ ] **Step 1: Write failing tests**

```go
func TestSearchCRFChoosesHighestPassing(t *testing.T) {
    score := func(crf int) float64 { return 100 - float64(crf) } // target 90 -> crf 10
    best, scores, err := searchCRF(0, 51, func(crf int) (Score, error) {
        return Score{CRF: crf, Score: score(crf)}, nil
    })
    _ = scores
    if err != nil || best != 10 { t.Fatalf("best=%d err=%v", best, err) }
}
func TestSearchCRFImpossible(t *testing.T) {
    _, _, err := searchCRF(0, 51, func(crf int) (Score, error) { return Score{CRF: crf, Score: 50}, nil })
    if err == nil { t.Fatal("expected impossible target error") }
}
```

Add a fake-evaluator test for a hardware latch decision if the latch is factored into `searchCRF`.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/tune -run TestSearchCRF -v`
Expected: FAIL.

- [ ] **Step 3: Implement**

Binary search with the candidate score = minimum across samples. `Search` probes the input, validates duration, extracts samples, evaluates each CRF with `ffmpeg.Build` and `quality.Measure`, latches to software after a hardware sample failure, and builds the report. `estimatedBytes = sum(sampleBytes)/sum(sampleMs) * effectiveDurationMs`. Reference filter is `ffmpeg.AnalysisFilter(cfg, info)`.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/tune`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/tune
git commit -m "feat: adaptive CRF search"
```

---

### Task 4: CLI `tune` and full encode

**Files:**
- Create: `internal/cli/tune.go`
- Modify: `internal/cli/convert.go`, `internal/cli/cli.go`, `internal/cli/help.go`, `internal/cli/cli_test.go`

**Interfaces:**
- `runBatchWithResult(cfg, configPath, paths, opts, style) (int, *engine.RunSnapshot)`; `runBatch` delegates and returns the code.
- `ffbatch tune FILE` flags as the spec; `--search-only`, `--keep-samples`, `--metric`, `--min`, `--samples`, `--sample-seconds`, `--min-crf`, `--max-crf`, `--threads`.
- `--json` full encode: tune report plus `run` snapshot; search-only: tune report only.

- [ ] **Step 1: Write failing test**

A CLI test that runs `tune --search-only --json` on a generated 1-second clip with `--metric ssim --min 0.5 --samples 1 --sample-seconds 1`; assert JSON has `chosenCrf` and `scores`. Skip without FFmpeg.

- [ ] **Step 2: Run and confirm failure**

Run: `go test ./internal/cli -run TestTune -v`
Expected: FAIL, unknown command.

- [ ] **Step 3: Implement**

Parse common convert flags plus tune flags; force `cfg.Mode=Encode`; reject `--mode` not encode; ignore `--crf` with a note. Run `tune.Search`, print human candidates or JSON, then call `runBatchWithResult` with the chosen CRF (pin `cfg.Encoder=software` when the report says software). Register help and the main command.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/cli`
Expected: PASS.

- [ ] **Step 5: Manual acceptance**

Run on a generated clip:
`ffbatch tune clip.mkv --search-only --json`
`ffbatch tune clip.mkv --codec h265 --metric ssim --min 0.95 --samples 2 --sample-seconds 1 --output out`
Confirm the chosen CRF and a verified full output.

- [ ] **Step 6: Commit**

```bash
git add internal/cli
git commit -m "feat: tune command and full encode"
```

---

### Task 5: Documentation, version and final verification

**Files:**
- Modify: `README.md`, `docs/ARCHITECTURE.md`, `docs/TOOLCHAIN.md`, `CHANGELOG.md`, `SECURITY.md`, `internal/version/version.go`

**Interfaces:**
- Version `0.8.0`; README command/feature/table entries; CHANGELOG v0.8.0; architecture tune package and quality reference filter; toolchain roadmap marks tune done.

- [ ] **Step 1: Update docs and version**

Add `ffbatch tune` examples, metric defaults, hardware pinning, report semantics, and the `--search-only` path. Note no target-size/two-pass/dashboard tune.

- [ ] **Step 2: Run full verification**

```powershell
$env:PATH = "D:\Tools\go\bin;$env:PATH"
gofmt -l .
go vet ./...
go test ./...
go build -o dist/ffbatch.exe .
.\dist\ffbatch.exe tune --help
```

Expected: clean format/vet, all tests pass, build and help succeed.

- [ ] **Step 3: Manual acceptance**

Run a short HDR/10-bit clip with `--codec h264 --hdr-mode tonemap --metric ssim` and confirm the score is measured against a tonemapped reference (not raw HDR). Run `--search-only --json` and inspect chosen CRF, mean bytes and sample paths (absent without `--keep-samples`).

- [ ] **Step 4: Commit**

```bash
git add README.md docs CHANGELOG.md SECURITY.md internal/version/version.go
git commit -m "release: v0.8.0 adaptive tune"
```
