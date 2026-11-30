// Package analysis turns media facts into warnings and practical
// recommendations for a conversion.
package analysis

import (
	"fmt"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

// Report is the analyze result for one file.
type Report struct {
	Info            *mediainfo.Info `json:"info"`
	Warnings        []string        `json:"warnings,omitempty"`
	Recommendations []string        `json:"recommendations,omitempty"`
}

// Analyze is pure: it never probes or runs FFmpeg.
func Analyze(info *mediainfo.Info) Report {
	report := Report{Info: info}
	if info == nil {
		report.Warnings = append(report.Warnings, "no media information")
		return report
	}
	video := info.Video
	if video == nil {
		report.Warnings = append(report.Warnings, "No video stream.")
	} else {
		if info.HDR {
			format := info.HDRFormat
			if format == "" {
				format = "HDR"
			}
			report.Warnings = append(report.Warnings, fmt.Sprintf("%s source; preserve with HEVC/AV1 10-bit or tonemap to SDR.", format))
			report.Recommendations = append(report.Recommendations,
				"Use HEVC/AV1 with bit depth 10 to preserve HDR.",
				"Use hdrMode=tonemap for an SDR deliverable.")
		} else if video.BitDepth >= 10 {
			report.Warnings = append(report.Warnings, fmt.Sprintf("%d-bit source; the default auto policy preserves 10-bit for HEVC/AV1.", video.BitDepth))
		}
		if video.Rotation != 0 {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Rotation metadata is %d°; remux preserves it and encode autorotates.", video.Rotation))
		}
		if video.IsVFR {
			report.Warnings = append(report.Warnings, "Variable frame rate source; timestamps are preserved.")
			report.Recommendations = append(report.Recommendations, "Keep the VFR timestamps; do not force a constant frame rate.")
		}
		if video.Width > 0 && video.Height > 0 && (video.Width%2 != 0 || video.Height%2 != 0) {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Odd dimensions %dx%d; encode pads to the next even size.", video.Width, video.Height))
			report.Recommendations = append(report.Recommendations, "Keep evenDimensions enabled unless the target requires the exact odd size.")
		}
		if video.FieldOrder != "" && video.FieldOrder != "progressive" && video.FieldOrder != "unknown" {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Interlaced source (field order %s); FFBatch does not deinterlace automatically.", video.FieldOrder))
		}
	}
	if info.VideoStreams > 1 {
		report.Warnings = append(report.Warnings, fmt.Sprintf("%d video streams; only the first real video stream is converted.", info.VideoStreams))
	}
	if len(info.Audios) == 0 {
		report.Warnings = append(report.Warnings, "No audio stream.")
	}
	for _, audio := range info.Audios {
		if audio.Channels > 2 {
			report.Warnings = append(report.Warnings, fmt.Sprintf("Audio track %d has %d channels (%s); use audioChannels=stereo to downmix on encode.", audio.Index, audio.Channels, audio.ChannelLayout))
			break
		}
	}
	bitmap := len(info.BitmapSubtitles())
	if bitmap > 0 {
		report.Warnings = append(report.Warnings, fmt.Sprintf("%d bitmap subtitle track(s); MP4 cannot store them reliably, use MKV.", bitmap))
		report.Recommendations = append(report.Recommendations, "Choose MKV when bitmap subtitles must be kept.")
	}
	if info.Attachments > 0 {
		report.Warnings = append(report.Warnings, fmt.Sprintf("%d attachment(s); remux/MKV keeps them, encode drops them.", info.Attachments))
	}
	if info.Chapters > 0 {
		report.Recommendations = append(report.Recommendations, fmt.Sprintf("%d chapter(s) are preserved by remux and mapped by encode.", info.Chapters))
	}
	return report
}
