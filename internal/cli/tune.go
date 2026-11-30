package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/config"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/quality"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/term"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/tune"
)

type tuneOptions struct {
	convertOptions
	metric        string
	target        float64
	samples       int
	sampleSeconds float64
	minCRF        int
	maxCRF        int
	threads       int
	searchOnly    bool
	keepSamples   bool
}

func cmdTune(args []string, style term.Style) int {
	opts := &tuneOptions{}
	fs := newFlagSet("tune")
	registerConvertFlags(fs, &opts.convertOptions)
	fs.StringVar(&opts.metric, "metric", "vmaf", "")
	fs.Float64Var(&opts.target, "min", 0, "")
	fs.IntVar(&opts.samples, "samples", 3, "")
	fs.Float64Var(&opts.sampleSeconds, "sample-seconds", 8, "")
	fs.IntVar(&opts.minCRF, "min-crf", 0, "")
	fs.IntVar(&opts.maxCRF, "max-crf", 0, "")
	fs.IntVar(&opts.threads, "threads", 0, "")
	fs.BoolVar(&opts.searchOnly, "search-only", false, "")
	fs.BoolVar(&opts.keepSamples, "keep-samples", false, "")
	if code, ok := parseFlags(fs, args, tuneUsage, style); !ok {
		return code
	}
	if fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "%s tune needs one input file\n\n%s", style.Red("error:"), tuneUsage)
		return 2
	}
	input := fs.Arg(0)
	seen := visited(fs)
	if seen["crf"] {
		fmt.Fprintf(os.Stderr, "%s --crf is chosen by the search and will be ignored\n", style.Yellow("note:"))
	}
	cfg, configPath, err := resolveConvertOptions(fs, &opts.convertOptions)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", style.Red("error:"), err)
		return 2
	}
	if seen["mode"] && cfg.Mode != config.ModeEncode {
		fmt.Fprintf(os.Stderr, "%s tune always uses encode mode\n", style.Red("error:"))
		return 2
	}
	cfg.Mode = config.ModeEncode
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", style.Red("error:"), err)
		return 2
	}
	metric := quality.Metric(strings.ToLower(strings.TrimSpace(opts.metric)))
	switch metric {
	case quality.MetricVMAF, quality.MetricSSIM, quality.MetricPSNR:
	default:
		fmt.Fprintf(os.Stderr, "%s metric must be vmaf, ssim or psnr\n", style.Red("error:"))
		return 2
	}
	tool, err := ffmpeg.Locate(cfg.FFmpegPath, cfg.FFprobePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", style.Red("error:"), err)
		return 3
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	encoders, _ := tool.Encoders(ctx)
	usable := ffmpeg.ProbeUsable(ctx, tool, encoders)
	searchOpts := tune.Options{
		Input: input, Config: cfg, Metric: metric, Target: opts.target,
		Samples: opts.samples, SampleSeconds: opts.sampleSeconds,
		MinCRF: opts.minCRF, MaxCRF: opts.maxCRF, Threads: opts.threads,
		KeepSamples: opts.keepSamples, Tool: tool, Encoders: encoders, Usable: usable,
		OnEvent: func(event tune.Event) {
			if opts.json || opts.quiet {
				return
			}
			switch event.Kind {
			case "score":
				fmt.Printf("  crf %-3d score %.3f\n", event.CRF, event.Score)
			case "latch":
				fmt.Printf("  %s %s\n", style.Yellow("warning:"), event.Message)
			}
		},
	}
	report, err := tune.Search(ctx, searchOpts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", style.Red("error:"), err)
		return 1
	}
	if !opts.json && !opts.quiet {
		printTuneReport(report, style)
	}
	if opts.searchOnly {
		if opts.json {
			writeJSON(report)
		}
		return 0
	}
	if report.MeasuredEncoder == "software" {
		cfg.Encoder = "software"
	}
	cfg.CRF = report.ChosenCRF
	if opts.json {
		quiet := opts.convertOptions
		quiet.json = false
		quiet.quiet = true
		quiet.silent = true
		code, final := runBatchWithResult(cfg, configPath, []string{input}, &quiet, style)
		writeJSON(map[string]any{"tune": report, "run": final})
		return code
	}
	return runBatch(cfg, configPath, []string{input}, &opts.convertOptions, style)
}

func printTuneReport(report *tune.Report, style term.Style) {
	encoder := report.MeasuredEncoder
	if encoder == "" {
		encoder = "software"
	}
	fmt.Printf("\n  %s %s · target %.2f · chosen CRF %d · %s · est. %s\n",
		style.Dim("tune"), report.Metric, report.Target, report.ChosenCRF, encoder, humanTuneBytes(report.EstimatedBytes))
	if report.WorkDir != "" {
		fmt.Printf("  %s %s\n", style.Dim("samples"), report.WorkDir)
	}
	fmt.Println()
}

func humanTuneBytes(bytes int64) string {
	if bytes <= 0 {
		return "unknown"
	}
	return fmt.Sprintf("%.1f MiB", float64(bytes)/(1024*1024))
}
