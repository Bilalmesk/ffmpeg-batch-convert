package ffmpeg

import (
	"strings"
	"testing"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

func TestTonemapAndPadFilter(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h264"
	cfg.HDRMode = "tonemap"
	cfg.ToneMap = "hable"
	src := &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{Width: 1919, Height: 1081, BitDepth: 10, ColorTransfer: "smpte2084", ColorPrimaries: "bt2020"}}
	build := Build(BuildRequest{Cfg: cfg, Input: "in.mkv", Output: "out.mp4", Info: src, Encoders: map[string]bool{"libx264": true}})
	joined := strings.Join(build.Args, " ")
	for _, want := range []string{"tonemap=tonemap=hable", "zscale=t=linear", "pad=ceil(iw/2)*2", "-pix_fmt yuv420p", "-color_trc bt709"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
}

func TestAnalysisFilterTonemapsHDR(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h264"
	cfg.HDRMode = "tonemap"
	src := &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{Width: 1920, Height: 1080, BitDepth: 10}}
	got := AnalysisFilter(cfg, src)
	if !strings.Contains(got, "tonemap=tonemap=hable") || !strings.Contains(got, "zscale=t=linear") {
		t.Fatalf("%q", got)
	}
}

func TestPreserveTenBit(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h265"
	cfg.HDRMode = "preserve"
	src := &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{Width: 1920, Height: 1080, BitDepth: 10, ColorTransfer: "smpte2084", ColorPrimaries: "bt2020", ColorSpace: "bt2020nc"}}
	build := Build(BuildRequest{Cfg: cfg, Input: "in.mkv", Output: "out.mp4", Info: src, Encoders: map[string]bool{"libx265": true}})
	joined := strings.Join(build.Args, " ")
	if !strings.Contains(joined, "-pix_fmt yuv420p10le") || !strings.Contains(joined, "-color_trc smpte2084") || strings.Contains(joined, "tonemap=") {
		t.Fatalf("preserve args: %s", joined)
	}
}

func TestDownmixForcesAAC(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.AudioChannels = "stereo"
	build := Build(BuildRequest{Cfg: cfg, Input: "in.mkv", Output: "out.mp4", Encoders: map[string]bool{"libx264": true}})
	joined := strings.Join(build.Args, " ")
	if !strings.Contains(joined, "-c:a aac") || !strings.Contains(joined, "-ac 2") {
		t.Fatalf("downmix args: %s", joined)
	}
}

func TestOddDimensionsWarningWhenPaddingDisabled(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.EvenDimensions = false
	src := &mediainfo.Info{Video: &mediainfo.Stream{Width: 1919, Height: 1081, Codec: "h264", BitDepth: 8}}
	build := Build(BuildRequest{Cfg: cfg, Input: "in.mkv", Output: "out.mp4", Info: src, Encoders: map[string]bool{"libx264": true}})
	if !strings.Contains(strings.Join(build.Warnings, " "), "evenDimensions disabled") {
		t.Fatalf("warnings: %v", build.Warnings)
	}
}

func TestQSVPixFmt(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h264"
	cfg.Encoder = "qsv"
	build := Build(BuildRequest{Cfg: cfg, Input: "in.mkv", Output: "out.mp4", Encoders: map[string]bool{"h264_qsv": true}})
	if !strings.Contains(strings.Join(build.Args, " "), "-pix_fmt nv12") {
		t.Fatalf("qsv args: %v", build.Args)
	}
}
