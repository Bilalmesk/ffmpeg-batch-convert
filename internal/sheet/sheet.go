// Package sheet builds one contact-sheet image from a media file.
package sheet

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/fsutil"
)

// Options configures a contact sheet.
type Options struct {
	Input    string
	Output   string
	Interval time.Duration
	Columns  int
	Rows     int
	Width    int
	Force    bool
}

// Plan is the deterministic FFmpeg invocation.
type Plan struct {
	Args     []string
	Command  string
	Interval time.Duration
}

// BuildPlan validates options and computes the sampling interval. An interval
// of 0 spans the whole file; a positive interval samples only the first
// columns*rows samples.
func BuildPlan(opts Options, durationMs int64) (Plan, error) {
	if strings.TrimSpace(opts.Input) == "" {
		return Plan{}, errors.New("input is required")
	}
	if strings.TrimSpace(opts.Output) == "" {
		return Plan{}, errors.New("output is required")
	}
	opts.Columns = defaultInt(opts.Columns, 4)
	opts.Rows = defaultInt(opts.Rows, 4)
	opts.Width = defaultInt(opts.Width, 320)
	if opts.Columns < 1 || opts.Columns > 12 || opts.Rows < 1 || opts.Rows > 12 {
		return Plan{}, errors.New("columns and rows must be between 1 and 12")
	}
	if opts.Width < 80 || opts.Width > 4096 {
		return Plan{}, errors.New("width must be between 80 and 4096")
	}
	interval := opts.Interval
	if interval <= 0 {
		if durationMs > 0 {
			interval = time.Duration(durationMs) * time.Millisecond / time.Duration(opts.Columns*opts.Rows)
		}
		if interval < time.Second {
			interval = time.Second
		}
	}
	seconds := interval.Seconds()
	if seconds <= 0 {
		seconds = 1
	}
	filter := fmt.Sprintf("fps=1/%.3f,scale=%d:-2,tile=%dx%d", seconds, opts.Width, opts.Columns, opts.Rows)
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-i", opts.Input, "-vf", filter, "-frames:v", "1"}
	if opts.Force {
		args = append(args, "-y")
	}
	args = append(args, opts.Output)
	return Plan{Args: args, Command: ffmpeg.CommandString("ffmpeg", args), Interval: interval}, nil
}

// Run renders the sheet, writes it through a temporary file and commits it
// with fsutil.Replace.
func Run(ctx context.Context, tool ffmpeg.Tool, opts Options, durationMs int64) (string, error) {
	if !opts.Force {
		if _, err := os.Stat(opts.Output); err == nil {
			return "", fmt.Errorf("%s already exists (use --force)", opts.Output)
		}
	}
	ext := filepath.Ext(opts.Output)
	base := strings.TrimSuffix(filepath.Base(opts.Output), ext)
	temp := filepath.Join(filepath.Dir(opts.Output), fmt.Sprintf(".%s.ffbatch-sheet.part%s", base, ext))
	_ = os.Remove(temp)
	runOpts := opts
	runOpts.Output = temp
	plan, err := BuildPlan(runOpts, durationMs)
	if err != nil {
		return "", err
	}
	if _, err := tool.Run(ctx, plan.Args, ffmpeg.RunOptions{}); err != nil {
		_ = os.Remove(temp)
		return "", err
	}
	if info, err := os.Stat(temp); err != nil || info.Size() == 0 {
		_ = os.Remove(temp)
		return "", errors.New("ffmpeg produced an empty contact sheet")
	}
	if err := fsutil.Replace(temp, opts.Output); err != nil {
		_ = os.Remove(temp)
		return "", err
	}
	return opts.Output, nil
}

func defaultInt(value, fallback int) int {
	if value <= 0 {
		return fallback
	}
	return value
}
