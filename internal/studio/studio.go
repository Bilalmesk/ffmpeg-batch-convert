package studio

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"sync"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/watch"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/workflow"
)

// Options configures the studio.
type Options struct {
	Store         *state.Store
	Batches       BatchRunner
	Workflows     WorkflowRunner
	Tool          ffmpeg.Tool
	Config        func() config.Config
	Health        func() error
	WatchInterval time.Duration
	WatchSettle   time.Duration
	Logf          func(level, message string)
	Now           func() time.Time
}

// Studio owns the durable queue, the single execution slot and restored state.
type Studio struct {
	opts    Options
	store   *state.Store
	batches BatchRunner
	flows   WorkflowRunner

	mu                 sync.Mutex
	pumpMu             sync.Mutex
	saveMu             sync.Mutex
	seq                uint64
	queue              []state.WorkItem
	active             *state.WorkItem
	history            []state.WorkItem
	paused             bool
	pausedByErr        bool
	warning            string
	stateWarning       string
	snapshotWarning    string
	warnings           []string
	ledger             []state.LedgerEntry
	watchTargets       []state.WatchTarget
	workflowRuns       map[string]*state.WorkflowRun
	workflowProgressAt map[string]time.Time
	watcher            *watch.Watcher
	ctx                context.Context
	cancel             context.CancelFunc
	activeCancel       context.CancelFunc
	closed             bool
	started            bool
	healthTimer        *time.Timer
	activeWG           sync.WaitGroup

	subs    map[uint64]chan Event
	nextSub uint64

	managerSub    int
	managerEvents <-chan engine.Event
	managerStop   context.CancelFunc

	save func(state.Snapshot) error
	now  func() time.Time
}

// New loads durable state and prepares the queue. It starts no goroutines.
func New(opts Options) (*Studio, error) {
	if opts.Store == nil {
		return nil, errors.New("store is required")
	}
	if opts.Batches == nil {
		return nil, errors.New("batch runner is required")
	}
	if opts.Workflows == nil {
		return nil, errors.New("workflow runner is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Config == nil {
		opts.Config = config.Default
	}
	if opts.Logf == nil {
		opts.Logf = func(string, string) {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Studio{
		opts:               opts,
		store:              opts.Store,
		batches:            opts.Batches,
		flows:              opts.Workflows,
		ctx:                ctx,
		cancel:             cancel,
		subs:               make(map[uint64]chan Event),
		workflowRuns:       make(map[string]*state.WorkflowRun),
		workflowProgressAt: make(map[string]time.Time),
		now:                opts.Now,
	}
	s.save = s.store.Save
	if err := s.restore(); err != nil {
		cancel()
		return nil, err
	}
	s.buildWatcher()
	return s, nil
}

// Start starts the watcher and the manager event bridge.
func (s *Studio) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	s.started = true
	if ctx != nil {
		s.cancel()
		s.ctx, s.cancel = context.WithCancel(ctx)
	}
	s.mu.Unlock()

	s.bridgeManagerEvents()
	if s.watcher != nil {
		s.watcher.Start(s.ctx)
	}
	s.pump()
	return nil
}

// Close stops new work, cancels the active item, persists and shuts down.
func (s *Studio) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	cancel := s.activeCancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if s.watcher != nil {
		s.watcher.Stop()
	}
	wait := make(chan struct{})
	go func() {
		s.activeWG.Wait()
		close(wait)
	}()
	select {
	case <-wait:
	case <-ctx.Done():
	}
	_ = s.saveState()
	if s.managerStop != nil {
		s.managerStop()
	}
	if s.managerEvents != nil {
		s.batches.Unsubscribe(s.managerSub)
	}
	s.cancel()
	return s.batches.Shutdown(ctx)
}

// Warnings returns non-fatal state load warnings.
func (s *Studio) Warnings() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.warnings...)
}

// StatePath returns the state.json path.
func (s *Studio) StatePath() string { return s.store.StatePath() }

