package ffmpeg

import (
	"strings"
	"testing"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

func TestSelectPrefersSoftwareForHDR10Bit(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h265"
	cfg.Encoder = "auto"
	source := &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{BitDepth: 10}}
	choice := SelectEncoder(cfg, "h265", source, map[string]bool{"hevc_qsv": true, "libx265": true}, nil)
	if choice.Family != EncoderSoftware || choice.Name != "libx265" {
		t.Fatalf("%+v", choice)
	}
}

func TestSelectUsesQSVFor8Bit(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h264"
	cfg.Encoder = "auto"
	choice := SelectEncoder(cfg, "h264", nil, map[string]bool{"h264_qsv": true, "libx264": true}, nil)
	if choice.Family != EncoderQSV || choice.Name != "h264_qsv" {
		t.Fatalf("%+v", choice)
	}
}

func TestSelectExplicitMissingFallsBack(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h264"
	cfg.Encoder = "nvenc"
	choice := SelectEncoder(cfg, "h264", nil, map[string]bool{"libx264": true}, nil)
	if choice.Family != EncoderSoftware || choice.Reason == "" {
		t.Fatalf("%+v", choice)
	}
}

func TestResolveBitDepth(t *testing.T) {
	cfg := config.Default()
	cfg.Mode = config.ModeEncode
	cfg.VideoCodec = "h265"
	if got := ResolveBitDepth(cfg, &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{BitDepth: 10}}, "h265"); got != 10 {
		t.Fatalf("hdr depth %d", got)
	}
	cfg.VideoCodec = "h264"
	if got := ResolveBitDepth(cfg, &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{BitDepth: 10}}, "h264"); got != 8 {
		t.Fatalf("h264 auto depth %d", got)
	}
	cfg.HDRMode = "preserve"
	if got := ResolveBitDepth(cfg, &mediainfo.Info{HDR: true, Video: &mediainfo.Stream{BitDepth: 10}}, "h264"); got != 10 {
		t.Fatalf("preserve depth %d", got)
	}
}

func TestEncoderArgvFamilies(t *testing.T) {
	cases := []struct {
		family string
		enc    string
		want   []string
	}{
		{"qsv", "h264_qsv", []string{"-c:v h264_qsv", "-global_quality 22", "-pix_fmt nv12"}},
		{"nvenc", "h264_nvenc", []string{"-c:v h264_nvenc", "-preset p5", "-cq 22", "-pix_fmt nv12"}},
		{"amf", "h264_amf", []string{"-c:v h264_amf", "-rc cqp", "-qp_i 22"}},
		{"vaapi", "h264_vaapi", []string{"-vaapi_device /dev/dri/renderD128", "-c:v h264_vaapi", "-rc_mode CQP", "-qp 22"}},
		{"videotoolbox", "h264_videotoolbox", []string{"-c:v h264_videotoolbox", "-q:v 78"}},
	}
	for _, tc := range cases {
		cfg := config.Default()
		cfg.Mode = config.ModeEncode
		cfg.VideoCodec = "h264"
		cfg.Encoder = tc.family
		cfg.Preset = "fast"
		build := Build(BuildRequest{Cfg: cfg, Input: "in.mkv", Output: "out.mp4", Encoders: map[string]bool{tc.enc: true}})
		joined := strings.Join(build.Args, " ")
		for _, want := range tc.want {
			if !strings.Contains(joined, want) {
				t.Fatalf("%s missing %q in %s", tc.family, want, joined)
			}
		}
	}
}
