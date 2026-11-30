package cli

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/analysis"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/ffmpeg"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/mediainfo"
	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/term"
)

func cmdAnalyze(args []string, style term.Style) int {
	fs := newFlagSet("analyze")
	var (
		configPath string
		asJSON     bool
	)
	fs.StringVar(&configPath, "config", "", "")
	fs.BoolVar(&asJSON, "json", false, "")
	if code, ok := parseFlags(fs, args, analyzeUsage, style); !ok {
		return code
	}
	if fs.NArg() == 0 {
		fmt.Fprintf(os.Stderr, "%s analyze needs at least one file\n\n%s", style.Red("error:"), analyzeUsage)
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
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute*time.Duration(len(fs.Args())))
	defer cancel()
	reports := make([]analysis.Report, 0, len(fs.Args()))
	for _, path := range fs.Args() {
		info, err := mediainfo.ProbeAny(ctx, tool.FFprobe, path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s %s: %v\n", style.Red("error:"), path, err)
			return 1
		}
		reports = append(reports, analysis.Analyze(info))
	}
	if asJSON {
		writeJSON(reports)
		return 0
	}
	for i, report := range reports {
		if i > 0 {
			fmt.Println()
		}
		printAnalysis(report, style)
	}
	return 0
}

func printAnalysis(report analysis.Report, style term.Style) {
	info := report.Info
	fmt.Printf("%s %s\n", style.Bold("File"), info.Path)
	writer := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintf(writer, "  Container:\t%s\n", info.Format)
	fmt.Fprintf(writer, "  Duration:\t%.1fs\n", float64(info.DurationMs)/1000)
	fmt.Fprintf(writer, "  Size:\t%d bytes\n", info.SizeBytes)
	fmt.Fprintf(writer, "  Bitrate:\t%d bps\n", info.Bitrate)
	if video := info.Video; video != nil {
		hdr := ""
		if info.HDR {
			hdr = " · " + info.HDRFormat
		}
		fmt.Fprintf(writer, "  Video:\t%s %s (%s, %d-bit%s) %dx%d @ %.3f fps\n",
			video.Codec, video.Profile, video.PixFmt, video.BitDepth, hdr, video.Width, video.Height, video.FPS)
		if video.ColorTransfer != "" || video.ColorPrimaries != "" {
			fmt.Fprintf(writer, "  Colour:\t%s / %s / %s\n", video.ColorTransfer, video.ColorPrimaries, video.ColorSpace)
		}
		if video.Rotation != 0 {
			fmt.Fprintf(writer, "  Rotation:\t%d°\n", video.Rotation)
		}
		if video.FieldOrder != "" {
			fmt.Fprintf(writer, "  Field order:\t%s\n", video.FieldOrder)
		}
		if video.IsVFR {
			fmt.Fprintf(writer, "  Frame rate:\tvariable\n")
		}
	}
	if len(info.Audios) > 0 {
		fmt.Fprintf(writer, "  Audio:\t%d track(s)\n", len(info.Audios))
		for _, audio := range info.Audios {
			fmt.Fprintf(writer, "    %d:\t%s %s, %d ch, %d Hz, %s\n", audio.Index, audio.Codec, audio.ChannelLayout, audio.Channels, audio.SampleRate, audio.Language)
		}
	}
	if len(info.Subtitles) > 0 {
		fmt.Fprintf(writer, "  Subtitles:\t%d track(s)\n", len(info.Subtitles))
		for _, subtitle := range info.Subtitles {
			fmt.Fprintf(writer, "    %d:\t%s, %s\n", subtitle.Index, subtitle.Codec, subtitle.Language)
		}
	}
	fmt.Fprintf(writer, "  Chapters:\t%d\n", info.Chapters)
	fmt.Fprintf(writer, "  Attachments:\t%d\n", info.Attachments)
	_ = writer.Flush()
	if len(report.Warnings) > 0 {
		fmt.Printf("  %s\n", style.Yellow("Warnings"))
		for _, warning := range report.Warnings {
			fmt.Printf("    - %s\n", warning)
		}
	}
	if len(report.Recommendations) > 0 {
		fmt.Printf("  %s\n", style.Cyan("Recommendations"))
		for _, recommendation := range report.Recommendations {
			fmt.Printf("    - %s\n", recommendation)
		}
	}
}
