# FFBatch v0.8.0 — Adaptive Tune

**Status:** proposed · **Date:** 2026-11-30 · **Approach:** staged C, second release

## Intent

Choosing a CRF by hand is guesswork: too low wastes space, too high ruins the
archive. v0.8 adds `ffbatch tune`, which samples the actual file, searches CRF
against a quality target (VMAF by default), reports every measurement, then runs
the normal verified encode at the best CRF.

This is the second half of the staged plan; v0.7 made the media engine handle
hardware/HDR/edge cases. v0.8 makes the quality decision automatic.

## Goals

1. `ffbatch tune FILE` extracts a few representative samples, searches CRF, and
   encodes the full file at the chosen value through the normal engine
   (verification, atomic commit, reports, hardware fallback).
2. Support VMAF, SSIM and PSNR targets. VMAF is the default; a missing libvmaf
   produces a clear error with the SSIM/PSNR alternative.
3. Make the search inspectable: every candidate CRF, score, sample size and the
   chosen CRF in human output and `--json`.
4. Keep the search bounded and practical: default 3 samples × 8 seconds, a
   codec-specific CRF range, and a binary search.
5. Respect v0.7 settings: encoder, HDR/bit depth, preset, audio, trim, format,
   overwrite and output folder.
6. Search-only mode for planning without a full encode.

`tune` always forces encode mode. The convert `--mode` flag is not exposed by
the tune command; `--crf` is ignored because the search owns it. The default
targets are VMAF 93, SSIM 0.95 and PSNR 40; an explicit `--min` replaces the
default for the chosen metric.

## Non-goals

- Target file size or bitrate search; two-pass encoding.
- Multi-file tune jobs and folder recursion.
- A dashboard tune UI or a workflow `tune` step.
- Per-scene CRF allocation, ab-av1 clipboard integration, Av1an.
- ML quality models beyond FFmpeg's libvmaf.

## Constraints

- Go standard library only; reuse `quality.Measure`, `ffmpeg.Build` and the
  engine.
- The full encode must use the normal pipeline, never a separate encoder path.
- Samples are work files; remove them unless `--keep-samples`.
- One input file per invocation.
- Version becomes `0.8.0`.

## Approaches considered

| Decision | Alternatives | Choice |
| --- | --- | --- |
| Search engine | shell out to ab-av1; native binary search | **Native** binary search over `ffmpeg.Build` + `quality.Measure`. Keeps one binary and uses the same encoder/HDR policy. |
| Search shape | linear CRF sweep; binary search | **Binary search** because the score is monotonic enough, with a full result list. |
| Sampling | single short clip; evenly spaced samples | **Evenly spaced samples** with a short-file fallback. |
| Unit | CRF only; CRF + target size | **CRF only**. Target size needs two-pass and a different search surface. |
| Execution | search prints a number; search + encode | **Search + encode by default**, `--search-only` to stop. |

## Algorithm

1. Probe the input with `mediainfo.Probe`.
2. Compute sample positions:
   - default 3 samples, 8 seconds each;
   - if `duration <= sampleSeconds*2`, use one sample covering the file;
   - otherwise take samples at evenly spaced centres, clamped inside the file.
3. Extract each sample with stream copy (`-map 0:<video-index> -c:v copy -an`)
   into a temporary `.mkv`. Copying preserves bit depth, HDR metadata and
   rotation. The real video stream index comes from `info.Video.Index`, so an
   attached picture is never sampled.

**HDR reference:** a candidate that is tonemapped to SDR cannot be scored
against an HDR reference. `quality.Request` gains a `ReferenceFilter` chain and
applies the same tonemap/pad filters to the reference input. Sample extraction
therefore stays copy-only; the reference is filtered at measurement time.
Preserve scenarios use the HDR sample directly. This is the only quality-path
change.
4. Binary search the CRF in `[minCRF, maxCRF]`:
   - defaults: h264 `16–36`, h265 `18–38`, av1 `20–50`; explicit flags override;
   - for each candidate, encode every sample with `ffmpeg.Build` (same config,
     encoder/HDR policy, sample input) and measure the candidate against its
     sample;
   - the candidate score is the **minimum** sample score (conservative);
   - if score >= target, remember the CRF and move higher (smaller file);
     otherwise move lower;
   - stop when the range closes;
   - if even `minCRF` misses the target, fail with the best measured score.
5. Estimate full size from the mean sample bitrate and the source duration.
6. Unless `--search-only`, set `cfg.CRF` to the chosen value, `cfg.Mode` to
   encode, and run the normal batch engine for the full input. The engine
   handles verification, hardware fallback, archive/delete, reports and output
   naming. The CLI captures the final `RunSnapshot` through a
   `runBatchWithResult` helper so `--json` can include it under `run`.
7. Emit a tune report with every score and the final run reference. Search
   progress is suppressed under `--json`/`--quiet`; human mode prints each
   candidate and the final choice.

