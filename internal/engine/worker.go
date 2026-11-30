package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/fsutil"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/hashutil"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
)

func (m *Manager) runJob(ctx context.Context, run *Run, job *Job) {
	cfg := run.Config
	if job.Status != StatusPending {
		return
	}
	if ctx.Err() != nil {
		m.cancelJob(run, job)
		return
	}

	started := time.Now()
	m.setJob(run, job, "job.started", func() {
		job.Status = StatusRunning
		job.Stage = "starting"
		job.StartedAt = &started
		job.Progress = 0
	})

	if cfg.Mode == config.ModeRename {
		m.runRename(ctx, run, job)
		return
	}
	m.runConvert(ctx, run, job)
}

func (m *Manager) runConvert(ctx context.Context, run *Run, job *Job) {
	cfg := run.Config

	m.setJob(run, job, "job.updated", func() { job.Stage = "probing" })
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	info, err := mediainfo.Probe(probeCtx, m.tool.FFprobe, job.Input)
	cancel()
	if err != nil {
		m.failJob(run, job, fmt.Errorf("probe failed: %w", err))
		return
	}

	sourceInfo, statErr := os.Stat(job.Input)
	sourceSize := job.SizeBytes
	var sourceMod time.Time
	if statErr == nil {
		sourceSize = sourceInfo.Size()
		sourceMod = sourceInfo.ModTime()
	}

	m.setJob(run, job, "job.updated", func() {
		job.SizeBytes = sourceSize
		job.DurationMs = info.DurationMs
		if info.Video != nil {
			job.Resolution = fmt.Sprintf("%dx%d", info.Video.Width, info.Video.Height)
			job.VideoCodec = info.Video.Codec
		}
		if len(info.Audios) > 0 {
			job.AudioCodec = info.Audios[0].Codec
		}
		job.Stage = "converting"
	})

	verify := verificationRequired(cfg)
	hashFiles := hashingRequired(cfg)

	if cfg.DryRun {
		build := ffmpeg.Build(ffmpeg.BuildRequest{Cfg: cfg, Input: job.Input, Output: job.Output, Info: info, Encoders: m.encoderMap(ctx), Usable: m.usableMap(ctx)})
		now := time.Now()
		m.setJob(run, job, "job.planned", func() {
			job.Status = StatusPlanned
			job.Stage = ""
			job.Progress = 100
			job.Command = build.Command
			job.Warnings = append(job.Warnings, build.Warnings...)
			job.FinishedAt = &now
		})
		m.log(run, "info", "Dry run: "+job.Name)
		return
	}

	var safetyWarnings []string
	if verify && !cfg.VerifyOutput {
		safetyWarnings = append(safetyWarnings, "output verification forced because sources are archived or deleted")
	}
	if hashFiles && !cfg.HashFiles {
		safetyWarnings = append(safetyWarnings, "SHA-256 hashing forced because sources are archived or deleted")
	}
	for _, warning := range safetyWarnings {
		m.log(run, "warn", job.Name+": "+warning)
	}
	if len(safetyWarnings) > 0 {
		m.setJob(run, job, "job.updated", func() {
			job.Warnings = append(job.Warnings, safetyWarnings...)
		})
	}

	if err := os.MkdirAll(filepath.Dir(job.Output), 0o755); err != nil {
		m.failJob(run, job, fmt.Errorf("create output folder: %w", err))
		return
	}
	if err := ensureOutputSpace(cfg, job); err != nil {
		m.failJob(run, job, err)
		return
	}

	ext := filepath.Ext(job.Output)
	base := strings.TrimSuffix(filepath.Base(job.Output), ext)
	temp := filepath.Join(filepath.Dir(job.Output), fmt.Sprintf(".%s.ffbatch-%s.part%s", base, job.ID, ext))
	_ = os.Remove(temp)

	if hashFiles {
		m.setJob(run, job, "job.updated", func() { job.Stage = "hashing source" })
		sourceHash, err := hashutil.SHA256(ctx, job.Input)
		if err != nil {
			if ctx.Err() != nil {
				m.markCanceled(run, job)
				return
			}
			m.failJob(run, job, fmt.Errorf("hash source: %w", err))
			return
		}
		m.setJob(run, job, "job.updated", func() {
			job.SourceSHA256 = sourceHash
			job.Stage = "converting"
		})
	}

	totalMs := EffectiveDurationMs(cfg, info)
	if totalMs <= 0 {
		totalMs = info.DurationMs
	}
	encoders := m.encoderMap(ctx)
	build := ffmpeg.Build(ffmpeg.BuildRequest{Cfg: cfg, Input: job.Input, Output: temp, Info: info, Encoders: encoders, Usable: m.usableMap(ctx)})
	hardwareFamily := build.EncoderFamily
	hardware := hardwareFamily != "" && hardwareFamily != ffmpeg.EncoderSoftware
	var firstErr error
	var lastDuration time.Duration
	verified := false
	verification := "skipped"
	attemptCfg := cfg

	for attempt := 1; attempt <= 2; attempt++ {
		if attempt == 2 {
			fallback := cfg
			fallback.Encoder = "software"
			attemptCfg = fallback
			build = ffmpeg.Build(ffmpeg.BuildRequest{Cfg: fallback, Input: job.Input, Output: temp, Info: info, Encoders: encoders, Usable: m.usableMap(ctx)})
			warning := fmt.Sprintf("hardware encoder %s failed: %v; retrying with software", hardwareFamily, firstErr)
			m.setJob(run, job, "job.updated", func() {
				job.Warnings = append(job.Warnings, warning)
				job.Progress = 0
			})
			m.log(run, "warn", job.Name+": "+warning)
		}
		displayCmd := strings.Replace(build.Command, temp, job.Output, 1)
		m.setJob(run, job, "job.updated", func() {
			job.Command = displayCmd
			job.ExecutedCommand = build.Command
			job.Warnings = append(job.Warnings, build.Warnings...)
			job.Progress = 0
			job.Stage = "converting"
		})
		for _, warning := range build.Warnings {
			m.log(run, "warn", job.Name+": "+warning)
		}
		runResult, runErr := m.tool.Run(ctx, build.Args, ffmpeg.RunOptions{
			TotalMs: totalMs,
			OnProgress: func(progress ffmpeg.Progress) {
				m.updateProgress(run, job, progress)
			},
		})
		lastDuration = runResult.Duration
		if runErr == nil && verify {
			m.setJob(run, job, "job.updated", func() { job.Stage = "verifying" })
			if verifyErr := verifyOutput(ctx, m.tool, attemptCfg, info, temp); verifyErr != nil {
				runErr = fmt.Errorf("output verification failed: %w", verifyErr)
				m.setJob(run, job, "job.updated", func() { job.Verification = "failed" })
			}
		}
		if runErr == nil {
			verified = verify
			if verify {
				verification = "passed"
			}
			break
		}
		_ = os.Remove(temp)
		if ctx.Err() != nil || errors.Is(runErr, context.Canceled) {
			m.markCanceled(run, job)
			return
		}
		if attempt == 1 && hardware && cfg.EncoderFallback {
			firstErr = runErr
			continue
		}
		if attempt == 2 && firstErr != nil {
			runErr = fallbackFailure(firstErr, runErr)
		}
		m.failJob(run, job, runErr)
		return
	}

	if hashFiles {
		m.setJob(run, job, "job.updated", func() { job.Stage = "hashing output" })
		outputHash, err := hashutil.SHA256(ctx, temp)
		if err != nil {
			_ = os.Remove(temp)
			if ctx.Err() != nil {
				m.markCanceled(run, job)
				return
			}
			m.failJob(run, job, fmt.Errorf("hash output: %w", err))
			return
		}
		m.setJob(run, job, "job.updated", func() { job.OutputSHA256 = outputHash })
	}

	m.setJob(run, job, "job.updated", func() { job.Stage = "finalizing" })
	dest := job.Output
	appeared := fileExists(dest)
	switch {
	case appeared && cfg.Overwrite == config.OverwriteSkip:
		_ = os.Remove(temp)
		m.skipJob(run, job, "output appeared during the run")
		return
	case appeared && cfg.Overwrite == config.OverwriteFail:
		_ = os.Remove(temp)
		m.failJob(run, job, errors.New("output appeared during the run"))
		return
	case appeared && cfg.Overwrite == config.OverwriteNumbering:
		dest = uniquePath(dest, map[string]bool{}, true)
	}
	if err := replaceFile(temp, dest); err != nil {
		_ = os.Remove(temp)
		m.failJob(run, job, fmt.Errorf("finalise output: %w", err))
		return
	}

	size := statSize(dest)
	now := time.Now()
	m.setJob(run, job, "job.done", func() {
		job.Output = dest
		job.OutputBytes = size
		job.Status = StatusDone
		job.Stage = ""
		job.Progress = 100
		job.ETASeconds = 0
		job.Verified = verified
		job.Verification = verification
		job.FinishedAt = &now
	})

	// Never archive or delete a source that changed while it was being read.
	if cfg.ArchiveDir != "" || cfg.DeleteSource {
		if !samePath(job.Input, dest) {
			switch {
			case statErr != nil:
				m.log(run, "warn", fmt.Sprintf("%s: converted, but the source could not be re-checked; leaving it in place", job.Name))
				m.setJob(run, job, "job.updated", func() {
					job.Warnings = append(job.Warnings, "source could not be re-checked; not archived or deleted")
				})
			case !sourceStillMatches(job.Input, sourceSize, sourceMod):
				m.log(run, "warn", fmt.Sprintf("%s: source changed during conversion; leaving it in place", job.Name))
				m.setJob(run, job, "job.updated", func() {
					job.Warnings = append(job.Warnings, "source changed during conversion; not archived or deleted")
				})
			case cfg.ArchiveDir != "":
				m.setJob(run, job, "job.updated", func() { job.Stage = "archiving source" })
				archived, err := archiveSource(run, job, cfg)
				if err != nil {
					m.log(run, "warn", fmt.Sprintf("%s: converted, but the source could not be archived: %v", job.Name, err))
					m.setJob(run, job, "job.updated", func() {
						job.Warnings = append(job.Warnings, "source could not be archived: "+err.Error())
					})
				} else {
					m.setJob(run, job, "job.updated", func() {
						job.SourceArchivedTo = archived
						job.SourceRemoved = true
					})
					m.log(run, "info", fmt.Sprintf("%s: archived source to %s", job.Name, archived))
				}
			default:
				if err := os.Remove(job.Input); err != nil {
					m.log(run, "warn", fmt.Sprintf("%s: converted, but the source could not be deleted: %v", job.Name, err))
					m.setJob(run, job, "job.updated", func() {
						job.Warnings = append(job.Warnings, "source could not be deleted: "+err.Error())
					})
				} else {
					m.setJob(run, job, "job.updated", func() { job.SourceRemoved = true })
				}
			}
		}
	}

	details := []string{humanBytes(size), humanDuration(lastDuration)}
	if job.Speed > 0.01 {
		details = append(details, fmt.Sprintf("%.1f×", job.Speed))
	}
	if verified {
		details = append(details, "verified")
	}
	if job.SourceArchivedTo != "" {
		details = append(details, "source archived")
	} else if job.SourceRemoved {
		details = append(details, "source removed")
	}
	m.log(run, "info", fmt.Sprintf("✓ %s · %s", job.Name, strings.Join(details, " · ")))
}

