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
