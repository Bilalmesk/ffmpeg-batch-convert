# FFBatch v0.7.0 — Hard Media

**Status:** proposed · **Date:** 2026-11-30 · **Approach:** C (staged), v0.7 of 2

## Intent

v0.6 made FFBatch durable. v0.7 makes the media engine competent with the
files people actually have: phone videos with rotation, variable frame rate,
odd dimensions, 10-bit and HDR, multiple streams, unusual audio layouts, and
hardware encoders that sometimes fail. It also adds two inspection tools that
make the engine's decisions visible: `ffbatch analyze` and `ffbatch sheet`.

The next release, v0.8, is the adaptive `ffbatch tune` (sample-based CRF/quality
search). This design deliberately keeps it out so the media pipeline gets the
care it needs.

## Goals

1. **Hardware encoding with safe fallback.** NVENC, QSV, AMF, VAAPI and
   VideoToolbox where the FFmpeg build and hardware expose them. Auto-select a
   supported family, map presets/quality, and retry in software when hardware
   fails or produces a verifiable bad output.
2. **10-bit and HDR handling.** Detect bit depth, transfer, primaries, range,
   rotation, field order, VFR, channel layout, chapters and attachments.
   Preserve 10-bit/HDR when possible; tonemap HDR to SDR on request or when the
   target codec cannot carry it safely.
3. **Real-world compatibility.** Odd dimensions, missing audio, multiple video
   streams, VFR, rotation, audio downmix, subtitle/bitmap warnings, chapters and
   attachments are handled or surfaced with clear warnings instead of producing
   a broken output.
4. **Inspection tools.** `ffbatch analyze` reports media facts and risks;
   `ffbatch sheet` creates a contact sheet. Both support `--json`.
5. **Visible controls.** Dashboard selects encoder, bit depth, HDR mode,
   tonemap and audio channels; Doctor reports hardware encoders.
6. **Evidence.** Every fallback, tonemap, downmix and odd-dimension adjustment
   is recorded in job warnings and reports; verification checks the requested
   bit depth and colour result.

## Non-goals

- `ffbatch tune`, target size/bitrate search, two-pass (v0.8).
- HDR10+ dynamic metadata, Dolby Vision conversion, HDR-to-HDR tone mapping.
- Subtitle burn-in and external subtitle import (later).
- Preserving attachments through encode; analyze warns, remux/MKV mux keeps.
- GPU decode and GPU filters.
- Distributed encoding, remote workers.
- AV1 hardware support on GPUs that expose the encoder but cannot actually run
  it; fallback covers this at runtime.

## Constraints

- Go standard library only; no new module dependencies.
- One binary; embedded dashboard; no Node build step.
- CLI behaviour and report schemas stay backward compatible; new fields are
  additive.
- Windows is the primary test target; Linux/macOS argv paths must be covered by
  unit tests even when hardware is unavailable.
- Never bypass the temporary-file, verification, hashing or archive pipeline.
- Hardware encoder names are selected from `ffmpeg -encoders`; actual runtime
  failure is expected and handled.

## Approaches considered

| Decision | Alternatives | Choice |
| --- | --- | --- |
| Scope | Hardware only; HDR only; everything | **Everything above**, because the difficult cases are intertwined: a 10-bit HDR source with a QSV-only GPU is exactly where an encoder fallback and bit-depth policy meet. |
| Encoder abstraction | Inline switches in `codecs.go`; a new encoder registry | **`internal/ffmpeg/encoder.go`** with a family/codec matrix, capability detection and pure argv builders. Keeps one source of truth and is unit-testable. |
| HDR policy | Always tonemap; always preserve; user choice | **`auto` with explicit override**: preserve for HEVC/AV1 10-bit, tonemap for H.264 or 8-bit-only outputs; user can force preserve or tonemap. |
| Hardware failure | Fail the job; silently fall back | **Warn + one software retry** controlled by `encoderFallback` (default on). A fallback is recorded in the job. |
| Media analysis | Only CLI `probe`; full `analyze` | **New `analyze`** because recommendations need the extended facts and warnings. |
| Contact sheet | Dashboard-only; CLI tool | **CLI `sheet`** first; a dashboard preview can come later. |

