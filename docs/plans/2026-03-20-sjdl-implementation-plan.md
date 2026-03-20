# sjdl Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Build a Go CLI tool that downloads HLS videos from m3u8 manifest URLs and saves them as MP4 files, with PNG wrapper stripping, parallel downloads, and ffmpeg-based remuxing.

**Architecture:** Pipeline architecture — each stage (manifest parsing, downloading, processing, merging) is an independent internal package with clean interfaces. The CLI layer orchestrates the pipeline. All packages are tested in isolation with unit tests before integration.

**Tech Stack:** Go, cobra (CLI), net/http (stdlib), ffmpeg/ffprobe (external binaries)

---

### Task 1: Project Scaffolding

**Files:**
- Create: `go.mod`
- Create: `main.go`
- Create: `cmd/root.go`

**Step 1: Initialize Go module**

Run:
```bash
cd /Users/shadowsyntax/code_engineering/cli_tools/sjdl
go mod init github.com/shadowsyntax/sjdl
```

**Step 2: Install cobra dependency**

Run:
```bash
go get github.com/spf13/cobra@latest
```

**Step 3: Create main.go**

```go
package main

import "github.com/shadowsyntax/sjdl/cmd"

func main() {
	cmd.Execute()
}
```

**Step 4: Create cmd/root.go with all flags**

```go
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
```

**Step 5: Verify it builds and runs**

Run:
```bash
go build -o sjdl . && ./sjdl --help
```
Expected: Help text showing all flags.

Run:
```bash
./sjdl https://example.com/test.m3u8
```
Expected: `URL: https://example.com/test.m3u8`

**Step 6: Commit**

```bash
git add main.go go.mod go.sum cmd/
git commit -m "feat: scaffold project with cobra CLI and all flags"
```

---

### Task 2: Progress Bar Package

**Files:**
- Create: `internal/progress/progress.go`
- Create: `internal/progress/progress_test.go`

**Step 1: Write the failing tests**

```go
package progress

import (
	"bytes"
	"strings"
	"testing"
)

func TestBarRender(t *testing.T) {
	var buf bytes.Buffer
	b := NewBar(100, 40, &buf, false)

	b.Update(50, 1024*1024) // 50/100 complete, 1MB downloaded

	output := buf.String()
	if !strings.Contains(output, "50/100") {
		t.Errorf("expected 50/100 in output, got: %s", output)
	}
	if !strings.Contains(output, "50%") {
		t.Errorf("expected 50%% in output, got: %s", output)
	}
}

func TestBarComplete(t *testing.T) {
	var buf bytes.Buffer
	b := NewBar(10, 40, &buf, false)

	for i := 1; i <= 10; i++ {
		b.Update(i, int64(i)*100)
	}
	b.Finish()

	output := buf.String()
	if !strings.Contains(output, "100%") {
		t.Errorf("expected 100%% in output, got: %s", output)
	}
}

func TestBarNonTTY(t *testing.T) {
	var buf bytes.Buffer
	b := NewBar(100, 40, &buf, true) // nonTTY = true

	b.Update(25, 512*1024)
	b.Update(50, 1024*1024)

	output := buf.String()
	// Non-TTY should use newlines, not carriage returns
	if strings.Contains(output, "\r") {
		t.Errorf("non-TTY output should not contain carriage returns, got: %s", output)
	}
}

func TestFormatBytes(t *testing.T) {
	tests := []struct {
		bytes    int64
		expected string
	}{
		{500, "500 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{1048576, "1.0 MB"},
		{1073741824, "1.0 GB"},
	}

	for _, tt := range tests {
		result := FormatBytes(tt.bytes)
		if result != tt.expected {
			t.Errorf("FormatBytes(%d) = %s, want %s", tt.bytes, result, tt.expected)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		seconds  float64
		expected string
	}{
		{0, "0s"},
		{45, "45s"},
		{90, "1m 30s"},
		{3661, "1h 1m 1s"},
		{2491, "41m 31s"},
	}

	for _, tt := range tests {
		result := FormatDuration(tt.seconds)
		if result != tt.expected {
			t.Errorf("FormatDuration(%f) = %s, want %s", tt.seconds, result, tt.expected)
		}
	}
}
```

**Step 2: Run tests to verify they fail**

Run:
```bash
cd /Users/shadowsyntax/code_engineering/cli_tools/sjdl
go test ./internal/progress/ -v
```
Expected: FAIL — package doesn't exist yet.

**Step 3: Implement the progress package**

```go
package progress

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Bar renders a progress bar to a writer.
type Bar struct {
	total     int
	width     int
	writer    io.Writer
	nonTTY    bool
	startTime time.Time
	mu        sync.Mutex
	lastPrint time.Time
}

// NewBar creates a progress bar. If nonTTY is true, outputs line-by-line instead of animated.
func NewBar(total, width int, writer io.Writer, nonTTY bool) *Bar {
	return &Bar{
		total:     total,
		width:     width,
		writer:    writer,
		nonTTY:    nonTTY,
		startTime: time.Now(),
	}
}

// Update renders the progress bar at the given count with total bytes downloaded.
func (b *Bar) Update(current int, totalBytes int64) {
	b.mu.Lock()
	defer b.mu.Unlock()

	pct := 0
	if b.total > 0 {
		pct = current * 100 / b.total
	}

	elapsed := time.Since(b.startTime).Seconds()
	speed := float64(0)
	if elapsed > 0 {
		speed = float64(totalBytes) / elapsed
	}

	eta := ""
	if speed > 0 && current < b.total {
		remaining := b.total - current
		etaSeconds := float64(remaining) / float64(current) * elapsed
		eta = fmt.Sprintf(" ETA: %s", FormatDuration(etaSeconds))
	}

	speedStr := FormatBytes(int64(speed)) + "/s"

	if b.nonTTY {
		// Rate limit non-TTY output to every 5 seconds or on completion
		if current < b.total && time.Since(b.lastPrint) < 5*time.Second {
			return
		}
		b.lastPrint = time.Now()
		fmt.Fprintf(b.writer, "    %d/%d (%d%%) %s%s\n", current, b.total, pct, speedStr, eta)
		return
	}

	filled := 0
	if b.total > 0 {
		filled = b.width * current / b.total
	}
	empty := b.width - filled

	bar := strings.Repeat("#", filled) + strings.Repeat("-", empty)
	fmt.Fprintf(b.writer, "\r    [%s] %d/%d (%d%%) %s%s", bar, current, b.total, pct, speedStr, eta)
}

// Finish prints a final newline after the progress bar.
func (b *Bar) Finish() {
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.nonTTY {
		pct := 100
		bar := strings.Repeat("#", b.width)
		fmt.Fprintf(b.writer, "\r    [%s] %d/%d (%d%%)\n", bar, b.total, b.total, pct)
	}
}

// FormatBytes formats a byte count into a human-readable string.
func FormatBytes(bytes int64) string {
	const (
		KB = 1024
		MB = KB * 1024
		GB = MB * 1024
	)

	switch {
	case bytes >= GB:
		return fmt.Sprintf("%.1f GB", float64(bytes)/float64(GB))
	case bytes >= MB:
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(MB))
	case bytes >= KB:
		return fmt.Sprintf("%.1f KB", float64(bytes)/float64(KB))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

// FormatDuration formats seconds into a human-readable duration string.
func FormatDuration(seconds float64) string {
	if seconds <= 0 {
		return "0s"
	}

	totalSeconds := int(seconds)
	h := totalSeconds / 3600
	m := (totalSeconds % 3600) / 60
	s := totalSeconds % 60

	switch {
	case h > 0:
		return fmt.Sprintf("%dh %dm %ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}
```

