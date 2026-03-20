package cmd

import (
	"fmt"
	"os"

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
	Use:   "sjdl <url>",
	Short: "Download HLS videos from m3u8 URLs",
	Long:  "sjdl downloads HLS (HTTP Live Streaming) videos from m3u8 manifest URLs and saves them as MP4 files.",
	Args:  cobra.ExactArgs(1),
	RunE:  run,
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
	url := args[0]
	fmt.Printf("URL: %s\n", url)
	return nil
}
