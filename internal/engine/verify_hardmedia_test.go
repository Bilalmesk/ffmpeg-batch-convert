package engine

import (
	"testing"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

func TestOddDimensionsPadAccepted(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.EvenDimensions = true
	src := &mediainfo.Info{Video: &mediainfo.Stream{Width: 1919, Height: 1081, Codec: "h264", BitDepth: 8}}
	out := &mediainfo.Info{Video: &mediainfo.Stream{Width: 1920, Height: 1082, Codec: "h264", BitDepth: 8}}
	if err := validateOutput(cfg, src, out); err != nil {
		t.Fatal(err)
	}
}

func TestTonemapRequiresBT709(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.HDRMode = "tonemap"
	src := &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{Width: 1920, Height: 1080, BitDepth: 10, ColorTransfer: "smpte2084", ColorPrimaries: "bt2020"}}
	out := &mediainfo.Info{Video: &mediainfo.Stream{Width: 1920, Height: 1080, BitDepth: 8, ColorTransfer: "smpte2084", ColorPrimaries: "bt2020"}}
	if err := validateOutput(cfg, src, out); err == nil {
		t.Fatal("PQ output accepted as tonemap")
	}
}

func TestPreserveRequiresTenBit(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h265"
	cfg.HDRMode = "preserve"
	src := &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{Width: 1920, Height: 1080, BitDepth: 10, ColorTransfer: "smpte2084"}}
	out := &mediainfo.Info{Video: &mediainfo.Stream{Width: 1920, Height: 1080, BitDepth: 8, Codec: "hevc", ColorTransfer: "smpte2084"}}
	if err := validateOutput(cfg, src, out); err == nil {
		t.Fatal("8-bit preserve accepted")
	}
}
