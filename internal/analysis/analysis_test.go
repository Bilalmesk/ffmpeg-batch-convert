package analysis

import (
	"strings"
	"testing"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

func TestAnalyzeFlagsOddHDRVFR(t *testing.T) {
	info := &mediainfo.Info{
		HDR: true, HDRFormat: "HDR10", VideoStreams: 2, AudioStreams: 1,
		Video: &mediainfo.Stream{
			Width: 1919, Height: 1081, BitDepth: 10, Rotation: 90, IsVFR: true,
			ColorTransfer: "smpte2084", ColorPrimaries: "bt2020",
		},
		Audios:      []mediainfo.Stream{{Index: 1, Channels: 6, ChannelLayout: "5.1"}},
		Subtitles:   []mediainfo.Stream{{Index: 2, Codec: "hdmv_pgs_subtitle"}},
		Attachments: 1,
	}
	report := Analyze(info)
	joined := strings.Join(report.Warnings, " ")
	for _, want := range []string{"HDR10", "Rotation", "Variable frame rate", "Odd dimensions", "video streams", "bitmap subtitle", "attachment"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %q", want, joined)
		}
	}
	if len(report.Recommendations) == 0 {
		t.Fatal("no recommendations")
	}
}
