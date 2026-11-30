package ffmpeg

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

// EncoderFamily is a hardware or software encoding backend.
type EncoderFamily string

const vaapiDevice = "/dev/dri/renderD128"

const (
	EncoderSoftware     EncoderFamily = "software"
	EncoderNVENC        EncoderFamily = "nvenc"
	EncoderQSV          EncoderFamily = "qsv"
	EncoderAMF          EncoderFamily = "amf"
	EncoderVAAPI        EncoderFamily = "vaapi"
	EncoderVideoToolbox EncoderFamily = "videotoolbox"
)

// EncoderChoice is the selected backend for one encode.
type EncoderChoice struct {
	Family   EncoderFamily
	Name     string
	BitDepth int
	Reason   string
}

// ResolveBitDepth applies the auto/8/10 and HDR policy to the source.
func ResolveBitDepth(cfg config.Config, source *mediainfo.Info, codec string) int {
	switch cfg.BitDepth {
	case "8":
		return 8
	case "10":
		return 10
	}
	if cfg.HDRMode == "preserve" {
		return 10
	}
	if source == nil || source.Video == nil {
		return 8
	}
	if codec == "h264" {
		return 8
	}
	if source.HDR || source.Video.BitDepth >= 10 {
		return 10
	}
	return 8
}

// ProbeUsable runs a tiny null encode per exposed hardware family. A listed
// encoder is not proof that the driver and device exist.
func ProbeUsable(ctx context.Context, tool Tool, encoders map[string]bool) map[string]bool {
	usable := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for family := range HardwareFamilies(encoders) {
		encoder := map[string]string{
			"nvenc": "h264_nvenc", "qsv": "h264_qsv", "amf": "h264_amf",
			"vaapi": "h264_vaapi", "videotoolbox": "h264_videotoolbox",
		}[family]
		if !encoders[encoder] {
			continue
		}
		wg.Add(1)
		go func(family, encoder string) {
			defer wg.Done()
			probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			args := []string{"-hide_banner", "-loglevel", "error"}
			if family == "vaapi" {
				args = append(args, "-vaapi_device", vaapiDevice, "-f", "lavfi", "-i", "color=c=black:s=64x64:d=0.1", "-vf", "format=nv12,hwupload")
			} else {
				args = append(args, "-f", "lavfi", "-i", "color=c=black:s=64x64:d=0.1")
			}
			args = append(args, "-c:v", encoder, "-f", "null", "-")
			cmd := exec.CommandContext(probeCtx, tool.FFmpeg, args...)
			err := cmd.Run()
			cancel()
			if err == nil {
				mu.Lock()
				usable[family] = true
				mu.Unlock()
			}
		}(family, encoder)
	}
	wg.Wait()
	return usable
}

// SelectEncoder chooses a family from the requested policy and available
// FFmpeg encoders. Unknown capabilities mean software. A non-nil usable map
// restricts auto/explicit hardware to families that passed ProbeUsable.
func SelectEncoder(cfg config.Config, codec string, source *mediainfo.Info, encoders map[string]bool, usable map[string]bool) EncoderChoice {
	depth := ResolveBitDepth(cfg, source, codec)
	familyUsable := func(family EncoderFamily) bool {
		return usable == nil || usable[string(family)]
	}
	explicit := EncoderFamily(strings.ToLower(strings.TrimSpace(cfg.Encoder)))
	if explicit == "" || explicit == "auto" {
		for _, family := range []EncoderFamily{EncoderNVENC, EncoderVideoToolbox, EncoderQSV, EncoderAMF, EncoderVAAPI} {
			name := encoderName(cfg, family, codec)
			if name == "" || !encoders[name] || !familyUsable(family) {
				continue
			}
			if depth == 10 && !encoderSupports10Bit(family, codec) {
				continue
			}
			return EncoderChoice{Family: family, Name: name, BitDepth: depth}
		}
		return EncoderChoice{Family: EncoderSoftware, Name: encoderName(cfg, EncoderSoftware, codec), BitDepth: depth}
	}
	if explicit == EncoderSoftware {
		return EncoderChoice{Family: EncoderSoftware, Name: encoderName(cfg, EncoderSoftware, codec), BitDepth: depth}
	}
	name := encoderName(cfg, explicit, codec)
	if name == "" {
		return EncoderChoice{Family: EncoderSoftware, Name: encoderName(cfg, EncoderSoftware, codec), BitDepth: depth, Reason: fmt.Sprintf("encoder %s does not support %s", explicit, codec)}
	}
	if !encoders[name] {
		return EncoderChoice{Family: EncoderSoftware, Name: encoderName(cfg, EncoderSoftware, codec), BitDepth: depth, Reason: fmt.Sprintf("%s is not available in this FFmpeg build", name)}
	}
	if !familyUsable(explicit) {
		return EncoderChoice{Family: EncoderSoftware, Name: encoderName(cfg, EncoderSoftware, codec), BitDepth: depth, Reason: fmt.Sprintf("%s is listed but the hardware probe failed", explicit)}
	}
	if depth == 10 && !encoderSupports10Bit(explicit, codec) {
		return EncoderChoice{Family: EncoderSoftware, Name: encoderName(cfg, EncoderSoftware, codec), BitDepth: depth, Reason: fmt.Sprintf("%s is 8-bit only for %s", explicit, codec)}
	}
	return EncoderChoice{Family: explicit, Name: name, BitDepth: depth}
}