Sample encodes use the same hardware family as the full encode, with the same
one-shot software fallback, so the chosen CRF reflects the encoder that will
actually run. If a sample hardware attempt fails and the retry succeeds, the
search **latches to software for all remaining candidates**, and the full
encode is pinned to `encoder=software`; the report records
`measuredEncoder: "software"` and a warning. Without that pin, CRF/CQ/QP scales
would be applied to a different encoder than the one measured. A sample encode
failure that cannot be recovered aborts the tune with the sample command and
FFmpeg error.

If the probe reports no duration, `tune` fails early with "cannot tune a file
with unknown duration" rather than sampling or estimating a meaningless size.
Trimming uses the effective trimmed duration for positions and estimates.
Sample encodes use the sample's own probe, the real video index, and clear
audio/subtitle/trim settings so the candidate is video-only.

## CLI

```
ffbatch tune FILE [flags]

  --output DIR          Output folder (default: next to source)
  --format mp4|mkv|mov|ts
  --codec h264|h265|av1
  --preset NAME
  --encoder ...         v0.7 encoder selection
  --bit-depth ...       v0.7 policy
  --hdr-mode ...
  --tonemap ...
  --metric vmaf|ssim|psnr   (default vmaf)
  --min SCORE           Target score (default 93 VMAF, 0.95 SSIM, 40 PSNR)
  --samples N           Default 3, range 1–10
  --sample-seconds N    Default 8, range 1–60
  --min-crf N           Override the codec default
  --max-crf N           Override the codec default
  --threads N           VMAF threads
  --search-only         Do not encode the full file
  --keep-samples        Keep the sample work directory
  --json                Machine-readable result
  --report FILE         Normal engine report for the full encode
  --overwrite ...       Normal engine policy
```

`--json` in search-only mode emits the tune report. With a full encode it emits
the tune report and the run snapshot under `run`.

## Tune report

```json
{
  "input": "D:\\movie.mkv",
  "metric": "vmaf",
  "target": 93,
  "chosenCrf": 24,
  "measuredEncoder": "qsv",
  "estimatedBytes": 123456789,
  "workDir": null,
  "samples": [{"startMs": 60000, "durationMs": 8000}],
  "scores": [
    {"crf": 28, "score": 91.2, "meanBytes": 8000000,
     "perSample": [{"startMs": 60000, "score": 91.2, "bytes": 8000000}]},
    {"crf": 24, "score": 93.4, "meanBytes": 10000000,
     "perSample": [{"startMs": 60000, "score": 93.4, "bytes": 10000000}]}
  ],
  "run": null
}
```

`score` is the minimum across samples; `meanBytes` is the mean sample output
size; `estimatedBytes` is mean sample bytes divided by sample duration times the
effective source duration. `samples[].path` and `workDir` are included only
when `--keep-samples` is set, so the default report never points at deleted
files.

## Architecture

```
internal/tune        sample positions, extraction, CRF binary search, report
internal/cli/tune    flags, progress output, call the engine
internal/quality     measurement; add Request.ReferenceFilter
internal/ffmpeg      Build/encoder/HDR policy; export analysis filter helper
internal/engine      full verified encode
```

`tune.Options` carries the input, output folder, config, metric/target, sample
settings, CRF range, work dir, tool, encoder maps and an `OnEvent` callback.
`tune.Search` is pure orchestration over FFmpeg and `quality.Measure`; it does
not call the engine. `tune.Report` is JSON-ready.

## Testing

- Sample position table tests: short file, exact fit, long file, one sample.
- Search with a fake scorer/encoder: monotonic scores, chosen CRF, min-sample
  score, impossible target, range validation, hardware-latch to software.
- Sample extraction with a generated 2-second clip; verify the sample exists
  and is readable; unknown duration fails early.
- HDR sample scoring uses the reference filter; an SDR candidate is not scored
  against a raw HDR reference.
- Real VMAF search on a tiny clip when libvmaf is available; skip otherwise.
- SSIM fallback search because SSIM is always available.
- CLI search-only JSON and a full tune encode through the engine.
- Existing full suite and race on Linux CI.

## Acceptance criteria

- [ ] `ffbatch tune` chooses a CRF whose minimum sample score meets the target.
- [ ] The full encode uses the chosen CRF and the normal verified pipeline.
- [ ] `--search-only --json` reports every candidate without a full encode.
- [ ] Short files use one sample and do not fail.
- [ ] Missing libvmaf gives a clear error and SSIM/PSNR still work.
- [ ] Hardware/HDR settings from v0.7 are respected.
- [ ] Samples are removed by default; `--keep-samples` keeps them.

## Builder calls recorded

- Binary search, not a full linear sweep.
- The candidate score is the minimum across samples.
- Sample extraction is stream copy; no reference re-encode.
- The full encode is delegated to the existing engine.
- No dashboard/workflow integration in v0.8.