func (m *Manager) runRename(ctx context.Context, run *Run, job *Job) {
	cfg := run.Config
	if ctx.Err() != nil {
		m.markCanceled(run, job)
		return
	}

	sourceInfo, err := os.Stat(job.Input)
	if err != nil {
		m.failJob(run, job, fmt.Errorf("stat source: %w", err))
		return
	}

	dest := job.Output
	if fileExists(dest) {
		switch cfg.Overwrite {
		case config.OverwriteSkip:
			m.skipJob(run, job, "output already exists")
			return
		case config.OverwriteFail:
			m.failJob(run, job, errors.New("output already exists"))
			return
		case config.OverwriteNumbering:
			dest = uniquePath(dest, map[string]bool{}, true)
		}
	}

	command := fmt.Sprintf("move %q -> %q", job.Input, dest)
	if cfg.DryRun {
		now := time.Now()
		m.setJob(run, job, "job.planned", func() {
			job.Status = StatusPlanned
			job.Stage = ""
			job.Progress = 100
			job.Command = command
			job.FinishedAt = &now
		})
		m.log(run, "info", "Dry run: "+job.Name)
		return
	}

	hashSource := hashingRequired(cfg)
	var sourceHash string
	if hashSource {
		m.setJob(run, job, "job.updated", func() { job.Stage = "hashing source" })
		sourceHash, err = hashutil.SHA256(ctx, job.Input)
		if err != nil {
			if ctx.Err() != nil {
				m.markCanceled(run, job)
				return
			}
			m.failJob(run, job, fmt.Errorf("hash source: %w", err))
			return
		}
	}

	m.setJob(run, job, "job.updated", func() {
		job.Stage = "renaming"
		job.Command = command
		job.ExecutedCommand = command
	})
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		m.failJob(run, job, fmt.Errorf("create output folder: %w", err))
		return
	}
	if err := moveFile(job.Input, dest, cfg.Overwrite == config.OverwriteReplace); err != nil {
		m.failJob(run, job, fmt.Errorf("rename: %w", err))
		return
	}

	size := statSize(dest)
	verified := verificationRequired(cfg)
	verification := "skipped"
	if verified {
		if size != sourceInfo.Size() {
			verified = false
			verification = "failed"
			m.setJob(run, job, "job.updated", func() { job.Verification = verification })
			m.failJob(run, job, fmt.Errorf("renamed file size is %d, expected %d", size, sourceInfo.Size()))
			return
		}
		verification = "passed"
	}
	var outputHash string
	if hashSource {
		outputHash, err = hashutil.SHA256(ctx, dest)
		if err != nil {
			m.failJob(run, job, fmt.Errorf("hash renamed output: %w", err))
			return
		}
		if outputHash != sourceHash {
			m.failJob(run, job, fmt.Errorf("renamed output hash does not match the source"))
			return
		}
	}
	now := time.Now()
	m.setJob(run, job, "job.done", func() {
		job.Output = dest
		job.OutputBytes = size
		job.Status = StatusDone
		job.Stage = ""
		job.Progress = 100
		job.SourceRemoved = true
		job.Verified = verified
		job.Verification = verification
		if hashSource {
			job.SourceSHA256 = sourceHash
			job.OutputSHA256 = outputHash
		}
		job.FinishedAt = &now
	})
	message := fmt.Sprintf("✓ %s · renamed to %s", job.Name, filepath.Base(dest))
	if verified {
		message += " · verified"
	}
	m.log(run, "info", message)
}

