package studio

import (
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
)

// Event is one live studio update. The UI can always recover the full state
// with Queue(), Runs() and WorkflowRuns() after a reconnect.
type Event struct {
	Type     string             `json:"type"`
	At       time.Time          `json:"at"`
	Run      *engine.RunSummary `json:"run,omitempty"`
	Job      *engine.Job        `json:"job,omitempty"`
	Work     *state.WorkItem    `json:"work,omitempty"`
	Workflow *state.WorkflowRun `json:"workflow,omitempty"`
	Queue    *QueueSnapshot     `json:"queue,omitempty"`
	Message  string             `json:"message,omitempty"`
	Level    string             `json:"level,omitempty"`
}

// Subscribe registers a listener. The returned channel is buffered and never
// closed by the studio; Unsubscribe is the only cleanup.
func (s *Studio) Subscribe() (uint64, <-chan Event) {
	ch := make(chan Event, 256)
	s.mu.Lock()
	id := s.nextSub
	s.nextSub++
	s.subs[id] = ch
	s.mu.Unlock()
	return id, ch
}

// Unsubscribe removes a listener.
func (s *Studio) Unsubscribe(id uint64) {
	s.mu.Lock()
	delete(s.subs, id)
	s.mu.Unlock()
}

func (s *Studio) emit(event Event) {
	if event.At.IsZero() {
		event.At = s.now()
	}
	s.mu.Lock()
	listeners := make([]chan Event, 0, len(s.subs))
	for _, ch := range s.subs {
		listeners = append(listeners, ch)
	}
	s.mu.Unlock()
	for _, ch := range listeners {
		select {
		case ch <- event:
		default:
			// A slow browser must never stall work.
		}
	}
}