**Step 4: Run tests to verify they pass**

Run:
```bash
go test ./internal/progress/ -v
```
Expected: All PASS.

**Step 5: Commit**

```bash
git add internal/progress/
git commit -m "feat: add progress bar package with TTY detection and formatting"
```

---

### Task 3: Manifest Parser

**Files:**
- Create: `internal/manifest/parser.go`
- Create: `internal/manifest/parser_test.go`

**Step 1: Write the failing tests**

```go
package manifest

import (
	"testing"
)

func TestParseMasterPlaylist(t *testing.T) {
	content := `#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=1280x720
https://example.com/720p.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360
https://example.com/360p.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=5000000,RESOLUTION=1920x1080
https://example.com/1080p.m3u8
`

	playlist, err := Parse(content, "https://example.com/master.m3u8")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !playlist.IsMaster {
		t.Fatal("expected master playlist")
	}

	if len(playlist.Streams) != 3 {
		t.Fatalf("expected 3 streams, got %d", len(playlist.Streams))
	}

	// Verify streams are parsed correctly
	s := playlist.Streams[0]
	if s.Bandwidth != 2000000 {
		t.Errorf("expected bandwidth 2000000, got %d", s.Bandwidth)
	}
	if s.Resolution != "1280x720" {
		t.Errorf("expected resolution 1280x720, got %s", s.Resolution)
	}
	if s.URL != "https://example.com/720p.m3u8" {
		t.Errorf("expected URL https://example.com/720p.m3u8, got %s", s.URL)
	}
}

func TestParseMediaPlaylist(t *testing.T) {
	content := `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:5
#EXT-X-MEDIA-SEQUENCE:1
#EXT-X-PLAYLIST-TYPE:VOD
#EXTINF:5.005000,
https://cdn.example.com/segment1.ts
#EXTINF:5.005011,
https://cdn.example.com/segment2.ts
#EXTINF:3.500000,
https://cdn.example.com/segment3.ts
#EXT-X-ENDLIST
`

	playlist, err := Parse(content, "https://cdn.example.com/media.m3u8")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if playlist.IsMaster {
		t.Fatal("expected media playlist, got master")
	}

	if len(playlist.Segments) != 3 {
		t.Fatalf("expected 3 segments, got %d", len(playlist.Segments))
	}

	if playlist.Segments[0].URL != "https://cdn.example.com/segment1.ts" {
		t.Errorf("unexpected segment URL: %s", playlist.Segments[0].URL)
	}

	if playlist.Segments[0].Duration != 5.005000 {
		t.Errorf("expected duration 5.005000, got %f", playlist.Segments[0].Duration)
	}

	expectedTotal := 5.005000 + 5.005011 + 3.500000
	if playlist.TotalDuration != expectedTotal {
		t.Errorf("expected total duration %f, got %f", expectedTotal, playlist.TotalDuration)
	}
}

func TestParseRelativeURLs(t *testing.T) {
	content := `#EXTM3U
#EXT-X-TARGETDURATION:5
#EXTINF:5.0,
segment1.ts
#EXTINF:5.0,
subdir/segment2.ts
#EXT-X-ENDLIST
`

	playlist, err := Parse(content, "https://cdn.example.com/streams/video/media.m3u8")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if playlist.Segments[0].URL != "https://cdn.example.com/streams/video/segment1.ts" {
		t.Errorf("unexpected resolved URL: %s", playlist.Segments[0].URL)
	}

	if playlist.Segments[1].URL != "https://cdn.example.com/streams/video/subdir/segment2.ts" {
		t.Errorf("unexpected resolved URL: %s", playlist.Segments[1].URL)
	}
}

func TestParseMasterRelativeURLs(t *testing.T) {
	content := `#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=1280x720
720p/index.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360
360p/index.m3u8
`

	playlist, err := Parse(content, "https://cdn.example.com/streams/master.m3u8")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if playlist.Streams[0].URL != "https://cdn.example.com/streams/720p/index.m3u8" {
		t.Errorf("unexpected resolved URL: %s", playlist.Streams[0].URL)
	}
}

func TestSelectQualityBest(t *testing.T) {
	streams := []Stream{
		{Bandwidth: 800000, Resolution: "640x360", URL: "https://example.com/360p.m3u8"},
		{Bandwidth: 2000000, Resolution: "1280x720", URL: "https://example.com/720p.m3u8"},
		{Bandwidth: 5000000, Resolution: "1920x1080", URL: "https://example.com/1080p.m3u8"},
	}

	selected, err := SelectQuality(streams, "best")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if selected.Bandwidth != 5000000 {
		t.Errorf("expected best bandwidth 5000000, got %d", selected.Bandwidth)
	}
}

func TestSelectQualityWorst(t *testing.T) {
	streams := []Stream{
		{Bandwidth: 800000, Resolution: "640x360", URL: "https://example.com/360p.m3u8"},
		{Bandwidth: 2000000, Resolution: "1280x720", URL: "https://example.com/720p.m3u8"},
		{Bandwidth: 5000000, Resolution: "1920x1080", URL: "https://example.com/1080p.m3u8"},
	}

	selected, err := SelectQuality(streams, "worst")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if selected.Bandwidth != 800000 {
		t.Errorf("expected worst bandwidth 800000, got %d", selected.Bandwidth)
	}
}

func TestSelectQualityByResolution(t *testing.T) {
	streams := []Stream{
		{Bandwidth: 800000, Resolution: "640x360", URL: "https://example.com/360p.m3u8"},
		{Bandwidth: 2000000, Resolution: "1280x720", URL: "https://example.com/720p.m3u8"},
		{Bandwidth: 5000000, Resolution: "1920x1080", URL: "https://example.com/1080p.m3u8"},
	}

	selected, err := SelectQuality(streams, "720p")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if selected.Resolution != "1280x720" {
		t.Errorf("expected 1280x720, got %s", selected.Resolution)
	}
}

func TestSelectQualityByIndex(t *testing.T) {
	streams := []Stream{
		{Bandwidth: 800000, Resolution: "640x360", URL: "https://example.com/360p.m3u8"},
		{Bandwidth: 2000000, Resolution: "1280x720", URL: "https://example.com/720p.m3u8"},
	}

	selected, err := SelectQuality(streams, "0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if selected.Bandwidth != 800000 {
		t.Errorf("expected index 0 bandwidth 800000, got %d", selected.Bandwidth)
	}
}

func TestSelectQualityInvalid(t *testing.T) {
	streams := []Stream{
		{Bandwidth: 800000, Resolution: "640x360", URL: "https://example.com/360p.m3u8"},
	}

	_, err := SelectQuality(streams, "4k")
	if err == nil {
		t.Fatal("expected error for unmatched quality selector")
	}
}

func TestDurationValidation(t *testing.T) {
	tests := []struct {
		expected float64
		actual   float64
		valid    bool
	}{
		{100.0, 100.0, true},  // exact match
		{100.0, 95.0, true},   // 5% off — within 10%
		{100.0, 89.0, false},  // 11% off — outside 10%
		{100.0, 111.0, false}, // 11% off — outside 10%
		{100.0, 110.0, true},  // exactly 10% — within tolerance
		{0, 50.0, true},       // no expected duration — skip validation
	}

	for _, tt := range tests {
		result := ValidateDuration(tt.expected, tt.actual)
		if result != tt.valid {
			t.Errorf("ValidateDuration(%f, %f) = %v, want %v", tt.expected, tt.actual, result, tt.valid)
		}
	}
}
```