// StateWarning returns the last persistence failure.
func (s *Studio) StateWarning() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stateWarning != "" {
		return s.stateWarning
	}
	return s.snapshotWarning
}

// SaveState retries a failed persistence write and unpauses on success.
func (s *Studio) SaveState() error {
	if err := s.saveState(); err != nil {
		return err
	}
	s.mu.Lock()
	if s.pausedByErr {
		s.paused = false
		s.pausedByErr = false
	}
	s.stateWarning = ""
	s.snapshotWarning = ""
	queue := s.queueLocked()
	s.mu.Unlock()
	s.emit(Event{Type: "queue.updated", Queue: queue})
	s.pump()
	return nil
}

// Queue returns the dashboard view.
func (s *Studio) Queue() QueueSnapshot {
	s.mu.Lock()
	paused := s.paused
	warning := s.warningLocked()
	activeItem := cloneWork(s.active)
	items := append([]state.WorkItem(nil), s.queue...)
	history := append([]state.WorkItem(nil), s.history...)
	s.mu.Unlock()

	snapshot := QueueSnapshot{Paused: paused, Warning: warning, Queued: make([]WorkView, 0, len(items)), History: make([]WorkView, 0, len(history))}
	if activeItem != nil {
		view := s.workView(*activeItem, 0)
		snapshot.Active = &view
	}
	for i, item := range items {
		snapshot.Queued = append(snapshot.Queued, s.workView(item, i+1))
	}
	for _, item := range history {
		snapshot.History = append(snapshot.History, s.workView(item, 0))
	}
	return snapshot
}

func (s *Studio) workView(item state.WorkItem, position int) WorkView {
	view := WorkView{WorkItem: item, Position: position}
	if item.Kind == state.WorkBatch {
		if item.RunID != "" {
			if snapshot, ok := s.batches.Snapshot(item.RunID); ok {
				summary := snapshot.RunSummary
				view.Run = &summary
			}
		} else if item.Status == state.WorkRunning {
			if active := s.batches.Active(); active != nil {
				view.Run = active
			}
		}
	}
	if item.Kind == state.WorkWorkflow && item.WorkflowRunID != "" {
		s.mu.Lock()
		run := s.workflowRuns[item.WorkflowRunID]
		s.mu.Unlock()
		if run != nil {
			summary := run.Summary()
			view.WorkflowRun = &summary
		}
	}
	return view
}

func (s *Studio) warningLocked() string {
	switch {
	case s.stateWarning != "":
		return s.stateWarning
	case s.snapshotWarning != "":
		return s.snapshotWarning
	default:
		return s.warning
	}
}

func (s *Studio) queueLocked() *QueueSnapshot {
	items := make([]WorkView, 0, len(s.queue))
	for i, item := range s.queue {
		view := WorkView{WorkItem: item, Position: i + 1}
		items = append(items, view)
	}
	return &QueueSnapshot{Paused: s.paused, Warning: s.warningLocked(), Queued: items}
}

func (s *Studio) snapshot() state.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return state.Snapshot{
		Schema:    state.Schema,
		Paused:    s.paused,
		Active:    cloneWork(s.active),
		Queue:     append([]state.WorkItem(nil), s.queue...),
		History:   append([]state.WorkItem(nil), s.history...),
		Watch:     append([]state.WatchTarget(nil), s.watchTargets...),
		Processed: append([]state.LedgerEntry(nil), s.ledger...),
	}
}

func (s *Studio) saveState() error {
	s.saveMu.Lock()
	snapshot := s.snapshot()
	err := s.save(snapshot)
	s.saveMu.Unlock()
	if err != nil {
		s.mu.Lock()
		s.stateWarning = "state could not be saved: " + err.Error()
		s.mu.Unlock()
		s.emit(Event{Type: "state.error", Level: "error", Message: err.Error()})
		return err
	}
	s.mu.Lock()
	s.stateWarning = ""
	s.mu.Unlock()
	return nil
}

