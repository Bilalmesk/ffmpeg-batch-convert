package studio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
)

// EnqueueBatch freezes a batch and appends it to the durable queue.
func (s *Studio) EnqueueBatch(ctx context.Context, req state.BatchRequest) (EnqueueResult, error) {
	req.Config.Normalize()
	if err := req.Config.Validate(); err != nil {
		return EnqueueResult{}, err
	}
	if len(req.Files) == 0 && strings.TrimSpace(req.Dir) != "" {
		req.Files = []string{req.Dir}
	}
	if err := s.freezeBatchInputs(&req); err != nil {
		return EnqueueResult{}, err
	}
	count := req.FileCount
	item := &state.WorkItem{
		ID:        s.newID("work"),
		Kind:      state.WorkBatch,
		Status:    state.WorkQueued,
		Title:     fmt.Sprintf("%s · %d %s", titleCase(string(req.Config.Mode)), count, fileWord(count)),
		CreatedAt: s.now(),
		Batch:     &req,
	}
	return s.enqueue(item)
}

const maxBatchFiles = 10_000

// freezeBatchInputs expands directories at enqueue time and stores the exact
// file list, so a queued batch cannot change when the folder changes later.
func (s *Studio) freezeBatchInputs(req *state.BatchRequest) error {
	seen := make(map[string]bool)
	var files []string
	total := 0
	for _, input := range req.Files {
		abs, err := filepath.Abs(input)
		if err != nil {
			return fmt.Errorf("resolve %s: %w", input, err)
		}
		info, err := os.Stat(abs)
		if err != nil {
			key := strings.ToLower(filepath.Clean(abs))
			if !seen[key] {
				seen[key] = true
				total++
				if len(files) < maxBatchFiles {
					files = append(files, abs)
				}
			}
			continue
		}
		if info.IsDir() {
			if req.Dir == "" {
				req.Dir = abs
			}
			candidates, err := engine.Scan(abs, req.Config.Recursive, engine.ScanExtensions(req.Config))
			if err != nil {
				return err
			}
			for _, candidate := range candidates {
				key := strings.ToLower(filepath.Clean(candidate.Path))
				if seen[key] {
					continue
				}
				seen[key] = true
				total++
				if len(files) < maxBatchFiles {
					files = append(files, candidate.Path)
				}
			}
			continue
		}
		key := strings.ToLower(filepath.Clean(abs))
		if seen[key] {
			continue
		}
		seen[key] = true
		total++
		if len(files) < maxBatchFiles {
			files = append(files, abs)
		}
	}
	if len(files) == 0 {
		return engine.ErrNoFiles
	}
	if req.Dir == "" {
		req.Dir = filepath.Dir(files[0])
	}
	req.Files = files
	req.FileCount = total
	req.Truncated = total > len(files)
	return nil
}

// EnqueueWorkflow freezes a validated workflow document and appends it.
func (s *Studio) EnqueueWorkflow(ctx context.Context, req state.WorkflowRequest) (EnqueueResult, error) {
	if err := req.Workflow.Validate(); err != nil {
		return EnqueueResult{}, err
	}
	input, err := filepath.Abs(req.Input)
	if err != nil {
		return EnqueueResult{}, err
	}
	info, err := os.Stat(input)
	if err != nil {
		return EnqueueResult{}, fmt.Errorf("input: %w", err)
	}
	if info.IsDir() {
		return EnqueueResult{}, errors.New("workflow input must be a file")
	}
	req.Input = input
	if req.OutputDir != "" {
		if req.OutputDir, err = filepath.Abs(req.OutputDir); err != nil {
			return EnqueueResult{}, err
		}
	}
	item := &state.WorkItem{
		ID:        s.newID("work"),
		Kind:      state.WorkWorkflow,
		Status:    state.WorkQueued,
		Title:     req.Workflow.Name,
		CreatedAt: s.now(),
		Workflow:  &req,
	}
	return s.enqueue(item)
}