func encoderName(cfg config.Config, family EncoderFamily, codec string) string {
	if family == EncoderSoftware {
		switch codec {
		case "h265", "hevc":
			return "libx265"
		case "av1":
			switch cfg.AV1Encoder {
			case "aom":
				return "libaom-av1"
			case "rav1e":
				return "librav1e"
			default:
				return "libsvtav1"
			}
		default:
			return "libx264"
		}
	}
	switch codec {
	case "h265", "hevc":
		switch family {
		case EncoderNVENC:
			return "hevc_nvenc"
		case EncoderQSV:
			return "hevc_qsv"
		case EncoderAMF:
			return "hevc_amf"
		case EncoderVAAPI:
			return "hevc_vaapi"
		case EncoderVideoToolbox:
			return "hevc_videotoolbox"
		}
	case "av1":
		switch family {
		case EncoderNVENC:
			return "av1_nvenc"
		case EncoderQSV:
			return "av1_qsv"
		case EncoderAMF:
			return "av1_amf"
		case EncoderVAAPI:
			return "av1_vaapi"
		}
	default:
		switch family {
		case EncoderNVENC:
			return "h264_nvenc"
		case EncoderQSV:
			return "h264_qsv"
		case EncoderAMF:
			return "h264_amf"
		case EncoderVAAPI:
			return "h264_vaapi"
		case EncoderVideoToolbox:
			return "h264_videotoolbox"
		}
	}
	return ""
}

// HardwareFamilies reports which hardware families expose at least one
// encoder in this build.
func HardwareFamilies(encoders map[string]bool) map[string]bool {
	families := map[string]bool{}
	for name := range encoders {
		switch {
		case strings.HasSuffix(name, "_nvenc"):
			families["nvenc"] = true
		case strings.HasSuffix(name, "_qsv"):
			families["qsv"] = true
		case strings.HasSuffix(name, "_amf"):
			families["amf"] = true
		case strings.HasSuffix(name, "_vaapi"):
			families["vaapi"] = true
		case strings.HasSuffix(name, "_videotoolbox"):
			families["videotoolbox"] = true
		}
	}
	return families
}

func encoderSupports10Bit(family EncoderFamily, codec string) bool {
	switch family {
	case EncoderSoftware, EncoderNVENC:
		return true
	case EncoderQSV:
		return false
	case EncoderAMF, EncoderVAAPI, EncoderVideoToolbox:
		return codec != "h264"
	}
	return false
}