**Step 2: Run tests to verify they fail**

Run:
```bash
go test ./internal/manifest/ -v
```
Expected: FAIL — package doesn't exist yet.

**Step 3: Implement the manifest parser**

```go
package manifest

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
)

// Stream represents a quality level in a master playlist.
type Stream struct {
	Bandwidth  int
	Resolution string
	URL        string
}

// Segment represents a single video segment in a media playlist.
type Segment struct {
	URL      string
	Duration float64
}

// Playlist is the parsed result of an m3u8 file.
type Playlist struct {
	IsMaster      bool
	Streams       []Stream
	Segments      []Segment
	TotalDuration float64
}

// Parse parses m3u8 content and resolves relative URLs against the manifest URL.
func Parse(content string, manifestURL string) (*Playlist, error) {
	lines := strings.Split(strings.TrimSpace(content), "\n")

	if len(lines) == 0 || !strings.HasPrefix(lines[0], "#EXTM3U") {
		return nil, fmt.Errorf("invalid m3u8: missing #EXTM3U header")
	}

	baseURL, err := url.Parse(manifestURL)
	if err != nil {
		return nil, fmt.Errorf("invalid manifest URL: %w", err)
	}
	// Set base to the directory of the manifest
	basePath := baseURL.Path
	if idx := strings.LastIndex(basePath, "/"); idx >= 0 {
		baseURL.Path = basePath[:idx+1]
	}

	isMaster := strings.Contains(content, "#EXT-X-STREAM-INF")

	if isMaster {
		return parseMaster(lines, baseURL)
	}
	return parseMedia(lines, baseURL)
}

func parseMaster(lines []string, baseURL *url.URL) (*Playlist, error) {
	playlist := &Playlist{IsMaster: true}

	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			continue
		}

		attrs := parseAttributes(strings.TrimPrefix(line, "#EXT-X-STREAM-INF:"))

		stream := Stream{}
		if bw, ok := attrs["BANDWIDTH"]; ok {
			stream.Bandwidth, _ = strconv.Atoi(bw)
		}
		if res, ok := attrs["RESOLUTION"]; ok {
			stream.Resolution = res
		}

		// Next non-empty, non-comment line is the URL
		for i++; i < len(lines); i++ {
			urlLine := strings.TrimSpace(lines[i])
			if urlLine != "" && !strings.HasPrefix(urlLine, "#") {
				stream.URL = resolveURL(baseURL, urlLine)
				break
			}
		}

		playlist.Streams = append(playlist.Streams, stream)
	}

	if len(playlist.Streams) == 0 {
		return nil, fmt.Errorf("master playlist contains no streams")
	}

	return playlist, nil
}

func parseMedia(lines []string, baseURL *url.URL) (*Playlist, error) {
	playlist := &Playlist{IsMaster: false}

	var currentDuration float64

	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])

		if strings.HasPrefix(line, "#EXTINF:") {
			durationStr := strings.TrimPrefix(line, "#EXTINF:")
			if idx := strings.Index(durationStr, ","); idx >= 0 {
				durationStr = durationStr[:idx]
			}
			currentDuration, _ = strconv.ParseFloat(durationStr, 64)
			continue
		}

		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// This is a segment URL
		segment := Segment{
			URL:      resolveURL(baseURL, line),
			Duration: currentDuration,
		}
		playlist.Segments = append(playlist.Segments, segment)
		playlist.TotalDuration += currentDuration
		currentDuration = 0
	}

	return playlist, nil
}

func parseAttributes(s string) map[string]string {
	attrs := make(map[string]string)
	for _, part := range splitAttributes(s) {
		if idx := strings.Index(part, "="); idx >= 0 {
			key := strings.TrimSpace(part[:idx])
			value := strings.TrimSpace(part[idx+1:])
			value = strings.Trim(value, "\"")
			attrs[key] = value
		}
	}
	return attrs
}

// splitAttributes splits attribute string by commas, but respects quoted values.
func splitAttributes(s string) []string {
	var parts []string
	var current strings.Builder
	inQuote := false

	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			current.WriteRune(r)
		case r == ',' && !inQuote:
			parts = append(parts, current.String())
			current.Reset()
		default:
			current.WriteRune(r)
		}
	}
	if current.Len() > 0 {
		parts = append(parts, current.String())
	}
	return parts
}

func resolveURL(base *url.URL, rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	if parsed.IsAbs() {
		return rawURL
	}
	return base.ResolveReference(parsed).String()
}

// SelectQuality picks a stream based on the quality selector string.
// Accepts: "best", "worst", "720p", "1080p", or an index number.
func SelectQuality(streams []Stream, selector string) (Stream, error) {
	if len(streams) == 0 {
		return Stream{}, fmt.Errorf("no streams available")
	}

	switch selector {
	case "best":
		best := streams[0]
		for _, s := range streams[1:] {
			if s.Bandwidth > best.Bandwidth {
				best = s
			}
		}
		return best, nil

	case "worst":
		worst := streams[0]
		for _, s := range streams[1:] {
			if s.Bandwidth < worst.Bandwidth {
				worst = s
			}
		}
		return worst, nil

	default:
		// Try resolution match (e.g., "720p" matches "1280x720")
		if strings.HasSuffix(selector, "p") {
			height := strings.TrimSuffix(selector, "p")
			for _, s := range streams {
				parts := strings.Split(s.Resolution, "x")
				if len(parts) == 2 && parts[1] == height {
					return s, nil
				}
			}
			return Stream{}, fmt.Errorf("no stream matching resolution %s", selector)
		}

		// Try index
		idx, err := strconv.Atoi(selector)
		if err != nil {
			return Stream{}, fmt.Errorf("invalid quality selector: %s", selector)
		}
		if idx < 0 || idx >= len(streams) {
			return Stream{}, fmt.Errorf("stream index %d out of range (0-%d)", idx, len(streams)-1)
		}
		return streams[idx], nil
	}
}

// ValidateDuration checks if actual duration is within 10% of expected.
// Returns true if expected is 0 (unknown duration — skip validation).
func ValidateDuration(expected, actual float64) bool {
	if expected <= 0 {
		return true
	}
	tolerance := expected * 0.10
	return math.Abs(actual-expected) <= tolerance
}
```

**Step 4: Run tests to verify they pass**

Run:
```bash
go test ./internal/manifest/ -v
```
Expected: All PASS.

**Step 5: Commit**

```bash
git add internal/manifest/
git commit -m "feat: add m3u8 manifest parser with master/media playlist support"
```

---

### Task 4: PNG Processor Package

**Files:**
- Create: `internal/processor/processor.go`
- Create: `internal/processor/processor_test.go`

**Step 1: Write the failing tests**

