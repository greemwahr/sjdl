// Package downloader provides parallel segment downloading with retry and progress.
package downloader

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shadowsyntax/sjdl/internal/manifest"
	"github.com/shadowsyntax/sjdl/internal/processor"
	"github.com/shadowsyntax/sjdl/internal/progress"
)

// Options configures the download behavior.
type Options struct {
	Parallel   int               // worker count (default: 5)
	Headers    map[string]string // custom HTTP headers
	NoProgress bool              // disable all progress output
	NonTTY     bool              // use line-by-line output instead of animated bar
	MaxRetries int               // per-segment retry limit (default: 3)
}

// Result reports the outcome of a download operation.
type Result struct {
	SuccessCount   int   // segments successfully downloaded
	FailCount      int   // segments that permanently failed
	TotalBytes     int64 // total bytes downloaded
	FailedSegments []int // 0-based indices of failed segments
}

// job represents a single segment download task.
type job struct {
	index   int
	segment manifest.Segment
}

// Download fetches all segments in parallel and writes them to segDir
// as segment_0001.ts, segment_0002.ts, etc.
// Never returns error for individual segment failures -- those are reported in Result.
// Returns error only for unrecoverable issues.
func Download(segments []manifest.Segment, segDir string, opts Options) (*Result, error) {
	if opts.Parallel <= 0 {
		opts.Parallel = 5
	}
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = 3
	}

	total := len(segments)
	if total == 0 {
		return &Result{}, nil
	}

	// Set up progress bar
	var bar *progress.Bar
	if !opts.NoProgress {
		bar = progress.NewBar(total, 40, os.Stderr, opts.NonTTY)
	}

	var totalBytes atomic.Int64
	var completed atomic.Int32
	var failedMu sync.Mutex
	var failedSegments []int

	// Create jobs channel
	jobs := make(chan job, total)
	for i, seg := range segments {
		jobs <- job{index: i, segment: seg}
	}
	close(jobs)

	// Launch workers
	var wg sync.WaitGroup
	for w := 0; w < opts.Parallel; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each worker gets its own HTTP client
			client := &http.Client{
				Timeout: 60 * time.Second,
			}

			for j := range jobs {
				ok, n := downloadSegment(client, j, segDir, opts)
				if ok {
					totalBytes.Add(n)
				} else {
					failedMu.Lock()
					failedSegments = append(failedSegments, j.index)
					failedMu.Unlock()
				}

				count := int(completed.Add(1))
				if bar != nil {
					bar.Update(count, totalBytes.Load())
				}
			}
		}()
	}

	wg.Wait()

	if bar != nil {
		bar.Finish()
	}

	// Sort failed segments for deterministic output
	sort.Ints(failedSegments)

	return &Result{
		SuccessCount:   total - len(failedSegments),
		FailCount:      len(failedSegments),
		TotalBytes:     totalBytes.Load(),
		FailedSegments: failedSegments,
	}, nil
}

// downloadSegment downloads a single segment with retries.
// Returns (success, bytesWritten).
func downloadSegment(client *http.Client, j job, segDir string, opts Options) (bool, int64) {
	backoffs := []time.Duration{0, 1 * time.Second, 2 * time.Second}

	for attempt := 0; attempt < opts.MaxRetries; attempt++ {
		if attempt < len(backoffs) && backoffs[attempt] > 0 {
			time.Sleep(backoffs[attempt])
		}

		n, err := tryDownload(client, j, segDir, opts)
		if err == nil {
			return true, n
		}
	}

	return false, 0
}

// tryDownload performs a single download attempt for a segment.
func tryDownload(client *http.Client, j job, segDir string, opts Options) (int64, error) {
	req, err := http.NewRequest(http.MethodGet, j.segment.URL, nil)
	if err != nil {
		return 0, err
	}

	for k, v := range opts.Headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// Drain body to allow connection reuse
		io.Copy(io.Discard, resp.Body)
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	outPath := filepath.Join(segDir, processor.SegmentFilename(j.index))
	f, err := os.Create(outPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	n, err := io.Copy(f, resp.Body)
	if err != nil {
		os.Remove(outPath)
		return 0, err
	}

	return n, nil
}

// SegmentFilename delegates to processor.SegmentFilename for backward compatibility.
func SegmentFilename(index int) string {
	return processor.SegmentFilename(index)
}