## Config additions

```go
type Config struct {
    // ...
    Encoder        string `json:"encoder"`        // auto|software|nvenc|qsv|amf|vaapi|videotoolbox
    EncoderFallback bool  `json:"encoderFallback"` // default true
    BitDepth       string `json:"bitDepth"`       // auto|8|10
    HDRMode        string `json:"hdrMode"`        // auto|preserve|tonemap
    ToneMap        string `json:"toneMap"`        // hable|mobius|reinhard
    AudioChannels  string `json:"audioChannels"`  // auto|stereo|mono
    EvenDimensions bool   `json:"evenDimensions"` // default true
}
```

Defaults: `encoder=auto`, `encoderFallback=true`, `bitDepth=auto`,
`hdrMode=auto`, `toneMap=hable`, `audioChannels=auto`, `evenDimensions=true`.
Validation rejects unknown values. The dashboard writes the same fields.

**Setting resolution** (encode mode only; remux/rename reject explicit non-default
video controls with a clear error rather than silently ignoring them):

- `hdrMode=preserve` + `bitDepth=8` is a validation error: preserving HDR
  requires 10-bit. `preserve` + `bitDepth=auto` resolves to 10-bit.
- `hdrMode=tonemap` + `bitDepth=10` is allowed (10-bit SDR output).
- `hdrMode=preserve` + H.264 + `bitDepth=auto` is allowed only through explicit
  preserve; auto alone tonemaps H.264 HDR. Preserve forces 10-bit and therefore
  skips 8-bit-only hardware.
- `bitDepth=auto`: 10-bit for a 10-bit/HDR source when codec is HEVC/AV1 and the
  selected family supports it; 8-bit otherwise.
- `audioChannels=stereo|mono` with `audioCodec=copy` forces an AAC re-encode at
  `audioBitrate` with a warning. It never applies to remux; remux rejects the
  setting.
- `evenDimensions=false` is allowed but warns that odd dimensions may fail with
  yuv420p. The default pads, never crops.

**All callers share capabilities.** `ffmpeg.BuildRequest` carries
`Encoders map[string]bool`; the engine caches the map on first use, the workflow
runner receives it through `workflow.Options.Encoders`, and the preview endpoint
caches it on the server. Nil capabilities mean software only; no caller silently
diverges from the batch engine.

## Encoder matrix

Families and their FFmpeg encoders:

| Family | H.264 | H.265 | AV1 | Notes |
| --- | --- | --- | --- | --- |
| software | libx264 | libx265 | libsvtav1 / libaom-av1 / librav1e | existing path |
| nvenc | h264_nvenc | hevc_nvenc | av1_nvenc | requires NVIDIA GPU/runtime |
| qsv | h264_qsv | hevc_qsv | av1_qsv | 8-bit `nv12` only in most builds |
| amf | h264_amf | hevc_amf | av1_amf | requires AMD runtime |
| vaapi | h264_vaapi | hevc_vaapi | av1_vaapi | Linux only; `-vaapi_device` |
| videotoolbox | h264_videotoolbox | hevc_videotoolbox | — | macOS only |

**Auto order:** `nvenc` → `videotoolbox` → `qsv` → `amf` → `vaapi` → `software`,
skipping families whose encoder for the chosen codec is absent from
`ffmpeg -encoders`. An explicit family that is absent for the codec produces a
warning and falls back to software (or to the next family when
`encoderFallback` is true).

**Selection is constraint-aware.** The desired output policy (bit depth and HDR
mode) is computed from the source and codec *before* choosing a family. When
10-bit is required, families that only expose 8-bit for that codec are skipped;
on this machine QSV therefore yields to libx265 for a 10-bit HDR HEVC
preserve request. The static capability matrix is:

