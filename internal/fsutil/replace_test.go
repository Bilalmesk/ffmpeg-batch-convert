package fsutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("%s: got %q want %q", path, got, want)
	}
}

func TestReplaceReplacesExistingDestination(t *testing.T) {
	dir := t.TempDir()
	src := write(t, dir, "src", "new")
	dst := write(t, dir, "dst", "old")
	if err := Replace(src, dst); err != nil {
		t.Fatal(err)
	}
	assertFile(t, dst, "new")
	if _, err := os.Stat(BackupPath(dst)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("backup left behind")
	}
}

func TestReplaceRestoresDestinationWhenRenameFails(t *testing.T) {
	dir := t.TempDir()
	src := write(t, dir, "src", "new")
	dst := write(t, dir, "dst", "old")
	original := rename
	defer func() { rename = original }()

	calls := 0
	rename = func(a, b string) error {
		calls++
		if calls == 1 || calls == 3 {
			return errors.New("locked")
		}
		return os.Rename(a, b)
	}
	if err := Replace(src, dst); err == nil {
		t.Fatal("expected failure")
	}
	assertFile(t, dst, "old")
	if _, err := os.Stat(BackupPath(dst)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("backup left behind after recovery")
	}
}

func TestRecoverRestoresBackup(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(BackupPath(dst), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Recover(dst); err != nil {
		t.Fatal(err)
	}
	assertFile(t, dst, "old")
}

func TestWriteFileReplaces(t *testing.T) {
	dir := t.TempDir()
	path := write(t, dir, "state.json", "old")
	if err := WriteFile(path, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	assertFile(t, path, "new")
}