func (s *Studio) noteStateFailure(err error) {
	s.mu.Lock()
	s.stateWarning = "state could not be saved: " + err.Error()
	if !s.paused {
		s.pausedByErr = true
	}
	s.paused = true
	s.mu.Unlock()
	queue := s.Queue()
	s.emit(Event{Type: "queue.updated", Queue: &queue, Level: "error"})
}

func (s *Studio) snapshotFailure(err error) {
	s.mu.Lock()
	s.snapshotWarning = "snapshot could not be saved: " + err.Error()
	if !s.paused {
		s.pausedByErr = true
	}
	s.paused = true
	s.mu.Unlock()
	s.emit(Event{Type: "state.error", Level: "error", Message: err.Error()})
	queue := s.Queue()
	s.emit(Event{Type: "queue.updated", Queue: &queue, Level: "error"})
}

func (s *Studio) persistAndPause() {
	if err := s.saveState(); err != nil {
		s.mu.Lock()
		if !s.paused {
			s.pausedByErr = true
		}
		s.paused = true
		s.mu.Unlock()
		queue := s.Queue()
		s.emit(Event{Type: "queue.updated", Queue: &queue, Level: "error"})
	}
}

func (s *Studio) acceptingWatch() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.paused && len(s.queue) < stateQueueLimit
}

const stateQueueLimit = 50

func (s *Studio) newID(prefix string) string {
	s.mu.Lock()
	s.seq++
	seq := s.seq
	s.mu.Unlock()
	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		return fmt.Sprintf("%s-%d-%d", prefix, s.now().UnixNano(), seq)
	}
	return fmt.Sprintf("%s-%s-%s", prefix, s.now().Format("20060102-150405"), hex.EncodeToString(suffix))
}

func (s *Studio) healthError() error {
	if s.opts.Health == nil {
		return nil
	}
	return s.opts.Health()
}

func (s *Studio) scheduleHealthRetry() {
	s.mu.Lock()
	if s.healthTimer != nil || s.closed {
		s.mu.Unlock()
		return
	}
	delay := 30*time.Second + time.Duration(mathrand.IntN(10))*time.Second
	s.healthTimer = time.AfterFunc(delay, func() {
		s.mu.Lock()
		s.healthTimer = nil
		s.mu.Unlock()
		s.pump()
	})
	s.mu.Unlock()
}

func (s *Studio) setWarning(message string) {
	s.mu.Lock()
	s.warning = message
	queue := s.queueLocked()
	s.mu.Unlock()
	s.emit(Event{Type: "queue.updated", Queue: queue})
}

func (s *Studio) bridgeManagerEvents() {
	s.mu.Lock()
	if s.managerEvents != nil {
		s.mu.Unlock()
		return
	}
	id, events, _ := s.batches.Subscribe()
	ctx, stop := context.WithCancel(s.ctx)
	s.managerSub = id
	s.managerEvents = events
	s.managerStop = stop
	s.mu.Unlock()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-events:
				if !ok {
					return
				}
				s.emit(Event{
					Type:    event.Type,
					At:      event.At,
					Run:     event.Run,
					Job:     event.Job,
					Message: event.Message,
					Level:   event.Level,
				})
			}
		}
	}()
}

func cloneWork(item *state.WorkItem) *state.WorkItem {
	if item == nil {
		return nil
	}
	copy := *item
	if item.Batch != nil {
		batch := *item.Batch
		batch.Files = append([]string(nil), item.Batch.Files...)
		copy.Batch = &batch
	}
	if item.Workflow != nil {
		flow := *item.Workflow
		copy.Workflow = &flow
	}
	return &copy
}

func (s *Studio) workflowSnapshot(id string) *state.WorkflowRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	run := s.workflowRuns[id]
	if run == nil {
		return nil
	}
	copy := *run
	copy.Steps = append([]workflow.StepReport(nil), run.Steps...)
	copy.Log = append([]engine.LogEntry(nil), run.Log...)
	return &copy
}
