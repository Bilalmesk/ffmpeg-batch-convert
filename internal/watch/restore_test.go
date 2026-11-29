package watch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
)

func TestRestoredTargetPicksUpNewFile(t *testing.T) {
	dir := t.TempDir()
	w := New(Options{Settle: 0, Seen: func(string, int64, time.Time) bool { return false }})
	if err := w.Restore([]Target{{ID: "watch-1", Dir: dir, Enabled: true, AddedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.ts"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	batches, _ := w.collectAll(time.Now(), config.Default(), true)
	if len(batches) != 1 || len(batches[0].Files) != 1 {
		t.Fatalf("%+v", batches)
	}
}

func TestSeenFileIsMarkedLaunched(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "old.ts")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	w := New(Options{Settle: 0, Seen: func(path string, size int64, mod time.Time) bool {
		return path == file && size == info.Size() && mod.Equal(info.ModTime())
	}})
	if err := w.Restore([]Target{{ID: "watch-1", Dir: dir, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	batches, _ := w.collectAll(time.Now(), config.Default(), true)
	if len(batches) != 0 {
		t.Fatalf("seen file launched again: %+v", batches)
	}
}

func TestChangedFingerprintIsPending(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "old.ts")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(file)
	w := New(Options{Settle: 0, Seen: func(path string, size int64, mod time.Time) bool {
		return path == file && size == info.Size() && mod.Equal(info.ModTime())
	}})
	if err := w.Restore([]Target{{ID: "watch-1", Dir: dir, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	batches, _ := w.collectAll(time.Now(), config.Default(), true)
	if len(batches) != 1 {
		t.Fatalf("changed file not queued: %+v", batches)
	}
}

func TestRestoreKeepsOfflineTarget(t *testing.T) {
	w := New(Options{})
	if err := w.Restore([]Target{{ID: "watch-1", Dir: filepath.Join(t.TempDir(), "missing"), Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	status := w.Snapshot()
	if len(status.Targets) != 1 || status.Targets[0].ID != "watch-1" {
		t.Fatalf("%+v", status.Targets)
	}
}
