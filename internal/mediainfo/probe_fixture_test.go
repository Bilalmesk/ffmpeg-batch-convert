package mediainfo

import (
	"encoding/json"
	"testing"
)

func TestParseHDRAndRotation(t *testing.T) {
	doc := probeDoc{}
	doc.Format.Duration = "60.0"
	doc.Streams = []probeStream{{
		Index: 0, CodecType: "video", CodecName: "hevc", Width: 1919, Height: 1080,
		PixFmt: "yuv420p10le", ColorTransfer: "smpte2084", ColorPrimaries: "bt2020",
		ColorSpace: "bt2020nc", AvgFrameRate: "24000/1001", RFrameRate: "24000/1001",
		SideDataList: []json.RawMessage{json.RawMessage(`{"rotation":-90}`)},
	}}
	info, err := parseProbeDoc(doc, "x.mkv", true)
	if err != nil {
		t.Fatal(err)
	}
	if !info.HDR || info.HDRFormat != "HDR10" {
		t.Fatalf("hdr: %+v", info)
	}
	if info.Video.BitDepth != 10 || info.Video.Rotation != -90 {
		t.Fatalf("video: %+v", info.Video)
	}
}

func TestParseVFRAndCounts(t *testing.T) {
	doc := probeDoc{Chapters: []json.RawMessage{json.RawMessage(`{}`)}}
	doc.Streams = []probeStream{
		{Index: 0, CodecType: "video", CodecName: "h264", Width: 1920, Height: 1080, AvgFrameRate: "30000/1001", RFrameRate: "60/1"},
		{Index: 1, CodecType: "audio", CodecName: "aac", Channels: 6, ChannelLayout: "5.1", SampleRate: "48000"},
		{Index: 2, CodecType: "subtitle", CodecName: "hdmv_pgs_subtitle"},
		{Index: 3, CodecType: "attachment", CodecName: "ttf"},
	}
	info, err := parseProbeDoc(doc, "x.mkv", true)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Video.IsVFR || info.VideoStreams != 1 || info.AudioStreams != 1 {
		t.Fatalf("counts: %+v", info)
	}
	if info.Chapters != 1 || info.Attachments != 1 || len(info.Subtitles) != 1 {
		t.Fatalf("metadata: %+v", info)
	}
	if info.Audios[0].ChannelLayout != "5.1" || info.Audios[0].SampleRate != 48000 {
		t.Fatalf("audio: %+v", info.Audios[0])
	}
}