func fallbackFailure(first, second error) error {
	return fmt.Errorf("%v; software retry also failed: %w", first, second)
}

func (m *Manager) updateProgress(run *Run, job *Job, progress ffmpeg.Progress) {
	m.mu.Lock()
	job.Progress = clampPercent(progress.Percent)
	job.Speed = progress.Speed
	job.FPS = progress.FPS
	job.Bitrate = progress.Bitrate
	job.ETASeconds = progress.ETASeconds
	job.OutTimeMs = progress.OutTimeMs
	summary := run.summary()
	copy := job.Clone()
	m.mu.Unlock()
	m.broadcast(Event{Type: "job.progress", At: time.Now(), Run: &summary, Job: copy})
}

func (m *Manager) failJob(run *Run, job *Job, err error) {
	now := time.Now()
	m.setJob(run, job, "job.failed", func() {
		job.Status = StatusFailed
		job.Stage = ""
		job.Error = err.Error()
		job.FinishedAt = &now
	})
	m.log(run, "error", fmt.Sprintf("✗ %s: %s", job.Name, err.Error()))
}

func (m *Manager) skipJob(run *Run, job *Job, reason string) {
	now := time.Now()
	m.setJob(run, job, "job.skipped", func() {
		job.Status = StatusSkipped
		job.Stage = ""
		job.Reason = reason
		job.FinishedAt = &now
	})
	m.log(run, "warn", fmt.Sprintf("Skipped %s: %s", job.Name, reason))
}