| Family | H.264 10-bit | HEVC 10-bit | AV1 10-bit |
| --- | --- | --- | --- |
| software | yes | yes | yes |
| nvenc | yes (driver-dependent) | yes | yes |
| qsv | no | no | no |
| amf | no | yes | yes |
| vaapi | no | yes | yes |
| videotoolbox | no | yes | — |

The matrix is deliberately optimistic for NVENC/AMF/VAAPI/VideoToolbox; the
one-shot software fallback is the safety net when a driver cannot actually do
it. `ffmpeg.SelectedEncoder` never selects a family that lacks the codec in
`ffmpeg -encoders`, and reports the reason when it skips one.

**Presets:**

- Software: existing names.
- NVENC: `ultrafast→p1`, `superfast→p2`, `veryfast→p3`, `faster→p4`,
  `fast→p5`, `medium→p6`, `slow/slower/veryslow→p7`.
- QSV: `veryfast|faster|fast|medium|slow|slower|veryslow`; `ultrafast` and
  `superfast` map to `veryfast`.
- AMF: `ultrafast|superfast|veryfast → speed`, `faster|fast|medium → balanced`,
  `slow|slower|veryslow → quality`.
- VAAPI: no preset; use `-rc_mode CQP` and `-qp N`.
- VideoToolbox: map CRF to `-q:v` with `q = clamp(100 - crf, 1, 100)` and a
  warning that the scale is approximate.

**Quality flags:**

- Software: `-crf N` (AV1 encoder-specific flags unchanged).
- NVENC: `-rc vbr -cq N -b:v 0`.
- QSV: `-global_quality N`.
- AMF: `-rc cqp -qp_i N -qp_p N`.
- VAAPI: `-rc_mode CQP -qp N` plus `-vaapi_device` and `hwupload` filter.
- VideoToolbox: `-q:v N`.

**Fallback:** a hardware attempt that fails to start, exits non-zero, or fails
verification is retried once with `encoder=software`, the same source hash and
temp output. The job records a warning naming the failed family and the
software retry. If the retry also fails, the job fails with both errors.

## HDR and bit depth

Probe adds: `pix_fmt`, `bits_per_raw_sample`, `color_transfer`,
`color_primaries`, `color_space`, `color_range`, `field_order`, rotation from
side data/tags, `channels`, `channel_layout`, `sample_rate`, `avg_frame_rate`,
`r_frame_rate`, chapter count, attachment count, video-stream count and audio-
stream count. Derived:

- `BitDepth` (8/10/12) from pix_fmt.
- `HDR` when transfer is `smpte2084` or `arib-std-b67`, or primaries are
  `bt2020` with a non-SDR transfer.
- `VFR` when average and real frame rates differ by more than 0.1%.

**Bit depth policy:**

- `auto`: 10-bit when source is 10-bit or HDR and the codec is HEVC/AV1;
  8-bit for H.264 and for encoders that only accept 8-bit (`qsv` commonly).
- `8`: force 8-bit.
- `10`: request 10-bit; if the chosen hardware encoder cannot accept it, warn
  and either fall back to software (when fallback is on) or fail the job.

**HDR policy:**

- `auto`: preserve when HEVC/AV1 + 10-bit; tonemap HDR to SDR when H.264 or
  8-bit-only output.
- `preserve`: keep 10-bit and colour metadata; never tonemap.
- `tonemap`: apply the tonemap chain; output SDR bt709.
- SDR sources are never tonemapped.

**Tonemap chain** (software frames, valid with hardware encoders that accept
software input):

```
zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=<name>:desat=0,zscale=t=bt709:m=bt709:r=tv,format=<output-pix-fmt>
```

The filter is omitted for remux. `toneMap` is `hable` by default; `mobius` and
`reinhard` are available. When `EvenDimensions` is on, a final
`pad=ceil(iw/2)*2:ceil(ih/2)*2:(ow-iw)/2:(oh-ih)/2` is appended for odd source
dimensions: the output grows by one pixel rather than losing a row or column.
Verification accepts a width/height that is the source rounded up to even when
this filter is active.

