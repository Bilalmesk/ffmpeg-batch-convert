package studio

import (
	"context"
	"path/filepath"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/state"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/watch"
)

func (s *Studio) buildWatcher() {
	interval := s.opts.WatchInterval
	settle := s.opts.WatchSettle
	s.watcher = watch.New(watch.Options{
		Interval: interval,
		Settle:   settle,
		Config: func() config.Config {
			return s.opts.Config()
		},
		Busy: func() bool { return !s.acceptingWatch() },
		Launch: func(ctx context.Context, cfg config.Config, files []string) error {
			if len(files) == 0 {
				return nil
			}
			req := state.BatchRequest{
				Dir:       filepath.Dir(files[0]),
				Files:     append([]string(nil), files...),
				Config:    cfg,
				FileCount: len(files),
			}
			_, err := s.EnqueueBatch(ctx, req)
			return err
		},
		OnEvent: func(event watch.Event) {
			s.emit(Event{Type: "watch.event", At: event.At, Level: event.Level, Message: event.Message})
		},
		Seen: s.ledgerSeen,
	})
	if len(s.watchTargets) > 0 {
		_ = s.watcher.Restore(toWatchTargets(s.watchTargets))
	}
}

// Watch returns the watcher status.
func (s *Studio) Watch() watch.Status {
	if s.watcher == nil {
		return watch.Status{}
	}
	return s.watcher.Snapshot()
}

// AddWatch registers and persists a watched folder.
func (s *Studio) AddWatch(dir string, recursive, convertExisting bool) (watch.Target, error) {
	target, err := s.watcher.Add(dir, recursive, convertExisting)
	if err != nil {
		return watch.Target{}, err
	}
	s.mu.Lock()
	s.watchTargets = append(s.watchTargets, toWatchTarget(target))
	s.mu.Unlock()
	if err := s.saveState(); err != nil {
		return watch.Target{}, err
	}
	return target, nil
}

// RemoveWatch removes a watched folder.
func (s *Studio) RemoveWatch(id string) error {
	if err := s.watcher.Remove(id); err != nil {
		return err
	}
	s.mu.Lock()
	filtered := s.watchTargets[:0]
	for _, target := range s.watchTargets {
		if target.ID != id {
			filtered = append(filtered, target)
		}
	}
	s.watchTargets = filtered
	s.mu.Unlock()
	return s.saveState()
}

// SetWatchEnabled pauses or resumes a watched folder.
func (s *Studio) SetWatchEnabled(id string, enabled bool) (watch.Target, error) {
	target, err := s.watcher.SetEnabled(id, enabled)
	if err != nil {
		return watch.Target{}, err
	}
	s.mu.Lock()
	for i := range s.watchTargets {
		if s.watchTargets[i].ID == id {
			s.watchTargets[i].Enabled = enabled
		}
	}
	s.mu.Unlock()
	if err := s.saveState(); err != nil {
		return watch.Target{}, err
	}
	return target, nil
}

func toWatchTargets(targets []state.WatchTarget) []watch.Target {
	out := make([]watch.Target, 0, len(targets))
	for _, target := range targets {
		out = append(out, watch.Target{
			ID:        target.ID,
			Dir:       target.Dir,
			Recursive: target.Recursive,
			Enabled:   target.Enabled,
			AddedAt:   target.AddedAt,
		})
	}
	return out
}

func toWatchTarget(target watch.Target) state.WatchTarget {
	return state.WatchTarget{
		ID:        target.ID,
		Dir:       target.Dir,
		Recursive: target.Recursive,
		Enabled:   target.Enabled,
		AddedAt:   target.AddedAt,
	}
}
