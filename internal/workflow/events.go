package workflow

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
)

// Event is one live workflow transition.
type Event struct {
	Kind     string    `json:"kind"`
	At       time.Time `json:"at"`
	StepID   string    `json:"stepId,omitempty"`
	StepType string    `json:"stepType,omitempty"`
	Status   string    `json:"status,omitempty"`
	Output   string    `json:"output,omitempty"`
	Path     string    `json:"path,omitempty"`
	Manifest string    `json:"manifest,omitempty"`
	Score    float64   `json:"score,omitempty"`
	Error    string    `json:"error,omitempty"`
	Message  string    `json:"message,omitempty"`
	Report   *Report   `json:"report,omitempty"`
}

func newReportID() string {
	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		return fmt.Sprintf("wf-%d", time.Now().UnixNano())
	}
	return "wf-" + time.Now().Format("20060102-150405") + "-" + hex.EncodeToString(suffix)
}

func emit(onEvent func(Event), event Event) {
	if onEvent == nil {
		return
	}
	if event.At.IsZero() {
		event.At = time.Now()
	}
	onEvent(event)
}

// runProgress adapts the workflow callback to one step.
func runProgress(stepID string, onProgress func(string, ffmpeg.Progress)) func(ffmpeg.Progress) {
	return func(progress ffmpeg.Progress) {
		if onProgress != nil {
			onProgress(stepID, progress)
		}
	}
}