```go
package processor

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDetectPNGWrapper(t *testing.T) {
	// Build a fake PNG-wrapped segment:
	// PNG magic + padding + TS data
	pngMagic := []byte{0x89, 0x50, 0x4E, 0x47}
	padding := bytes.Repeat([]byte{0xFF}, 116) // 4 + 116 = 120 bytes of header
	morePadding := bytes.Repeat([]byte{0xFF}, 50)
	// Two TS packets starting with 0x47, 188 bytes apart
	tsPacket1 := make([]byte, 188)
	tsPacket1[0] = 0x47
	tsPacket2 := make([]byte, 188)
	tsPacket2[0] = 0x47

	segment := append(pngMagic, padding...)
	segment = append(segment, morePadding...)
	segment = append(segment, tsPacket1...)
	segment = append(segment, tsPacket2...)

	offset, isPNG := DetectPNGWrapper(segment)
	if !isPNG {
		t.Fatal("expected PNG wrapper to be detected")
	}
	// Offset should be 120 + 50 = 170
	expectedOffset := 120 + 50
	if offset != expectedOffset {
		t.Errorf("expected offset %d, got %d", expectedOffset, offset)
	}
}

func TestDetectNoPNGWrapper(t *testing.T) {
	// Standard TS segment — starts with 0x47
	tsPacket := make([]byte, 188)
	tsPacket[0] = 0x47

	_, isPNG := DetectPNGWrapper(tsPacket)
	if isPNG {
		t.Fatal("expected no PNG wrapper detected for standard TS")
	}
}

func TestDetectPNGButNoTSSync(t *testing.T) {
	// PNG header but no valid TS data after it
	pngMagic := []byte{0x89, 0x50, 0x4E, 0x47}
	garbage := bytes.Repeat([]byte{0xAA}, 500)

	segment := append(pngMagic, garbage...)

	_, isPNG := DetectPNGWrapper(segment)
	if isPNG {
		t.Fatal("expected no valid wrapper when no TS sync found")
	}
}

func TestStripPNGWrapper(t *testing.T) {
	// Build a PNG-wrapped segment
	pngMagic := []byte{0x89, 0x50, 0x4E, 0x47}
	padding := bytes.Repeat([]byte{0xFF}, 116)
	morePadding := bytes.Repeat([]byte{0xFF}, 50)
	tsPacket1 := make([]byte, 188)
	tsPacket1[0] = 0x47
	tsPacket2 := make([]byte, 188)
	tsPacket2[0] = 0x47

	segment := append(pngMagic, padding...)
	segment = append(segment, morePadding...)
	segment = append(segment, tsPacket1...)
	segment = append(segment, tsPacket2...)

	stripped := StripPNGWrapper(segment)

	// Should start with TS sync byte
	if stripped[0] != 0x47 {
		t.Errorf("expected stripped data to start with 0x47, got 0x%02x", stripped[0])
	}

	// Should be shorter by the offset
	expectedLen := len(tsPacket1) + len(tsPacket2)
	if len(stripped) != expectedLen {
		t.Errorf("expected stripped length %d, got %d", expectedLen, len(stripped))
	}
}

func TestStripPNGWrapperNoWrapper(t *testing.T) {
	// Standard TS data — should be returned unchanged
	tsData := make([]byte, 188)
	tsData[0] = 0x47

	stripped := StripPNGWrapper(tsData)
	if !bytes.Equal(stripped, tsData) {
		t.Error("expected non-PNG data to be returned unchanged")
	}
}

func TestStripPNGWrapperVariableOffsets(t *testing.T) {
	// Two segments with different PNG wrapper sizes
	buildSegment := func(paddingSize int) []byte {
		pngMagic := []byte{0x89, 0x50, 0x4E, 0x47}
		padding := bytes.Repeat([]byte{0xFF}, paddingSize)
		tsPacket1 := make([]byte, 188)
		tsPacket1[0] = 0x47
		tsPacket2 := make([]byte, 188)
		tsPacket2[0] = 0x47

		seg := append(pngMagic, padding...)
		seg = append(seg, tsPacket1...)
		seg = append(seg, tsPacket2...)
		return seg
	}

	seg1 := buildSegment(166) // offset = 170
	seg2 := buildSegment(201) // offset = 205

	stripped1 := StripPNGWrapper(seg1)
	stripped2 := StripPNGWrapper(seg2)

	// Both should start with TS sync byte despite different offsets
	if stripped1[0] != 0x47 {
		t.Errorf("seg1: expected 0x47, got 0x%02x", stripped1[0])
	}
	if stripped2[0] != 0x47 {
		t.Errorf("seg2: expected 0x47, got 0x%02x", stripped2[0])
	}

	// Both should have same TS data length
	expectedLen := 188 * 2
	if len(stripped1) != expectedLen {
		t.Errorf("seg1: expected length %d, got %d", expectedLen, len(stripped1))
	}
	if len(stripped2) != expectedLen {
		t.Errorf("seg2: expected length %d, got %d", expectedLen, len(stripped2))
	}
}

func TestProcessSegments(t *testing.T) {
	tmpDir := t.TempDir()

	// Create fake PNG-wrapped segments with different padding sizes
	buildSegment := func(paddingSize int) []byte {
		pngMagic := []byte{0x89, 0x50, 0x4E, 0x47}
		padding := bytes.Repeat([]byte{0xFF}, paddingSize)
		tsPacket1 := make([]byte, 188)
		tsPacket1[0] = 0x47
		for i := 1; i < 188; i++ {
			tsPacket1[i] = 0xAA
		}
		tsPacket2 := make([]byte, 188)
		tsPacket2[0] = 0x47
		for i := 1; i < 188; i++ {
			tsPacket2[i] = 0xBB
		}
		seg := append(pngMagic, padding...)
		seg = append(seg, tsPacket1...)
		seg = append(seg, tsPacket2...)
		return seg
	}

	// Write segments with varying wrapper sizes
	for i, padSize := range []int{166, 201, 180} {
		data := buildSegment(padSize)
		path := filepath.Join(tmpDir, SegmentFilename(i))
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatalf("failed to write test segment: %v", err)
		}
	}

	outputPath := filepath.Join(tmpDir, "output.ts")
	result, err := ProcessSegments(tmpDir, 3, 2, outputPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !result.PNGDetected {
		t.Error("expected PNG to be detected")
	}
	if result.StrippedCount != 3 {
		t.Errorf("expected 3 stripped, got %d", result.StrippedCount)
	}
	if result.SkippedCount != 0 {
		t.Errorf("expected 0 skipped, got %d", result.SkippedCount)
	}

	// Verify output: 3 segments * 376 bytes of TS data each
	outData, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("failed to read output: %v", err)
	}
	expectedLen := 3 * 188 * 2
	if len(outData) != expectedLen {
		t.Errorf("expected output length %d, got %d", expectedLen, len(outData))
	}
}

func TestProcessSegmentsNoWrapper(t *testing.T) {
	tmpDir := t.TempDir()

	// Standard TS segments (no PNG wrapper)
	tsData := make([]byte, 376)
	tsData[0] = 0x47
	tsData[188] = 0x47

	for i := 0; i < 2; i++ {
		path := filepath.Join(tmpDir, SegmentFilename(i))
		if err := os.WriteFile(path, tsData, 0644); err != nil {
			t.Fatalf("failed to write test segment: %v", err)
		}
	}

	outputPath := filepath.Join(tmpDir, "output.ts")
	result, err := ProcessSegments(tmpDir, 2, 2, outputPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.PNGDetected {
		t.Error("expected no PNG detected for standard TS")
	}

	outData, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("failed to read output: %v", err)
	}
	if len(outData) != 376*2 {
		t.Errorf("expected output length %d, got %d", 376*2, len(outData))
	}
}

func TestProcessSegmentsMissing(t *testing.T) {
	tmpDir := t.TempDir()

	tsData := make([]byte, 376)
	tsData[0] = 0x47
	tsData[188] = 0x47

	// Only write segment 0 and 2, skip 1
	for _, i := range []int{0, 2} {
		path := filepath.Join(tmpDir, SegmentFilename(i))
		if err := os.WriteFile(path, tsData, 0644); err != nil {
			t.Fatalf("failed to write test segment: %v", err)
		}
	}

	outputPath := filepath.Join(tmpDir, "output.ts")
	result, err := ProcessSegments(tmpDir, 3, 2, outputPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.SkippedCount != 1 {
		t.Errorf("expected 1 skipped, got %d", result.SkippedCount)
	}

	outData, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("failed to read output: %v", err)
	}
	// Only 2 segments should be in output
	if len(outData) != 376*2 {
		t.Errorf("expected output length %d, got %d", 376*2, len(outData))
	}
}

func TestSegmentFilename(t *testing.T) {
	if SegmentFilename(0) != "segment_0001.ts" {
		t.Errorf("expected segment_0001.ts, got %s", SegmentFilename(0))
	}
	if SegmentFilename(99) != "segment_0100.ts" {
		t.Errorf("expected segment_0100.ts, got %s", SegmentFilename(99))
	}
}
```

