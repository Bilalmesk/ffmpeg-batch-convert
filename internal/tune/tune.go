// Package tune samples a media file, searches CRF against a quality target,
// and reports the best value for the normal verified encode.
package tune

import (
	"context"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/quality"
)

// Options configures one tune search.
type Options struct {
	Input         string
	Config        config.Config
	Metric        quality.Metric
	Target        float64
	Samples       int
	SampleSeconds float64
	MinCRF        int
	MaxCRF        int
	Threads       int
	WorkDir       string
	KeepSamples   bool
	Tool          ffmpeg.Tool
	Encoders      map[string]bool
	Usable        map[string]bool
	OnEvent       func(Event)
}

// Sample is one extracted reference clip.
type Sample struct {
	// StartMs is the source-relative keyframe where the clip actually starts.
	// Stream copy cannot begin mid-GOP, so this can be earlier than requested;
	// DurationMs is the probed length of the actual clip.
	StartMs    int64           `json:"startMs"`
	DurationMs int64           `json:"durationMs"`
	Path       string          `json:"path,omitempty"`
	Info       *mediainfo.Info `json:"-"`
}

// SampleScore is one candidate sample result.
type SampleScore struct {
	StartMs int64   `json:"startMs"`
	Score   float64 `json:"score"`
	Bytes   int64   `json:"bytes"`
	Encoder string  `json:"encoder,omitempty"`
}

// Score is one CRF evaluation.
type Score struct {
	CRF       int           `json:"crf"`
	Score     float64       `json:"score"`
	MeanBytes int64         `json:"meanBytes"`
	Encoder   string        `json:"encoder,omitempty"`
	PerSample []SampleScore `json:"perSample"`
}

// Report is the machine-readable tune result.
type Report struct {
	Input           string         `json:"input"`
	Metric          quality.Metric `json:"metric"`
	Target          float64        `json:"target"`
	ChosenCRF       int            `json:"chosenCrf"`
	MeasuredEncoder string         `json:"measuredEncoder"`
	EstimatedBytes  int64          `json:"estimatedBytes"`
	WorkDir         string         `json:"workDir,omitempty"`
	Latched         bool           `json:"latched,omitempty"`
	Warnings        []string       `json:"warnings,omitempty"`
	Samples         []Sample       `json:"samples"`
	Scores          []Score        `json:"scores"`
}

// Event is one search progress line.
type Event struct {
	Kind      string
	CRF       int
	Score     float64
	MeanBytes int64
	Message   string
	At        time.Time
}

func emit(opts Options, event Event) {
	if opts.OnEvent == nil {
		return
	}
	if event.At.IsZero() {
		event.At = time.Now()
	}
	opts.OnEvent(event)
}

// Search probes, samples, searches and returns a report. It never runs the
// full encode.
func Search(ctx context.Context, opts Options) (*Report, error) {
	return search(ctx, opts)
}
