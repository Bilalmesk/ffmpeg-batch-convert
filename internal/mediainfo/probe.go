// Package mediainfo wraps ffprobe and exposes the handful of stream facts the
// conversion planner needs.
package mediainfo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// Stream is a normalised view of one ffprobe stream.
type Stream struct {
	Index          int     `json:"index"`
	Type           string  `json:"type"`
	Codec          string  `json:"codec"`
	Profile        string  `json:"profile,omitempty"`
	Level          int     `json:"level,omitempty"`
	Width          int     `json:"width,omitempty"`
	Height         int     `json:"height,omitempty"`
	FPS            float64 `json:"fps,omitempty"`
	IsVFR          bool    `json:"isVFR,omitempty"`
	PixFmt         string  `json:"pixFmt,omitempty"`
	BitDepth       int     `json:"bitDepth,omitempty"`
	ColorTransfer  string  `json:"colorTransfer,omitempty"`
	ColorPrimaries string  `json:"colorPrimaries,omitempty"`
	ColorSpace     string  `json:"colorSpace,omitempty"`
	ColorRange     string  `json:"colorRange,omitempty"`
	FieldOrder     string  `json:"fieldOrder,omitempty"`
	Rotation       int     `json:"rotation,omitempty"`
	Channels       int     `json:"channels,omitempty"`
	ChannelLayout  string  `json:"channelLayout,omitempty"`
	SampleRate     int     `json:"sampleRate,omitempty"`
	Language       string  `json:"language,omitempty"`
	Title          string  `json:"title,omitempty"`
	Bitrate        int64   `json:"bitrate,omitempty"`
	AttachedPic    bool    `json:"attachedPic,omitempty"`
}

// Info is the subset of ffprobe metadata used by the app.
type Info struct {
	Path         string   `json:"path"`
	Format       string   `json:"format"`
	DurationMs   int64    `json:"durationMs"`
	SizeBytes    int64    `json:"sizeBytes"`
	Bitrate      int64    `json:"bitrate"`
	Video        *Stream  `json:"video,omitempty"`
	Audios       []Stream `json:"audios,omitempty"`
	Subtitles    []Stream `json:"subtitles,omitempty"`
	Chapters     int      `json:"chapters,omitempty"`
	Attachments  int      `json:"attachments,omitempty"`
	VideoStreams int      `json:"videoStreams,omitempty"`
	AudioStreams int      `json:"audioStreams,omitempty"`
	HDR          bool     `json:"hdr,omitempty"`
	HDRFormat    string   `json:"hdrFormat,omitempty"`
}

type probeStream struct {
	Index          int               `json:"index"`
	CodecName      string            `json:"codec_name"`
	CodecType      string            `json:"codec_type"`
	Profile        string            `json:"profile"`
	Level          int               `json:"level"`
	Width          int               `json:"width"`
	Height         int               `json:"height"`
	PixFmt         string            `json:"pix_fmt"`
	AvgFrameRate   string            `json:"avg_frame_rate"`
	RFrameRate     string            `json:"r_frame_rate"`
	Channels       int               `json:"channels"`
	ChannelLayout  string            `json:"channel_layout"`
	SampleRate     string            `json:"sample_rate"`
	ColorTransfer  string            `json:"color_transfer"`
	ColorPrimaries string            `json:"color_primaries"`
	ColorSpace     string            `json:"color_space"`
	ColorRange     string            `json:"color_range"`
	FieldOrder     string            `json:"field_order"`
	BitRate        string            `json:"bit_rate"`
	Duration       string            `json:"duration"`
	Disposition    map[string]int    `json:"disposition"`
	Tags           map[string]string `json:"tags"`
	SideDataList   []json.RawMessage `json:"side_data_list"`
}

type probeDoc struct {
	Streams []probeStream `json:"streams"`
	Format  struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
		Size       string `json:"size"`
		BitRate    string `json:"bit_rate"`
	} `json:"format"`
	Chapters []json.RawMessage `json:"chapters"`
}

// Probe runs ffprobe and converts its JSON output into an Info value. It
// requires a video stream because the conversion planner is video-oriented.
func Probe(ctx context.Context, ffprobe, path string) (*Info, error) {
	return probe(ctx, ffprobe, path, true)
}

// ProbeAny is Probe without the video requirement, for audio-only outputs.
func ProbeAny(ctx context.Context, ffprobe, path string) (*Info, error) {
	return probe(ctx, ffprobe, path, false)
}

func probe(ctx context.Context, ffprobe, path string, requireVideo bool) (*Info, error) {
	args := []string{
		"-v", "error",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		"-show_chapters",
		"-show_entries", "stream=index,codec_name,codec_type,profile,level,width,height,pix_fmt,avg_frame_rate,r_frame_rate,channels,channel_layout,sample_rate,color_transfer,color_primaries,color_space,color_range,field_order,bit_rate,duration:stream_tags=language,title,rotate:stream_disposition=attached_pic:stream_side_data=rotation:format=format_name,duration,size,bit_rate",
		path,
	}
	cmd := exec.CommandContext(ctx, ffprobe, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("ffprobe: %s", firstLine(msg))
	}

	var doc probeDoc
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		return nil, fmt.Errorf("ffprobe returned invalid JSON: %w", err)
	}
	if len(doc.Streams) == 0 {
		return nil, errors.New("no audio or video streams found")
	}

	return parseProbeDoc(doc, path, requireVideo)
}