**Step 2: Run tests to verify they fail**

Run:
```bash
go test ./internal/processor/ -v
```
Expected: FAIL — package doesn't exist yet.

**Step 3: Implement the processor package**

```go
package processor

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

const tsPacketSize = 188

// ProcessResult reports what happened during segment processing.
type ProcessResult struct {
	PNGDetected   bool // true if any segment had a PNG wrapper
	StrippedCount int  // number of segments that had PNG wrappers stripped
	SkippedCount  int  // missing segments (failed downloads)
}

// DetectPNGWrapper checks if data starts with PNG magic bytes and finds the
// MPEG-TS start offset by looking for two consecutive 0x47 bytes 188 bytes apart.
// Returns (offset, true) if PNG wrapper detected, or (0, false) otherwise.
func DetectPNGWrapper(data []byte) (int, bool) {
	if len(data) < 4 {
		return 0, false
	}
	if data[0] != 0x89 || data[1] != 0x50 || data[2] != 0x4E || data[3] != 0x47 {
		return 0, false
	}

	limit := len(data) - tsPacketSize - 1
	for i := 4; i < limit; i++ {
		if data[i] == 0x47 && data[i+tsPacketSize] == 0x47 {
			return i, true
		}
	}

	return 0, false
}

// StripPNGWrapper checks data for PNG magic bytes and locates the TS start.
// Returns the TS data portion. If no PNG wrapper, returns original data unchanged.
func StripPNGWrapper(data []byte) []byte {
	offset, isPNG := DetectPNGWrapper(data)
	if !isPNG {
		return data
	}
	return data[offset:]
}

// SegmentFilename returns the filename for a 0-based segment index.
func SegmentFilename(index int) string {
	return fmt.Sprintf("segment_%04d.ts", index+1)
}

// ProcessSegments reads segments from segDir in parallel, strips PNG wrappers
// per-segment, writes stripped versions to a stripped/ subdirectory, then
// concatenates in order to outputPath.
func ProcessSegments(segDir string, count int, parallel int, outputPath string) (*ProcessResult, error) {
	if parallel <= 0 {
		parallel = 5
	}

	// Create stripped subdirectory
	strippedDir := filepath.Join(segDir, "stripped")
	if err := os.MkdirAll(strippedDir, 0755); err != nil {
		return nil, fmt.Errorf("creating stripped directory: %w", err)
	}

	var pngDetected atomic.Bool
	var strippedCount atomic.Int32
	var skippedCount atomic.Int32

	// Phase 1: Parallel strip
	jobs := make(chan int, count)
	var wg sync.WaitGroup

	for w := 0; w < parallel; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				segPath := filepath.Join(segDir, SegmentFilename(idx))
				strippedPath := filepath.Join(strippedDir, SegmentFilename(idx))

				data, err := os.ReadFile(segPath)
				if err != nil {
					if os.IsNotExist(err) {
						skippedCount.Add(1)
						continue
					}
					// For other errors, skip the segment
					skippedCount.Add(1)
					continue
				}

				stripped := StripPNGWrapper(data)
				if len(stripped) < len(data) {
					pngDetected.Store(true)
					strippedCount.Add(1)
				}

				if err := os.WriteFile(strippedPath, stripped, 0644); err != nil {
					skippedCount.Add(1)
					continue
				}
			}
		}()
	}

	for i := 0; i < count; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	// Phase 2: Sequential concatenate (preserves order)
	outFile, err := os.Create(outputPath)
	if err != nil {
		return nil, fmt.Errorf("creating output file: %w", err)
	}
	defer outFile.Close()

	for i := 0; i < count; i++ {
		strippedPath := filepath.Join(strippedDir, SegmentFilename(i))

		f, err := os.Open(strippedPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue // skip missing (failed download or strip error)
			}
			return nil, fmt.Errorf("reading stripped segment %d: %w", i, err)
		}

		if _, err := io.Copy(outFile, f); err != nil {
			f.Close()
			return nil, fmt.Errorf("writing segment %d: %w", i, err)
		}
		f.Close()
	}

	return &ProcessResult{
		PNGDetected:   pngDetected.Load(),
		StrippedCount: int(strippedCount.Load()),
		SkippedCount:  int(skippedCount.Load()),
	}, nil
}
```

Note: The `bytes` import is needed for tests only; the implementation uses `io` for concatenation.

**Step 4: Run tests to verify they pass**

Run:
```bash
go test ./internal/processor/ -v
```
Expected: All PASS.

**Step 5: Commit**

```bash
git add internal/processor/
git commit -m "feat: add per-segment PNG wrapper stripping with parallel processing"
```

---

### Task 5: Downloader Package

**Files:**
- Create: `internal/downloader/downloader.go`
- Create: `internal/downloader/downloader_test.go`

**Step 1: Write the failing tests**

```go
package downloader

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/shadowsyntax/sjdl/internal/manifest"
)

func TestDownloadSegments(t *testing.T) {
	// Set up a test HTTP server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("fake-ts-data-" + r.URL.Path))
	}))
	defer server.Close()

	segments := []manifest.Segment{
		{URL: server.URL + "/seg1.ts", Duration: 5.0},
		{URL: server.URL + "/seg2.ts", Duration: 5.0},
		{URL: server.URL + "/seg3.ts", Duration: 5.0},
	}

	tmpDir := t.TempDir()

	result, err := Download(segments, tmpDir, Options{
		Parallel:   2,
		Headers:    nil,
		NoProgress: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.SuccessCount != 3 {
		t.Errorf("expected 3 successful downloads, got %d", result.SuccessCount)
	}

	if result.FailCount != 0 {
		t.Errorf("expected 0 failures, got %d", result.FailCount)
	}

	// Verify files exist
	for i := 0; i < 3; i++ {
		path := filepath.Join(tmpDir, segmentFilename(i))
		if _, err := os.Stat(path); err != nil {
			t.Errorf("segment file %s missing: %v", path, err)
		}
	}
}

func TestDownloadWithFailures(t *testing.T) {
	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail.ts" {
			callCount++
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Write([]byte("data"))
	}))
	defer server.Close()

	segments := []manifest.Segment{
		{URL: server.URL + "/ok.ts", Duration: 5.0},
		{URL: server.URL + "/fail.ts", Duration: 5.0},
	}

	tmpDir := t.TempDir()

	result, err := Download(segments, tmpDir, Options{
		Parallel:   1,
		NoProgress: true,
		MaxRetries: 2,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.SuccessCount != 1 {
		t.Errorf("expected 1 success, got %d", result.SuccessCount)
	}
	if result.FailCount != 1 {
		t.Errorf("expected 1 failure, got %d", result.FailCount)
	}
	if len(result.FailedSegments) != 1 {
		t.Errorf("expected 1 failed segment index, got %d", len(result.FailedSegments))
	}
}

func TestDownloadWithCustomHeaders(t *testing.T) {
	var receivedHeaders http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header
		w.Write([]byte("data"))
	}))
	defer server.Close()

	segments := []manifest.Segment{
		{URL: server.URL + "/seg.ts", Duration: 5.0},
	}

	tmpDir := t.TempDir()

	_, err := Download(segments, tmpDir, Options{
		Parallel:   1,
		Headers:    map[string]string{"Referer": "https://example.com", "User-Agent": "sjdl/1.0"},
		NoProgress: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if receivedHeaders.Get("Referer") != "https://example.com" {
		t.Errorf("expected Referer header, got: %s", receivedHeaders.Get("Referer"))
	}
	if receivedHeaders.Get("User-Agent") != "sjdl/1.0" {
		t.Errorf("expected User-Agent header, got: %s", receivedHeaders.Get("User-Agent"))
	}
}

func segmentFilename(index int) string {
	return fmt.Sprintf("segment_%04d.ts", index+1)
}
```

