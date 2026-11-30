package cli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/sheet"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/term"
)

func cmdSheet(args []string, style term.Style) int {
	fs := newFlagSet("sheet")
	var (
		configPath string
		output     string
		interval   float64
		columns    int
		rows       int
		width      int
		force      bool
		dryRun     bool
		asJSON     bool
	)
	fs.StringVar(&configPath, "config", "", "")
	fs.StringVar(&output, "out", "", "")
	fs.StringVar(&output, "output", "", "")
	fs.Float64Var(&interval, "interval", 0, "")
	fs.IntVar(&columns, "columns", 4, "")
	fs.IntVar(&rows, "rows", 4, "")
	fs.IntVar(&width, "width", 320, "")
	fs.BoolVar(&force, "force", false, "")
	fs.BoolVar(&dryRun, "dry-run", false, "")
	fs.BoolVar(&asJSON, "json", false, "")
	if code, ok := parseFlags(fs, args, sheetUsage, style); !ok {
		return code
	}
	if fs.NArg() != 1 || output == "" {
		fmt.Fprintf(os.Stderr, "%s sheet needs one input and --out FILE\n\n%s", style.Red("error:"), sheetUsage)
		return 2
	}
	cfg, _, err := loadConfig(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", style.Red("error:"), err)
		return 2
	}
	tool, err := ffmpeg.Locate(cfg.FFmpegPath, cfg.FFprobePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", style.Red("error:"), err)
		return 3
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	info, err := mediainfo.ProbeAny(ctx, tool.FFprobe, fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", style.Red("error:"), err)
		return 1
	}
	opts := sheet.Options{Input: fs.Arg(0), Output: output, Interval: time.Duration(interval * float64(time.Second)), Columns: columns, Rows: rows, Width: width, Force: force}
	plan, err := sheet.BuildPlan(opts, info.DurationMs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", style.Red("error:"), err)
		return 2
	}
	if dryRun {
		if asJSON {
			writeJSON(map[string]any{"command": plan.Command, "intervalSeconds": plan.Interval.Seconds(), "output": output})
			return 0
		}
		fmt.Println(plan.Command)
		return 0
	}
	path, err := sheet.Run(ctx, tool, opts, info.DurationMs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", style.Red("error:"), err)
		return 1
	}
	if asJSON {
		writeJSON(map[string]any{"output": path, "intervalSeconds": plan.Interval.Seconds(), "command": plan.Command})
		return 0
	}
	fmt.Printf("%s %s\n", style.Green("✓"), path)
	return 0
}