func parseProbeDoc(doc probeDoc, path string, requireVideo bool) (*Info, error) {
	if len(doc.Streams) == 0 {
		return nil, errors.New("no audio or video streams found")
	}
	info := &Info{
		Path:       path,
		Format:     doc.Format.FormatName,
		DurationMs: parseSecondsToMs(doc.Format.Duration),
		SizeBytes:  parseInt(doc.Format.Size),
		Bitrate:    parseInt(doc.Format.BitRate),
		Chapters:   len(doc.Chapters),
	}
	for _, raw := range doc.Streams {
		avg := parseFrameRate(raw.AvgFrameRate)
		real := parseFrameRate(raw.RFrameRate)
		stream := Stream{
			Index:          raw.Index,
			Type:           raw.CodecType,
			Codec:          raw.CodecName,
			Profile:        raw.Profile,
			Level:          raw.Level,
			Width:          raw.Width,
			Height:         raw.Height,
			FPS:            avg,
			PixFmt:         raw.PixFmt,
			BitDepth:       bitDepthFromPixFmt(raw.PixFmt),
			ColorTransfer:  raw.ColorTransfer,
			ColorPrimaries: raw.ColorPrimaries,
			ColorSpace:     raw.ColorSpace,
			ColorRange:     raw.ColorRange,
			FieldOrder:     raw.FieldOrder,
			Rotation:       probeRotation(raw),
			Channels:       raw.Channels,
			ChannelLayout:  raw.ChannelLayout,
			SampleRate:     int(parseInt(raw.SampleRate)),
			Language:       raw.Tags["language"],
			Title:          raw.Tags["title"],
			Bitrate:        parseInt(raw.BitRate),
			AttachedPic:    raw.Disposition["attached_pic"] == 1,
		}
		if stream.FPS == 0 {
			stream.FPS = real
		}
		if avg > 0 && real > 0 && absFloat(avg-real) > real*0.001 {
			stream.IsVFR = true
		}
		switch raw.CodecType {
		case "video":
			info.VideoStreams++
			if info.Video == nil || (info.Video.AttachedPic && !stream.AttachedPic) {
				copy := stream
				info.Video = &copy
			}
		case "audio":
			info.AudioStreams++
			info.Audios = append(info.Audios, stream)
		case "subtitle":
			info.Subtitles = append(info.Subtitles, stream)
		case "attachment":
			info.Attachments++
		}
		if info.DurationMs == 0 {
			info.DurationMs = parseSecondsToMs(raw.Duration)
		}
	}
	if info.Video != nil {
		info.HDRFormat = hdrFormat(info.Video)
		info.HDR = info.HDRFormat != ""
	}
	if requireVideo && info.Video == nil {
		return nil, errors.New("file has no video stream")
	}
	return info, nil
}

func bitDepthFromPixFmt(pixFmt string) int {
	pix := strings.ToLower(pixFmt)
	switch {
	case strings.Contains(pix, "12"):
		return 12
	case strings.Contains(pix, "10"), strings.Contains(pix, "p010"):
		return 10
	default:
		return 8
	}
}

func hdrFormat(stream *Stream) string {
	transfer := strings.ToLower(stream.ColorTransfer)
	primaries := strings.ToLower(stream.ColorPrimaries)
	switch transfer {
	case "smpte2084":
		return "HDR10"
	case "arib-std-b67":
		return "HLG"
	}
	if primaries == "bt2020" && transfer != "" && transfer != "bt709" && transfer != "iec61966-2-1" {
		return "HDR"
	}
	return ""
}

func probeRotation(stream probeStream) int {
	if raw := strings.TrimSpace(stream.Tags["rotate"]); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil {
			return value
		}
	}
	for _, data := range stream.SideDataList {
		var side struct {
			Rotation float64 `json:"rotation"`
		}
		if err := json.Unmarshal(data, &side); err == nil && side.Rotation != 0 {
			return int(side.Rotation)
		}
	}
	return 0
}

func absFloat(value float64) float64 {
	if value < 0 {
		return -value
	}
	return value
}

// IsTextSubtitle reports whether a subtitle codec can be stored as mov_text
// without rasterisation.
func IsTextSubtitle(codec string) bool {
	switch strings.ToLower(codec) {
	case "subrip", "srt", "ass", "ssa", "mov_text", "webvtt", "text", "utf8", "subviewer", "microdvd", "jacosub", "sami", "realtext", "stl", "vplayer":
		return true
	default:
		return false
	}
}

// TextSubtitles returns only the subtitles that can be converted to mov_text.
func (i *Info) TextSubtitles() []Stream {
	out := make([]Stream, 0, len(i.Subtitles))
	for _, s := range i.Subtitles {
		if IsTextSubtitle(s.Codec) {
			out = append(out, s)
		}
	}
	return out
}

// BitmapSubtitles returns subtitle streams that require a bitmap-capable
// container (MKV, MP4 with dvb/pgs support is unreliable).
func (i *Info) BitmapSubtitles() []Stream {
	out := make([]Stream, 0, len(i.Subtitles))
	for _, s := range i.Subtitles {
		if !IsTextSubtitle(s.Codec) {
			out = append(out, s)
		}
	}
	return out
}

func parseSecondsToMs(value string) int64 {
	seconds, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || seconds <= 0 {
		return 0
	}
	return int64(seconds*1000 + 0.5)
}

func parseInt(value string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func parseFrameRate(value string) float64 {
	value = strings.TrimSpace(value)
	if value == "" || value == "0/0" {
		return 0
	}
	if num, den, ok := strings.Cut(value, "/"); ok {
		n, err1 := strconv.ParseFloat(num, 64)
		d, err2 := strconv.ParseFloat(den, 64)
		if err1 == nil && err2 == nil && d != 0 {
			return n / d
		}
		return 0
	}
	f, _ := strconv.ParseFloat(value, 64)
	return f
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}