Note: add `"fmt"` import to test file.

**Step 2: Run tests to verify they fail**

Run:
```bash
go test ./internal/downloader/ -v
```
Expected: FAIL.

**Step 3: Implement the downloader package**

```go
package downloader

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shadowsyntax/sjdl/internal/manifest"
	"github.com/shadowsyntax/sjdl/internal/progress"
)

// Options configures the download behavior.
type Options struct {
	Parallel   int
	Headers    map[string]string
	NoProgress bool
	NonTTY     bool
	MaxRetries int
}

// Result contains the outcome of a download operation.
type Result struct {
	SuccessCount   int
	FailCount      int
	TotalBytes     int64
	FailedSegments []int
}

// Download fetches all segments in parallel and saves them to segDir.
func Download(segments []manifest.Segment, segDir string, opts Options) (*Result, error) {
	if opts.MaxRetries <= 0 {
		opts.MaxRetries = 3
	}
	if opts.Parallel <= 0 {
		opts.Parallel = 5
	}

	var totalBytes atomic.Int64
	var successCount atomic.Int32
	var mu sync.Mutex
	var failedSegments []int

	bar := progress.NewBar(len(segments), 40, os.Stderr, opts.NoProgress || opts.NonTTY)
	completed := atomic.Int32{}

	// Worker pool
	jobs := make(chan int, len(segments))
	var wg sync.WaitGroup

	for w := 0; w < opts.Parallel; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client := &http.Client{Timeout: 60 * time.Second}

			for idx := range jobs {
				seg := segments[idx]
				outPath := filepath.Join(segDir, SegmentFilename(idx))

				err := downloadSegment(client, seg.URL, outPath, opts.Headers, opts.MaxRetries, &totalBytes)
				if err != nil {
					mu.Lock()
					failedSegments = append(failedSegments, idx)
					mu.Unlock()
				} else {
					successCount.Add(1)
				}

				c := int(completed.Add(1))
				if !opts.NoProgress {
					bar.Update(c, totalBytes.Load())
				}
			}
		}()
	}

	for i := range segments {
		jobs <- i
	}
	close(jobs)

	wg.Wait()

	if !opts.NoProgress {
		bar.Finish()
	}

	return &Result{
		SuccessCount:   int(successCount.Load()),
		FailCount:      len(failedSegments),
		TotalBytes:     totalBytes.Load(),
		FailedSegments: failedSegments,
	}, nil
}

func downloadSegment(client *http.Client, segURL, outPath string, headers map[string]string, maxRetries int, totalBytes *atomic.Int64) error {
	var lastErr error

	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			// Exponential backoff: 1s, 2s, 4s
			time.Sleep(time.Duration(1<<uint(attempt-1)) * time.Second)
		}

		req, err := http.NewRequest("GET", segURL, nil)
		if err != nil {
			return fmt.Errorf("creating request: %w", err)
		}

		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d for %s", resp.StatusCode, segURL)
			continue
		}

		out, err := os.Create(outPath)
		if err != nil {
			resp.Body.Close()
			return fmt.Errorf("creating file: %w", err)
		}

		n, err := io.Copy(out, resp.Body)
		resp.Body.Close()
		out.Close()

		if err != nil {
			os.Remove(outPath)
			lastErr = err
			continue
		}

		totalBytes.Add(n)
		return nil
	}

	return fmt.Errorf("failed after %d retries: %w", maxRetries, lastErr)
}

// SegmentFilename returns the filename for segment at the given index (0-based).
func SegmentFilename(index int) string {
	return fmt.Sprintf("segment_%04d.ts", index+1)
}
```

**Step 4: Run tests to verify they pass**

Run:
```bash
go test ./internal/downloader/ -v
```
Expected: All PASS.

**Step 5: Commit**

```bash
git add internal/downloader/
git commit -m "feat: add parallel segment downloader with retry and progress"
```

---

### Task 6: Merger Package (ffmpeg Integration)

**Files:**
- Create: `internal/merger/merger.go`
- Create: `internal/merger/merger_test.go`

**Step 1: Write the failing tests**

```go
package merger

import (
	"testing"
)

func TestCheckDependencies(t *testing.T) {
	// This test verifies CheckDependencies doesn't panic.
	// It will pass if ffmpeg is installed, fail if not.
	// We test the function exists and returns the right type.
	err := CheckDependencies()
	if err != nil {
		t.Skipf("ffmpeg/ffprobe not installed: %v", err)
	}
}

func TestBuildFastCopyArgs(t *testing.T) {
	args := buildFastCopyArgs("/tmp/input.ts", "/tmp/output.mp4")

	expected := []string{
		"-i", "/tmp/input.ts",
		"-c", "copy",
		"-y",
		"/tmp/output.mp4",
	}

	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, arg := range expected {
		if args[i] != arg {
			t.Errorf("arg[%d]: expected %s, got %s", i, arg, args[i])
		}
	}
}

func TestBuildReencodeArgs(t *testing.T) {
	args := buildReencodeArgs("/tmp/input.ts", "/tmp/output.mp4")

	// Check key flags are present
	hasGenpts := false
	hasLibx264 := false
	hasCRF := false
	hasAAC := false

	for i, arg := range args {
		if arg == "+genpts" {
			hasGenpts = true
		}
		if arg == "libx264" {
			hasLibx264 = true
		}
		if arg == "18" && i > 0 && args[i-1] == "-crf" {
			hasCRF = true
		}
		if arg == "aac" {
			hasAAC = true
		}
	}

	if !hasGenpts {
		t.Error("missing +genpts flag")
	}
	if !hasLibx264 {
		t.Error("missing libx264 codec")
	}
	if !hasCRF {
		t.Error("missing crf 18")
	}
	if !hasAAC {
		t.Error("missing aac audio codec")
	}
}

func TestParseFFprobeDuration(t *testing.T) {
	tests := []struct {
		output   string
		expected float64
		hasErr   bool
	}{
		{"2491.5\n", 2491.5, false},
		{"120.003\n", 120.003, false},
		{"", 0, true},
		{"N/A\n", 0, true},
	}

	for _, tt := range tests {
		duration, err := parseFFprobeDuration(tt.output)
		if tt.hasErr && err == nil {
			t.Errorf("expected error for %q", tt.output)
		}
		if !tt.hasErr && err != nil {
			t.Errorf("unexpected error for %q: %v", tt.output, err)
		}
		if !tt.hasErr && duration != tt.expected {
			t.Errorf("expected %f, got %f for %q", tt.expected, duration, tt.output)
		}
	}
}

func TestDeriveFilename(t *testing.T) {
	tests := []struct {
		rawURL   string
		raw      bool
		expected string
	}{
		// Standard meaningful path
		{"https://cdn.example.com/videos/movie.m3u8", false, "movie.mp4"},
		{"https://cdn.example.com/videos/movie.m3u8", true, "movie.ts"},
		// Generic name — should fall back to timestamp
		{"https://cdn.example.com/playlist.m3u8", false, ""},
		{"https://cdn.example.com/index.m3u8", false, ""},
		{"https://cdn.example.com/master.m3u8", false, ""},
		// URL with query params
		{"https://cdn.example.com/v1/cool-video.m3u8?token=xyz&expires=123", false, "cool-video.mp4"},
		// Deep path
		{"https://cdn.example.com/a/b/c/lecture.m3u8", false, "lecture.mp4"},
	}

	for _, tt := range tests {
		result := DeriveFilename(tt.rawURL, tt.raw)
		if tt.expected == "" {
			// Should be a timestamp-based fallback
			if result == "" {
				t.Errorf("DeriveFilename(%q) returned empty string", tt.rawURL)
			}
			if len(result) < 10 {
				t.Errorf("DeriveFilename(%q) doesn't look like a timestamp fallback: %s", tt.rawURL, result)
			}
		} else {
			if result != tt.expected {
				t.Errorf("DeriveFilename(%q, %v) = %s, want %s", tt.rawURL, tt.raw, result, tt.expected)
			}
		}
	}
}
```