**Colour metadata:** preserve mode writes the source `color_primaries`,
`color_trc`, `colorspace` and `color_range` when known. Tonemap mode writes
BT.709. Values are omitted when unknown so FFmpeg can infer.

**Verification:** in encode mode only, when output verification is on, the
output's bit depth must match the requested depth; tonemap outputs must report
`bt709`; preserve outputs must keep the source transfer/primaries when the probe
reports them. Failures delete the temp output as usual. Unknown/absent metadata
is a warning, not a failure. Remux/rename keep the existing codec, resolution,
duration and audio-count checks; the new colour/depth checks never run there.

## Difficult source cases

| Case | Behaviour |
| --- | --- |
| Rotation metadata | Analyze reports it. Remux preserves the matrix; encode lets FFmpeg autorotate by default and records a warning. |
| Variable frame rate | Analyze warns. No `-r` is added; timestamps are preserved. |
| Odd width/height | Encode pads up to the next even dimension; warning names the adjustment. Verification allows the one-pixel growth. |
| Multiple video streams | First real video is used; analyze warns about the others. |
| No audio | Job has no audio map; analyze warns. `audioChannels` is ignored. |
| 5.1/7.1 audio | `audioChannels=stereo` downmixes on encode; copy/remux warns that downmix needs encode. |
| Bitmap subtitles | Existing MP4 warning; MKV keeps them. Analyze marks them. |
| Chapters | Existing `-map_chapters 0`; analyze reports count. |
| Attachments | Remux/MKV mux keeps them; encode warns that attachments are dropped. |
| Interlaced | Analyze reports field order; no automatic deinterlace in v0.7 (explicit warning). |
| HDR + H.264 | Auto tonemaps; explicit preserve forces 10-bit (software fallback if needed). |
| Hardware absent/failing | Auto selects software; explicit hardware falls back once with a warning. |

## New tools

### `ffbatch analyze FILE...`

Human-readable table plus `--json`. Reuses `mediainfo` and an `analysis` package
that turns facts into warnings/recommendations. Fields include container,
duration, size, bitrate, video codec/profile/level, resolution, pix_fmt, bit
depth, HDR format, colour metadata, rotation, field order, VFR, audio tracks
(codec/language/channels/layout/sample rate), subtitles (codec/language/bitmap),
chapters and attachments. Recommendations include "use HEVC/AV1 10-bit",
"tonemap to SDR", "use MKV for bitmap subtitles", "odd dimensions will be
padded", "VFR timestamps preserved".

### `ffbatch sheet FILE --out FILE`

Contact sheet via FFmpeg:

```
-vf "fps=1/<interval>,scale=<width>:-2,tile=<columns>x<rows>" -frames:v 1
```

One image spans the whole file by default: `--interval 0` (the default) probes
the duration and uses `max(duration / (columns*rows), 1s)`. An explicit
`--interval N` samples every N seconds and deliberately covers only the first
`columns*rows` samples. `--columns` (4), `--rows` (4), `--width` (320),
`--format` inferred from the output extension. `-frames:v 1` guarantees one
image even when the tile filter is still filling. `--dry-run` prints the argv;
`--json` reports the command, interval and output path. Validates the input and
refuses to overwrite without `--force`.

## CLI and UI surface

- New flags for convert/encode/remux: `--encoder`, `--encoder-fallback`,
  `--bit-depth`, `--hdr-mode`, `--tonemap`, `--audio-channels`,
  `--even-dimensions`. Remux and rename reject explicit non-default video
  controls (`encoder` other than auto/software, bit depth other than auto, HDR
  mode other than auto, audio channels other than auto) instead of pretending
  stream copy can apply them.
