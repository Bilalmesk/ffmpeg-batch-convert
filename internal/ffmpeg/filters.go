package ffmpeg

import (
	"fmt"
	"strings"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

// VideoPolicy is the resolved HDR/bit-depth/filter policy for one build.
type VideoPolicy struct {
	BitDepth       int
	HDRMode        string
	ToneMap        string
	EvenDimensions bool
}

// ResolveVideoPolicy applies auto rules to the source.
func ResolveVideoPolicy(cfg config.Config, source *mediainfo.Info) VideoPolicy {
	policy := VideoPolicy{
		BitDepth:       ResolveBitDepth(cfg, source, cfg.VideoCodec),
		HDRMode:        cfg.HDRMode,
		ToneMap:        cfg.ToneMap,
		EvenDimensions: cfg.EvenDimensions,
	}
	if policy.ToneMap == "" {
		policy.ToneMap = "hable"
	}
	if policy.HDRMode == "auto" {
		if source != nil && source.HDR {
			if cfg.VideoCodec == "h264" || policy.BitDepth < 10 {
				policy.HDRMode = "tonemap"
			} else {
				policy.HDRMode = "preserve"
			}
		} else {
			policy.HDRMode = "preserve"
		}
	}
	return policy
}

// AnalysisFilter is the software filter chain that normalises a reference for
// quality measurement (tonemap + even padding). It never uploads to a device.
func AnalysisFilter(cfg config.Config, source *mediainfo.Info) string {
	return strings.Join(videoFilters(cfg, source, ResolveVideoPolicy(cfg, source), EncoderSoftware), ",")
}

func videoFilters(cfg config.Config, source *mediainfo.Info, policy VideoPolicy, family EncoderFamily) []string {
	if source == nil || source.Video == nil {
		return nil
	}
	var filters []string
	if source.HDR && policy.HDRMode == "tonemap" {
		format := "yuv420p"
		if policy.BitDepth == 10 {
			format = "yuv420p10le"
		}
		filters = append(filters, fmt.Sprintf(
			"zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=tonemap=%s:desat=0,zscale=t=bt709:m=bt709:r=tv,format=%s",
			policy.ToneMap, format))
	}
	if policy.EvenDimensions && (source.Video.Width%2 != 0 || source.Video.Height%2 != 0) {
		filters = append(filters, "pad=ceil(iw/2)*2:ceil(ih/2)*2:(ow-iw)/2:(oh-ih)/2")
	}
	if family == EncoderVAAPI {
		format := "nv12"
		if policy.BitDepth == 10 {
			format = "p010le"
		}
		filters = append(filters, "format="+format+",hwupload")
	}
	return filters
}

func colorArgs(cfg config.Config, source *mediainfo.Info, policy VideoPolicy) []string {
	if cfg.Mode != config.ModeEncode {
		return nil
	}
	if source == nil || source.Video == nil {
		return nil
	}
	video := source.Video
	if source.HDR && policy.HDRMode == "tonemap" {
		return []string{"-color_primaries", "bt709", "-color_trc", "bt709", "-colorspace", "bt709"}
	}
	var args []string
	if video.ColorPrimaries != "" {
		args = append(args, "-color_primaries", video.ColorPrimaries)
	}
	if video.ColorTransfer != "" {
		args = append(args, "-color_trc", video.ColorTransfer)
	}
	if video.ColorSpace != "" {
		args = append(args, "-colorspace", video.ColorSpace)
	}
	if video.ColorRange != "" {
		args = append(args, "-color_range", video.ColorRange)
	}
	return args
}