func (m *Manager) markCanceled(run *Run, job *Job) {
	now := time.Now()
	m.setJob(run, job, "job.canceled", func() {
		job.Status = StatusCanceled
		job.Stage = ""
		job.Error = "cancelled"
		job.ETASeconds = 0
		job.Speed = 0
		job.FinishedAt = &now
	})
	m.log(run, "warn", fmt.Sprintf("Cancelled %s", job.Name))
}

func replaceFile(src, dst string) error {
	return fsutil.Replace(src, dst)
}

// moveFile renames across folders, falling back to copy+delete across volumes.
func moveFile(src, dst string, overwrite bool) error {
	if !overwrite && fileExists(dst) {
		return fmt.Errorf("%s already exists", filepath.Base(dst))
	}
	if overwrite && fileExists(dst) {
		if err := fsutil.Replace(src, dst); err == nil {
			return nil
		}
	} else if err := os.Rename(src, dst); err == nil {
		return nil
	}

	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	temp := dst + ".ffbatch-copy.part"
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		_ = in.Close()
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = in.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = in.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = in.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := in.Close(); err != nil {
		_ = os.Remove(temp)
		return err
	}
	if err := replaceFile(temp, dst); err != nil {
		_ = os.Remove(temp)
		return err
	}
	if copied, err := os.Stat(dst); err != nil || copied.Size() != info.Size() {
		_ = os.Remove(dst)
		return fmt.Errorf("copy verification failed for %s", filepath.Base(src))
	}
	_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
	if err := os.Remove(src); err != nil {
		return err
	}
	return nil
}

func statSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}