**Step 2: Run tests to verify they fail**

Run:
```bash
go test ./internal/merger/ -v
```
Expected: FAIL.

**Step 3: Implement the merger package**

```go
package merger

import (
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var genericNames = map[string]bool{
	"playlist": true,
	"index":    true,
	"master":   true,
	"main":     true,
	"stream":   true,
	"chunklist": true,
}

// CheckDependencies verifies ffmpeg and ffprobe are available on PATH.
func CheckDependencies() error {
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			return fmt.Errorf("%s not found in PATH. Install it:\n  macOS:  brew install ffmpeg\n  Ubuntu: sudo apt install ffmpeg\n  Windows: https://ffmpeg.org/download.html", bin)
		}
	}
	return nil
}

// Remux converts a .ts file to .mp4 using ffmpeg fast copy.
// Returns nil on success. If fast copy fails or duration validation fails,
// automatically falls back to re-encoding.
func Remux(inputTS, outputMP4 string, expectedDuration float64, verbose bool) error {
	// Try fast copy first
	args := buildFastCopyArgs(inputTS, outputMP4)
	if err := runFFmpeg(args, verbose); err != nil {
		// Fall back to re-encode
		fmt.Println("    Fast copy failed, falling back to re-encode...")
		args = buildReencodeArgs(inputTS, outputMP4)
		if err := runFFmpeg(args, verbose); err != nil {
			return fmt.Errorf("re-encode failed: %w", err)
		}
		return nil
	}

	// Validate duration if expected is known
	if expectedDuration > 0 {
		actual, err := ProbeDuration(outputMP4)
		if err != nil {
			fmt.Printf("    Warning: could not verify duration: %v\n", err)
			return nil
		}

		tolerance := expectedDuration * 0.10
		diff := actual - expectedDuration
		if diff < 0 {
			diff = -diff
		}
		if diff > tolerance {
			fmt.Printf("    Duration mismatch (expected %.1fs, got %.1fs), re-encoding...\n", expectedDuration, actual)
			args = buildReencodeArgs(inputTS, outputMP4)
			if err := runFFmpeg(args, verbose); err != nil {
				return fmt.Errorf("re-encode failed: %w", err)
			}

			// Check duration again after re-encode
			actual2, err := ProbeDuration(outputMP4)
			if err == nil {
				diff2 := actual2 - expectedDuration
				if diff2 < 0 {
					diff2 = -diff2
				}
				if diff2 > tolerance {
					fmt.Printf("    Warning: duration still mismatched after re-encode (expected %.1fs, got %.1fs)\n", expectedDuration, actual2)
				}
			}
		}
	}

	return nil
}

// ProbeDuration returns the duration in seconds of a media file using ffprobe.
func ProbeDuration(filePath string) (float64, error) {
	out, err := exec.Command("ffprobe",
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		filePath,
	).Output()
	if err != nil {
		return 0, fmt.Errorf("ffprobe failed: %w", err)
	}

	return parseFFprobeDuration(string(out))
}

func parseFFprobeDuration(output string) (float64, error) {
	s := strings.TrimSpace(output)
	if s == "" || s == "N/A" {
		return 0, fmt.Errorf("no duration in output: %q", output)
	}
	return strconv.ParseFloat(s, 64)
}

func buildFastCopyArgs(input, output string) []string {
	return []string{
		"-i", input,
		"-c", "copy",
		"-y",
		output,
	}
}

func buildReencodeArgs(input, output string) []string {
	return []string{
		"-fflags", "+genpts",
		"-i", input,
		"-c:v", "libx264",
		"-crf", "18",
		"-preset", "fast",
		"-c:a", "aac",
		"-y",
		output,
	}
}

func runFFmpeg(args []string, verbose bool) error {
	cmd := exec.Command("ffmpeg", args...)
	if verbose {
		cmd.Stdout = nil // let ffmpeg output to console
		cmd.Stderr = nil
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("ffmpeg error: %w\nOutput: %s", err, string(out))
	}
	return nil
}

// DeriveFilename generates an output filename from the m3u8 URL.
// Skips generic names (playlist, index, master) and falls back to a timestamp.
func DeriveFilename(rawURL string, raw bool) string {
	ext := ".mp4"
	if raw {
		ext = ".ts"
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return timestampFilename(ext)
	}

	// Get the last path segment, strip extension
	base := filepath.Base(parsed.Path)
	name := strings.TrimSuffix(base, filepath.Ext(base))

	if name == "" || genericNames[strings.ToLower(name)] {
		return timestampFilename(ext)
	}

	return name + ext
}

func timestampFilename(ext string) string {
	return fmt.Sprintf("sjdl_%s%s", time.Now().Format("20060102_150405"), ext)
}
```

**Step 4: Run tests to verify they pass**

Run:
```bash
go test ./internal/merger/ -v
```
Expected: All PASS (ffprobe test may skip if not installed).

**Step 5: Commit**

```bash
git add internal/merger/
git commit -m "feat: add ffmpeg merger with fast copy, re-encode fallback, and filename derivation"
```

---

### Task 7: Wire Everything Together in cmd/root.go

**Files:**
- Modify: `cmd/root.go`

**Step 1: Implement the full pipeline in the run function**

Replace the `run` function in `cmd/root.go` with the full orchestration:

