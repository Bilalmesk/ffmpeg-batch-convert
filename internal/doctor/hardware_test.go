package doctor

import "testing"

func TestDoctorHardwareFamilies(t *testing.T) {
	got := detectHardware(map[string]bool{
		"h264_qsv": true, "hevc_qsv": true, "libx264": true,
	})
	if !got["qsv"] || got["nvenc"] || got["amf"] {
		t.Fatalf("%v", got)
	}
}