// encodeVideoArgs builds the family-specific video arguments and warnings.
func encodeVideoArgs(cfg config.Config, source *mediainfo.Info, encoders map[string]bool, usable map[string]bool) ([]string, []string, EncoderChoice) {
	choice := SelectEncoder(cfg, cfg.VideoCodec, source, encoders, usable)
	var args []string
	var warnings []string
	if choice.Reason != "" {
		warnings = append(warnings, "encoder fallback: "+choice.Reason)
	}
	args = append(args, "-c:v", choice.Name)

	switch choice.Family {
	case EncoderSoftware:
		switch cfg.VideoCodec {
		case "h265", "hevc":
			args = append(args, "-preset", cfg.Preset, "-crf", strconv.Itoa(cfg.CRF))
		case "av1":
			switch cfg.AV1Encoder {
			case "aom":
				args = append(args, "-crf", strconv.Itoa(cfg.CRF), "-cpu-used", strconv.Itoa(aomCPUUsed(cfg.Preset)), "-row-mt", "1")
			case "rav1e":
				args = append(args, "-qp", strconv.Itoa(cfg.CRF), "-speed", strconv.Itoa(rav1eSpeed(cfg.Preset)))
			default:
				args = append(args, "-preset", strconv.Itoa(svtPreset(cfg.Preset)), "-crf", strconv.Itoa(cfg.CRF))
			}
		default:
			args = append(args, "-preset", cfg.Preset, "-crf", strconv.Itoa(cfg.CRF))
		}
	case EncoderNVENC:
		args = append(args, "-preset", nvencPreset(cfg.Preset), "-rc", "vbr", "-cq", strconv.Itoa(cfg.CRF), "-b:v", "0")
	case EncoderQSV:
		args = append(args, "-preset", qsvPreset(cfg.Preset), "-global_quality", strconv.Itoa(cfg.CRF))
	case EncoderAMF:
		args = append(args, "-quality", amfQuality(cfg.Preset), "-rc", "cqp", "-qp_i", strconv.Itoa(cfg.CRF), "-qp_p", strconv.Itoa(cfg.CRF))
	case EncoderVAAPI:
		args = append(args, "-vaapi_device", vaapiDevice, "-rc_mode", "CQP", "-qp", strconv.Itoa(cfg.CRF))
	case EncoderVideoToolbox:
		quality := 100 - cfg.CRF
		if quality < 1 {
			quality = 1
		}
		if quality > 100 {
			quality = 100
		}
		args = append(args, "-q:v", strconv.Itoa(quality))
		warnings = append(warnings, "VideoToolbox quality is an approximate mapping from CRF")
	}
	args = append(args, "-pix_fmt", outputPixFmt(choice.Family, choice.BitDepth))

	if isMP4(cfg.Format) || strings.EqualFold(cfg.Format, "mov") {
		switch cfg.VideoCodec {
		case "h265":
			args = append(args, "-tag:v", "hvc1")
		case "av1":
			args = append(args, "-tag:v", "av01")
		}
	}
	if cfg.VideoCodec == "av1" && cfg.Format == "ts" {
		warnings = append(warnings, "AV1 in MPEG-TS has very limited player support; MP4 or MKV is recommended")
	}
	return args, warnings, choice
}

func outputPixFmt(family EncoderFamily, depth int) string {
	switch family {
	case EncoderQSV:
		return "nv12"
	case EncoderVAAPI, EncoderAMF, EncoderVideoToolbox, EncoderNVENC:
		if depth == 10 {
			return "p010le"
		}
		return "nv12"
	default:
		if depth == 10 {
			return "yuv420p10le"
		}
		return "yuv420p"
	}
}

func nvencPreset(name string) string {
	switch name {
	case "ultrafast":
		return "p1"
	case "superfast":
		return "p2"
	case "veryfast":
		return "p3"
	case "faster":
		return "p4"
	case "fast":
		return "p5"
	case "slow", "slower", "veryslow":
		return "p7"
	default:
		return "p6"
	}
}

func qsvPreset(name string) string {
	switch name {
	case "ultrafast", "superfast", "veryfast":
		return "veryfast"
	case "faster":
		return "faster"
	case "fast":
		return "fast"
	case "slow":
		return "slow"
	case "slower", "veryslow":
		return "veryslow"
	default:
		return "medium"
	}
}

func amfQuality(name string) string {
	switch name {
	case "ultrafast", "superfast", "veryfast":
		return "speed"
	case "slow", "slower", "veryslow":
		return "quality"
	default:
		return "balanced"
	}
}

func svtPreset(name string) int {
	switch name {
	case "ultrafast":
		return 13
	case "superfast":
		return 12
	case "veryfast":
		return 11
	case "faster":
		return 10
	case "fast":
		return 9
	case "slow":
		return 6
	case "slower":
		return 4
	case "veryslow":
		return 2
	default:
		return 8
	}
}

func aomCPUUsed(name string) int {
	switch name {
	case "ultrafast", "superfast":
		return 8
	case "veryfast":
		return 7
	case "faster":
		return 6
	case "fast":
		return 5
	case "slow":
		return 3
	case "slower":
		return 2
	case "veryslow":
		return 0
	default:
		return 4
	}
}

func rav1eSpeed(name string) int {
	switch name {
	case "ultrafast", "superfast":
		return 10
	case "veryfast":
		return 9
	case "faster":
		return 8
	case "fast":
		return 7
	case "slow":
		return 4
	case "slower":
		return 2
	case "veryslow":
		return 1
	default:
		return 6
	}
}
