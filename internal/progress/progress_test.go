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