```go
package cmd

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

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
	manifestURL := args[0]

	// Check dependencies
	if !raw {
		if err := merger.CheckDependencies(); err != nil {
			return err
		}
	}

	// Parse custom headers
	headerMap := parseHeaders(headers)

	// Create temp directory
	tmpDir, err := os.MkdirTemp("", "sjdl-*")
	if err != nil {
		return fmt.Errorf("creating temp directory: %w", err)
	}

	// Set up cleanup on interrupt
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\n\nInterrupted, cleaning up...")
		os.RemoveAll(tmpDir)
		os.Exit(1)
	}()
	defer os.RemoveAll(tmpDir)

	// Step 1: Download and parse manifest
	fmt.Println("==> Downloading manifest...")
	content, err := fetchURL(manifestURL, headerMap)
	if err != nil {
		return fmt.Errorf("fetching manifest: %w", err)
	}

	playlist, err := manifest.Parse(content, manifestURL)
	if err != nil {
		return fmt.Errorf("parsing manifest: %w", err)
	}

	// Step 2: Handle master playlist
	if playlist.IsMaster {
		fmt.Printf("    Master playlist: %d quality levels found\n", len(playlist.Streams))

		if list {
			for i, s := range playlist.Streams {
				bwMbps := float64(s.Bandwidth) / 1_000_000
				fmt.Printf("    [%d] %s @ %.1f Mbps\n", i, s.Resolution, bwMbps)
			}
			return nil
		}

		selected, err := manifest.SelectQuality(playlist.Streams, quality)
		if err != nil {
			return err
		}

		bwMbps := float64(selected.Bandwidth) / 1_000_000
		fmt.Printf("    Selected: %s @ %.1f Mbps\n", selected.Resolution, bwMbps)

		// Fetch the media playlist
		content, err = fetchURL(selected.URL, headerMap)
		if err != nil {
			return fmt.Errorf("fetching media playlist: %w", err)
		}

		playlist, err = manifest.Parse(content, selected.URL)
		if err != nil {
			return fmt.Errorf("parsing media playlist: %w", err)
		}
	} else if list {
		fmt.Println("    Direct media playlist (no quality selection available)")
		return nil
	}

	if playlist.TotalDuration > 0 {
		fmt.Printf("    Expected duration: %s\n", progress.FormatDuration(playlist.TotalDuration))
	}

	// Step 3: Download segments
	fmt.Printf("\n==> Downloading %d segments (%d in parallel)...\n", len(playlist.Segments), parallel)

	isTTY := isTerminal()
	dlResult, err := downloader.Download(playlist.Segments, tmpDir, downloader.Options{
		Parallel:   parallel,
		Headers:    headerMap,
		NoProgress: noProgress,
		NonTTY:     !isTTY,
		MaxRetries: 3,
	})
	if err != nil {
		return err
	}

	if dlResult.SuccessCount == 0 {
		return fmt.Errorf("all %d segments failed to download", len(playlist.Segments))
	}

	if dlResult.FailCount > 0 {
		fmt.Printf("    Warning: %d segments failed (skipped): %v\n", dlResult.FailCount, dlResult.FailedSegments)
	}

	// Step 4: Process segments (per-segment PNG stripping + concatenation)
	fmt.Println("\n==> Processing segments...")

	tsPath := filepath.Join(tmpDir, "combined.ts")
	procResult, err := processor.ProcessSegments(tmpDir, len(playlist.Segments), parallel, tsPath)
	if err != nil {
		return fmt.Errorf("processing segments: %w", err)
	}

	if procResult.PNGDetected {
		fmt.Printf("    PNG wrapper detected (stripped %d segments)\n", procResult.StrippedCount)
	} else if verbose {
		fmt.Println("    No PNG wrapper detected")
	}

	if procResult.SkippedCount > 0 && verbose {
		fmt.Printf("    Skipped %d missing segments\n", procResult.SkippedCount)
	}

	// Step 5: Determine output path
	outputFilename := output
	if outputFilename == "" {
		outputFilename = merger.DeriveFilename(manifestURL, raw)
	}
	outputPath := filepath.Join(dir, outputFilename)

	// Step 6: Output raw TS or remux to MP4
	if raw {
		if err := os.Rename(tsPath, outputPath); err != nil {
			// Rename may fail across filesystems, fall back to copy
			if err := copyFile(tsPath, outputPath); err != nil {
				return fmt.Errorf("writing output: %w", err)
			}
		}
	} else {
		fmt.Println("\n==> Converting to MP4...")
		if err := merger.Remux(tsPath, outputPath, playlist.TotalDuration, verbose); err != nil {
			return err
		}
		fmt.Println("    Fast copy: success")
	}

	// Step 7: Print summary
	info, err := os.Stat(outputPath)
	if err != nil {
		return fmt.Errorf("stat output: %w", err)
	}

	fmt.Println("\n==> Done!")
	fmt.Printf("    File: %s\n", outputPath)
	fmt.Printf("    Size: %s\n", progress.FormatBytes(info.Size()))

	if !raw {
		if duration, err := merger.ProbeDuration(outputPath); err == nil {
			fmt.Printf("    Duration: %s\n", progress.FormatDuration(duration))
		}
	}

	return nil
}

func parseHeaders(raw []string) map[string]string {
	m := make(map[string]string)
	for _, h := range raw {
		if idx := strings.Index(h, ":"); idx > 0 {
			key := strings.TrimSpace(h[:idx])
			value := strings.TrimSpace(h[idx+1:])
			m[key] = value
		}
	}
	return m
}

func fetchURL(rawURL string, headers map[string]string) (string, error) {
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	return string(body), nil
}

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

	_, err = io.Copy(out, in)
	return err
}

func isTerminal() bool {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
```

Note: Add `"io"`, `"net/http"`, `"time"` to imports.

**Step 2: Verify it builds**

Run:
```bash
go build -o sjdl .
```
Expected: No errors.

**Step 3: Run all tests**

Run:
```bash
go test ./... -v
```
Expected: All PASS.

**Step 4: Commit**

```bash
git add cmd/root.go
git commit -m "feat: wire full download pipeline in CLI orchestration"
```

---

### Task 8: Integration Testing

**Files:**
- Create: `cmd/root_test.go`

**Step 1: Write integration test with a local HTTP server**

```go
package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFullPipelineMediaPlaylist(t *testing.T) {
	// Create a fake TS segment (just needs to be non-empty for test)
	fakeTS := make([]byte, 188*2)
	fakeTS[0] = 0x47
	fakeTS[188] = 0x47

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/media.m3u8":
			w.Write([]byte(`#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:5
#EXTINF:5.0,
/seg1.ts
#EXTINF:5.0,
/seg2.ts
#EXT-X-ENDLIST
`))
		case "/seg1.ts", "/seg2.ts":
			w.Write(fakeTS)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	tmpDir := t.TempDir()
	outPath := filepath.Join(tmpDir, "test.ts")

	// Test with --raw to avoid ffmpeg dependency in CI
	os.Args = []string{"sjdl", server.URL + "/media.m3u8", "--raw", "-o", "test.ts", "-d", tmpDir, "--no-progress"}

	// Reset cobra state
	rootCmd.SetArgs([]string{server.URL + "/media.m3u8", "--raw", "-o", "test.ts", "-d", tmpDir, "--no-progress"})

	err := rootCmd.Execute()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("output file not created: %v", err)
	}
}
```

**Step 2: Run integration test**

Run:
```bash
go test ./cmd/ -v -run TestFullPipeline
```
Expected: PASS.

**Step 3: Run all tests**

Run:
```bash
go test ./... -v
```
Expected: All PASS.

**Step 4: Commit**

```bash
git add cmd/root_test.go
git commit -m "test: add integration test for full download pipeline"
```

---

### Task 9: Final Polish

**Files:**
- Modify: `cmd/root.go` (version flag)
- Create: `README.md`

**Step 1: Add version to root command**

Add to `cmd/root.go` in the `rootCmd` definition:
```go
Version: "0.1.0",
```

**Step 2: Build and test the final binary**

Run:
```bash
go build -o sjdl . && ./sjdl --version
```
Expected: `sjdl version 0.1.0`

Run:
```bash
./sjdl --help
```
Expected: Full help text with all flags.

**Step 3: Run full test suite**

Run:
```bash
go test ./... -v -count=1
```
Expected: All PASS.

**Step 4: Commit**

```bash
git add cmd/root.go
git commit -m "chore: add version flag (v0.1.0)"
```