- `ffbatch analyze` and `ffbatch sheet` command help.
- Dashboard Mode/Advanced:
  - Encoder select: Auto, Software, NVENC, QSV, AMF, VAAPI, VideoToolbox.
  - Bit depth: Auto, 8-bit, 10-bit.
  - HDR: Auto, Preserve, Tonemap to SDR.
  - Tonemap: Hable, Mobius, Reinhard.
  - Audio channels: Auto, Stereo, Mono.
  - Keep even dimensions checkbox.
- Doctor shows detected hardware encoder families and whether each codec is
  exposed; "listed but unusable" is caught by the first real encode and the
  fallback.
- Job warnings expose the fallback, tonemap, downmix and padding decisions.

## Architecture

```
internal/mediainfo     extended probe fields + derived facts
internal/ffmpeg        encoder matrix, selection, argv, HDR filters
internal/analysis      analyze report + recommendations
internal/sheet         contact-sheet argv/run
internal/engine        caches encoder capabilities, runs hardware → software fallback
internal/doctor        hardware encoder checks
internal/cli           analyze, sheet, new flags
internal/web           config bindings, capabilities, doctor
```

`ffmpeg.BuildRequest` gains `Encoders map[string]bool`. `BuildResult` gains
`EncoderFamily` and `EncoderName` so the engine can record the decision.
`ffmpeg.SelectedEncoder` is pure and table-tested.

## Testing

- Probe parser fixtures for HDR10, HLG, 10-bit, rotation side data, VFR,
  odd dimensions, multiple video streams, chapters and attachments.
- Encoder matrix table tests: every family/codec/preset/quality mapping,
  auto order, unavailable family fallback, 8-bit-only QSV.
- HDR filter/argv tests: preserve, tonemap, SDR, 8-bit, 10-bit, odd dimensions,
  audio downmix.
- Engine fallback test with a deliberately unavailable hardware family
  (`nvenc` on a machine without NVIDIA) and a real software retry; integration
  tests skip when FFmpeg is absent. A real QSV H.264/HEVC encode runs when QSV
  works.
- Analyze report tests with a generated HDR-like clip and a plain clip.
- Contact-sheet test with a generated clip; verify the output image exists and
  is non-empty.
- HTTP/config tests for the new fields and capabilities.
- Full suite and `-race` on Linux CI; local Windows race gap remains documented.

## Migration

All new config fields have defaults, so v0.6 config files load unchanged.
Reports add fields and warnings; existing fields keep their meaning. Hardware
is opt-in through `auto`; software remains the guaranteed fallback. Existing
CLI commands keep working.

## Acceptance criteria

- [ ] Auto encoder picks QSV/NVENC/AMF when exposed, otherwise software.
- [ ] A forced hardware failure falls back to software once and succeeds with a
      job warning naming the failure.
- [ ] 10-bit HDR source with HEVC/AV1 auto preserves 10-bit and colour metadata;
      H.264 auto tonemaps to bt709.
- [ ] Explicit 8-bit/10-bit, preserve/tonemap and audio-channel choices are
      reflected in argv, verification and reports.
- [ ] Odd dimensions are padded; rotation/VFR/multiple-video/missing-audio are
      surfaced by analyze.
- [ ] `ffbatch analyze` and `ffbatch sheet` work with `--json`, and sheet output
      is a valid image.
- [ ] Doctor and dashboard expose hardware encoder families; config fields
      round-trip.
- [ ] Existing v0.6 tests and CLI behaviour still pass.

## Builder calls recorded

- Hardware fallback is one software retry, not an infinite chain.
- `auto` prefers NVENC over QSV over AMF over VAAPI; VideoToolbox is preferred
  on macOS.
- H.264 + HDR auto tonemaps; HEVC/AV1 + HDR auto preserves.
- QSV is treated as 8-bit-only for bit-depth selection.
- VAAPI and VideoToolbox argv are unit-tested but cannot be hardware-verified
  on this machine.
- Attachments are preserved by remux/MKV mux but not by encode; analyze warns.
- Adaptive tune is explicitly v0.8.
