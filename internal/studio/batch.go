package studio

import (
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/engine"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
)

func (s *Studio) executeBatch(item *state.WorkItem) {
	req := item.Batch
	if req == nil {
		s.finish(item, state.WorkFailed, "batch request is missing")
		return
	}
	snapshot, err := s.batches.Start(s.ctx, req.Config, req.Files)
	if err != nil {
		s.finish(item, state.WorkFailed, err.Error())
		return
	}
	s.mu.Lock()
	item.RunID = snapshot.ID
	s.mu.Unlock()
	if err := s.store.SaveRun(snapshot); err != nil {
		s.opts.Logf("warn", "save run snapshot: "+err.Error())
		s.snapshotFailure(err)
	}
	_ = s.saveState()

	if done, ok := s.batches.Done(snapshot.ID); ok {
		<-done
	}
	final, ok := s.batches.Snapshot(snapshot.ID)
	if !ok {
		s.finish(item, state.WorkFailed, "run snapshot disappeared")
		return
	}
	if err := s.store.SaveRun(final); err != nil {
		s.opts.Logf("warn", "save final run snapshot: "+err.Error())
		s.snapshotFailure(err)
	}
	s.recordLedger(final)
	s.finish(item, workStatusForRun(final.Status), final.Error)
}

func workStatusForRun(status engine.Status) state.WorkStatus {
	switch status {
	case engine.StatusDone:
		return state.WorkDone
	case engine.StatusPartial:
		return state.WorkPartial
	case engine.StatusCanceled:
		return state.WorkCanceled
	default:
		return state.WorkFailed
	}
}

func (s *Studio) recordLedger(snapshot *engine.RunSnapshot) {
	if snapshot == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, job := range snapshot.Jobs {
		if job == nil || job.SourceMTime == nil {
			continue
		}
		record := job.Status == engine.StatusDone
		if job.Status == engine.StatusSkipped && strings.Contains(job.Reason, "already exists") {
			record = true
		}
		if !record {
			continue
		}
		entry := state.LedgerEntry{Path: filepath.Clean(job.Input), Size: job.SizeBytes, Mod: *job.SourceMTime}
		index := -1
		for i := range s.ledger {
			if sameLedgerPath(s.ledger[i].Path, entry.Path) {
				index = i
				break
			}
		}
		if index >= 0 {
			s.ledger = append(s.ledger[:index], s.ledger[index+1:]...)
		}
		s.ledger = append(s.ledger, entry)
	}
	if len(s.ledger) > 20_000 {
		s.ledger = append([]state.LedgerEntry(nil), s.ledger[len(s.ledger)-20_000:]...)
	}
}

func (s *Studio) ledgerSeen(path string, size int64, modTime time.Time) bool {
	clean := filepath.Clean(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.ledger {
		if sameLedgerPath(entry.Path, clean) && entry.Size == size && entry.Mod.Equal(modTime) {
			return true
		}
	}
	return false
}

func sameLedgerPath(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (s *Studio) ledgerCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.ledger)
}