func (s *Studio) enqueue(item *state.WorkItem) (EnqueueResult, error) {
	s.mu.Lock()
	if len(s.queue) >= stateQueueLimit {
		s.mu.Unlock()
		return EnqueueResult{}, ErrQueueFull
	}
	s.queue = append(s.queue, *item)
	s.mu.Unlock()

	if err := s.saveState(); err != nil {
		s.mu.Lock()
		for i := range s.queue {
			if s.queue[i].ID == item.ID {
				s.queue = append(s.queue[:i], s.queue[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
		s.noteStateFailure(err)
		return EnqueueResult{}, fmt.Errorf("save queue: %w", err)
	}
	queue := s.Queue()
	s.emit(Event{Type: "queue.updated", Queue: &queue})
	s.pump()

	view := s.workView(*item, 0)
	result := EnqueueResult{Work: view}
	if item.RunID != "" {
		if snapshot, ok := s.batches.Snapshot(item.RunID); ok {
			result.Run = snapshot
		}
	}
	return result, nil
}

func (s *Studio) pump() {
	s.pumpMu.Lock()
	defer s.pumpMu.Unlock()

	s.mu.Lock()
	if s.closed || s.paused || s.active != nil || len(s.queue) == 0 {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	if err := s.healthError(); err != nil {
		s.setWarning("waiting for FFmpeg: " + err.Error())
		s.scheduleHealthRetry()
		return
	}

	s.mu.Lock()
	if s.closed || s.paused || s.active != nil || len(s.queue) == 0 {
		s.mu.Unlock()
		return
	}
	item := s.queue[0]
	s.queue = s.queue[1:]
	now := s.now()
	item.Status = state.WorkRunning
	item.StartedAt = &now
	s.active = &item
	s.warning = ""
	s.mu.Unlock()

	_ = s.saveState()
	queue := s.Queue()
	s.emit(Event{Type: "work.started", Work: cloneWork(&item), Queue: &queue})
	s.activeWG.Add(1)
	go func() {
		defer s.activeWG.Done()
		s.execute(&item)
	}()
}

func (s *Studio) execute(item *state.WorkItem) {
	switch item.Kind {
	case state.WorkBatch:
		s.executeBatch(item)
	case state.WorkWorkflow:
		s.executeWorkflow(item)
	default:
		s.finish(item, state.WorkFailed, "unknown work kind")
	}
}

func (s *Studio) finish(item *state.WorkItem, status state.WorkStatus, errText string) {
	now := s.now()
	s.mu.Lock()
	item.Status = status
	item.FinishedAt = &now
	item.Error = errText
	if item.Kind == state.WorkWorkflow && item.WorkflowRunID != "" {
		delete(s.workflowProgressAt, item.WorkflowRunID)
	}
	if s.active == item {
		s.active = nil
	}
	s.activeCancel = nil
	s.history = append([]state.WorkItem{*item}, s.history...)
	if len(s.history) > 100 {
		s.history = s.history[:100]
	}
	s.mu.Unlock()

	s.persistAndPause()
	queue := s.Queue()
	s.emit(Event{Type: "work.finished", Work: cloneWork(item), Queue: &queue})
	s.pump()
}

// SetPaused stops or resumes starting queued work. The active item continues.
func (s *Studio) SetPaused(paused bool) error {
	s.mu.Lock()
	previous := s.paused
	s.paused = paused
	s.pausedByErr = false
	s.mu.Unlock()
	if err := s.saveState(); err != nil {
		s.mu.Lock()
		s.paused = previous
		s.mu.Unlock()
		s.noteStateFailure(err)
		return err
	}
	if !paused {
		s.mu.Lock()
		s.snapshotWarning = ""
		s.mu.Unlock()
	}
	queue := s.Queue()
	s.emit(Event{Type: "queue.updated", Queue: &queue})
	if !paused {
		s.pump()
	}
	return nil
}

// DeleteQueued cancels a queued item and moves it to history.
func (s *Studio) DeleteQueued(id string) error {
	s.mu.Lock()
	previousQueue := append([]state.WorkItem(nil), s.queue...)
	previousHistory := append([]state.WorkItem(nil), s.history...)
	index := -1
	for i, item := range s.queue {
		if item.ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		s.mu.Unlock()
		return ErrWorkNotFound
	}
	item := s.queue[index]
	s.queue = append(s.queue[:index], s.queue[index+1:]...)
	now := s.now()
	item.Status = state.WorkCanceled
	item.FinishedAt = &now
	item.Error = "canceled before start"
	s.history = append([]state.WorkItem{item}, s.history...)
	if len(s.history) > 100 {
		s.history = s.history[:100]
	}
	s.mu.Unlock()

	if err := s.saveState(); err != nil {
		s.mu.Lock()
		s.queue = previousQueue
		s.history = previousHistory
		s.mu.Unlock()
		s.noteStateFailure(err)
		return err
	}
	queue := s.Queue()
	s.emit(Event{Type: "queue.updated", Queue: &queue})
	return nil
}

// Promote moves a queued item to the front.
func (s *Studio) Promote(id string) error {
	s.mu.Lock()
	previous := append([]state.WorkItem(nil), s.queue...)
	index := -1
	for i, item := range s.queue {
		if item.ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		s.mu.Unlock()
		return ErrWorkNotFound
	}
	item := s.queue[index]
	copy(s.queue[1:index+1], s.queue[:index])
	s.queue[0] = item
	s.mu.Unlock()

	if err := s.saveState(); err != nil {
		s.mu.Lock()
		s.queue = previous
		s.mu.Unlock()
		s.noteStateFailure(err)
		return err
	}
	queue := s.Queue()
	s.emit(Event{Type: "queue.updated", Queue: &queue})
	s.pump()
	return nil
}

// Retry requeues a failed or interrupted history item.
func (s *Studio) Retry(id string) (EnqueueResult, error) {
	s.mu.Lock()
	var item *state.WorkItem
	for i := range s.history {
		if s.history[i].ID == id {
			copy := s.history[i]
			item = &copy
			break
		}
	}
	s.mu.Unlock()
	if item == nil {
		return EnqueueResult{}, ErrWorkNotFound
	}
	if item.Status != state.WorkFailed && item.Status != state.WorkInterrupted {
		return EnqueueResult{}, errors.New("only failed or interrupted work can be retried")
	}
	switch item.Kind {
	case state.WorkBatch:
		if item.Batch == nil {
			return EnqueueResult{}, errors.New("work item has no batch request")
		}
		return s.EnqueueBatch(s.ctx, *item.Batch)
	case state.WorkWorkflow:
		if item.Workflow == nil {
			return EnqueueResult{}, errors.New("work item has no workflow request")
		}
		return s.EnqueueWorkflow(s.ctx, *item.Workflow)
	default:
		return EnqueueResult{}, errors.New("unknown work kind")
	}
}

// CancelActive stops the running item.
func (s *Studio) CancelActive() error {
	s.mu.Lock()
	if s.active == nil {
		s.mu.Unlock()
		return ErrWorkNotFound
	}
	item := *s.active
	cancel := s.activeCancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if item.Kind == state.WorkBatch && item.RunID != "" {
		return s.batches.Cancel(item.RunID)
	}
	return nil
}

// ActiveRun returns the running batch summary, if any.
func (s *Studio) ActiveRun() *engine.RunSummary { return s.batches.Active() }

// Runs returns batch summaries newest-first.
func (s *Studio) Runs() []engine.RunSummary { return s.batches.List() }

// RunSnapshot returns one batch snapshot.
func (s *Studio) RunSnapshot(id string) (*engine.RunSnapshot, bool) { return s.batches.Snapshot(id) }

// RunReport renders a batch report.
func (s *Studio) RunReport(id, format string) ([]byte, string, error) {
	return s.batches.Report(id, format)
}

// CancelRun cancels an active batch.
func (s *Studio) CancelRun(id string) error { return s.batches.Cancel(id) }

// RetryRun enqueues the failed inputs of a batch run.
func (s *Studio) RetryRun(ctx context.Context, id string) (EnqueueResult, error) {
	snapshot, ok := s.batches.Snapshot(id)
	if !ok {
		return EnqueueResult{}, engine.ErrNotFound
	}
	var files []string
	seen := make(map[string]bool)
	for _, job := range snapshot.Jobs {
		if job.Status != engine.StatusFailed || job.Input == "" {
			continue
		}
		key := strings.ToLower(filepath.Clean(job.Input))
		if seen[key] {
			continue
		}
		seen[key] = true
		files = append(files, job.Input)
	}
	if len(files) == 0 {
		return EnqueueResult{}, engine.ErrNoFailures
	}
	req := state.BatchRequest{Dir: snapshot.Root, Files: files, Config: snapshot.Config, FileCount: len(files)}
	return s.EnqueueBatch(ctx, req)
}

func titleCase(value string) string {
	if value == "" {
		return ""
	}
	return strings.ToUpper(value[:1]) + value[1:]
}

func fileWord(n int) string {
	if n == 1 {
		return "file"
	}
	return "files"
}

func (s *Studio) setTime(t time.Time) { s.now = func() time.Time { return t } }
