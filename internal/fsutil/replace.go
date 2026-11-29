// Package fsutil contains crash-safe file helpers shared by the engine,
// configuration, workflows and the persistent state store.
package fsutil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// The variables make failure injection possible in tests without exporting a
// hook from the production API.
var (
	rename = os.Rename
	remove = os.Remove
)

// BackupPath is the temporary name used while replacing a destination.
func BackupPath(path string) string { return path + ".ffbatch-bak" }

// Replace moves src over dst. If the direct rename fails, the existing
// destination is renamed aside first and restored if the retry fails, so a
// failed replacement never destroys the old file.
func Replace(src, dst string) error {
	if err := Recover(dst); err != nil {
		return err
	}
	firstErr := rename(src, dst)
	if firstErr == nil {
		return nil
	}
	if !fileExists(dst) {
		return fmt.Errorf("move %s to %s: %w", filepath.Base(src), filepath.Base(dst), firstErr)
	}

	backup := BackupPath(dst)
	_ = remove(backup)
	if err := rename(dst, backup); err != nil {
		return fmt.Errorf("back up %s: %w", filepath.Base(dst), firstErr)
	}
	if err := rename(src, dst); err != nil {
		if restoreErr := rename(backup, dst); restoreErr != nil {
			return fmt.Errorf("replace %s: %v (restore also failed: %v)", filepath.Base(dst), err, restoreErr)
		}
		return fmt.Errorf("replace %s: %w", filepath.Base(dst), err)
	}
	_ = remove(backup)
	return nil
}

// Recover restores a destination left behind by an interrupted replacement.
func Recover(path string) error {
	if fileExists(path) {
		return nil
	}
	backup := BackupPath(path)
	if !fileExists(backup) {
		return nil
	}
	if err := rename(backup, path); err != nil {
		return fmt.Errorf("recover %s: %w", filepath.Base(path), err)
	}
	return nil
}

// WriteFile writes data atomically and then replaces path.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create folder: %w", err)
	}
	file, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	temp := file.Name()
	cleanup := func() {
		_ = file.Close()
		_ = os.Remove(temp)
	}
	if err := file.Chmod(perm); err != nil {
		cleanup()
		return fmt.Errorf("set permissions: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write: %w", err)
	}
	if err := file.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("close: %w", err)
	}
	if err := Replace(temp, path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}
