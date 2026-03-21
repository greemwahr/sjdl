package cmd

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/shadowsyntax/sjdl/internal/downloader"
	"github.com/shadowsyntax/sjdl/internal/manifest"
	"github.com/shadowsyntax/sjdl/internal/merger"
	"github.com/shadowsyntax/sjdl/internal/processor"
	"github.com/shadowsyntax/sjdl/internal/progress"
	"github.com/spf13/cobra"
)

var (
	output     string
	dir        string
	parallel   int
	quality    string
	list       bool
	headers    []string
	raw        bool
	noProgress bool
	verbose    bool
)

var rootCmd = &cobra.Command{
	Use:     "sjdl <url>",
	Short:   "Download HLS videos from m3u8 URLs",
	Long:    "sjdl downloads HLS (HTTP Live Streaming) videos from m3u8 manifest URLs and saves them as MP4 files.",
	Version: "0.1.0",
	Args:    cobra.ExactArgs(1),
	RunE:    run,
}

func init() {
	rootCmd.Flags().StringVarP(&output, "output", "o", "", "Output file path (default: derived from URL)")
	rootCmd.Flags().StringVarP(&dir, "dir", "d", ".", "Output directory")
	rootCmd.Flags().IntVarP(&parallel, "parallel", "p", 5, "Number of parallel downloads")
	rootCmd.Flags().StringVarP(&quality, "quality", "q", "best", `Quality selection: "best", "worst", "720p", "1080p", or index`)
	rootCmd.Flags().BoolVarP(&list, "list", "l", false, "List available qualities and exit")
	rootCmd.Flags().StringArrayVarP(&headers, "header", "H", nil, "Custom HTTP header (repeatable, format: Key:Value)")
	rootCmd.Flags().BoolVar(&raw, "raw", false, "Output concatenated .ts file, skip ffmpeg")
	rootCmd.Flags().BoolVar(&noProgress, "no-progress", false, "Disable progress bar")
	rootCmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "Show detailed progress")
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func run(cmd *cobra.Command, args []string) error {
	manifestURL := args[0]

	// 1. Check dependencies (skip if --raw)
	if !raw {
		if err := merger.CheckDependencies(); err != nil {
			return err
		}
	}

	// 2. Parse custom headers
	hdrs := parseHeaders(headers)

	// 3. Create temp directory
	tmpDir, err := os.MkdirTemp("", "sjdl-*")
	if err != nil {
		return fmt.Errorf("creating temp directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// 4. Set up cleanup on interrupt
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		fmt.Fprintf(os.Stderr, "\n==> Interrupted, cleaning up...\n")
		os.RemoveAll(tmpDir)
		os.Exit(1)
	}()
	defer signal.Stop(sigCh)

	// 5. Download manifest
	fmt.Fprintf(os.Stderr, "==> Downloading manifest...\n")
	content, err := fetchURL(manifestURL, hdrs)
	if err != nil {
		return fmt.Errorf("downloading manifest: %w", err)
	}

	// 6. Parse manifest
	playlist, err := manifest.Parse(content, manifestURL)
	if err != nil {
		return fmt.Errorf("parsing manifest: %w", err)
	}

	// 7. Handle master playlist
	var totalDuration float64
	segments := playlist.Segments
	totalDuration = playlist.TotalDuration

	if playlist.IsMaster {
		fmt.Fprintf(os.Stderr, "    Master playlist: %d quality levels found\n", len(playlist.Streams))

		if list {
			for i, s := range playlist.Streams {
				bw := float64(s.Bandwidth) / 1_000_000
				fmt.Printf("  [%d] %s @ %.1f Mbps\n", i, s.Resolution, bw)
			}
			return nil
		}

		selected, err := manifest.SelectQuality(playlist.Streams, quality)
		if err != nil {
			return fmt.Errorf("selecting quality: %w", err)
		}
		bw := float64(selected.Bandwidth) / 1_000_000
		fmt.Fprintf(os.Stderr, "    Selected: %s @ %.1f Mbps\n", selected.Resolution, bw)

		// Fetch and parse the media playlist
		mediaContent, err := fetchURL(selected.URL, hdrs)
		if err != nil {
			return fmt.Errorf("downloading media playlist: %w", err)
		}
		mediaPlaylist, err := manifest.Parse(mediaContent, selected.URL)
		if err != nil {
			return fmt.Errorf("parsing media playlist: %w", err)
		}
		segments = mediaPlaylist.Segments
		totalDuration = mediaPlaylist.TotalDuration
	} else if list {
		// 8. Handle --list on media playlist
		fmt.Fprintf(os.Stderr, "    No quality selection available (media playlist)\n")
		return nil
	}

	// 9. Print expected duration
	if totalDuration > 0 {
		fmt.Fprintf(os.Stderr, "    Expected duration: %s\n", progress.FormatDuration(totalDuration))
	}

	// 10. Download segments
	nonTTY := !isTerminal()
	fmt.Fprintf(os.Stderr, "\n==> Downloading %d segments (%d in parallel)...\n", len(segments), parallel)
	dlResult, err := downloader.Download(segments, tmpDir, downloader.Options{
		Parallel:   parallel,
		Headers:    hdrs,
		NoProgress: noProgress,
		NonTTY:     nonTTY,
	})
	if err != nil {
		return fmt.Errorf("downloading segments: %w", err)
	}

	if dlResult.SuccessCount == 0 {
		return fmt.Errorf("all %d segments failed to download", dlResult.FailCount)
	}
	if dlResult.FailCount > 0 {
		fmt.Fprintf(os.Stderr, "    Warning: %d/%d segments failed\n", dlResult.FailCount, dlResult.FailCount+dlResult.SuccessCount)
	}

	// 11. Process segments (PNG stripping + concatenation)
	tsPath := filepath.Join(tmpDir, "combined.ts")
	fmt.Fprintf(os.Stderr, "\n==> Processing segments...\n")
	procResult, err := processor.ProcessSegments(tmpDir, len(segments), parallel, tsPath)
	if err != nil {
		return fmt.Errorf("processing segments: %w", err)
	}
	if procResult.PNGDetected {
		fmt.Fprintf(os.Stderr, "    PNG wrapper detected (stripped %d segments)\n", procResult.StrippedCount)
	}

	// 12. Determine output path
	outputPath := output
	if outputPath == "" {
		outputPath = merger.DeriveFilename(manifestURL, raw)
	}
	outputPath = filepath.Join(dir, outputPath)

	// 13. Output
	if raw {
		// Move .ts file to output
		fmt.Fprintf(os.Stderr, "\n==> Moving raw .ts file...\n")
		if err := os.Rename(tsPath, outputPath); err != nil {
			// Fallback to file copy (cross-filesystem)
			if err := copyFile(tsPath, outputPath); err != nil {
				return fmt.Errorf("copying output file: %w", err)
			}
		}
	} else {
		fmt.Fprintf(os.Stderr, "\n==> Converting to MP4...\n")
		if err := merger.Remux(tsPath, outputPath, totalDuration, verbose); err != nil {
			return fmt.Errorf("remuxing: %w", err)
		}
	}

	// 14. Print summary
	fmt.Fprintf(os.Stderr, "\n==> Done!\n")
	fi, err := os.Stat(outputPath)
	if err == nil {
		fmt.Fprintf(os.Stderr, "    File: %s\n", outputPath)
		fmt.Fprintf(os.Stderr, "    Size: %s\n", progress.FormatBytes(fi.Size()))
	}

	if !raw {
		if dur, err := merger.ProbeDuration(outputPath); err == nil {
			fmt.Fprintf(os.Stderr, "    Duration: %s\n", progress.FormatDuration(dur))
		}
	} else if totalDuration > 0 {
		fmt.Fprintf(os.Stderr, "    Duration: %s\n", progress.FormatDuration(totalDuration))
	}

	return nil
}

// parseHeaders converts ["Key:Value", ...] to map[string]string.
func parseHeaders(raw []string) map[string]string {
	hdrs := make(map[string]string)
	for _, h := range raw {
		if idx := strings.Index(h, ":"); idx > 0 {
			key := strings.TrimSpace(h[:idx])
			val := strings.TrimSpace(h[idx+1:])
			hdrs[key] = val
		} else {
			fmt.Fprintf(os.Stderr, "Warning: ignoring malformed header (missing ':'): %s\n", h)
		}
	}
	return hdrs
}

// fetchURL does HTTP GET with custom headers, returns body as string.
func fetchURL(rawURL string, headers map[string]string) (string, error) {
	client := &http.Client{Timeout: 30 * time.Second}

	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d for %s", resp.StatusCode, rawURL)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// copyFile copies src to dst (fallback when os.Rename fails across filesystems).
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

// isTerminal checks if stderr is a TTY.
func isTerminal() bool {
	fi, err := os.Stderr.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
