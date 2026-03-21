package downloader

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/shadowsyntax/sjdl/internal/manifest"
)

func TestDownloadSegments(t *testing.T) {
	// Serve 3 segments
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("fake-ts-data-" + r.URL.Path))
	}))
	defer server.Close()

	segments := []manifest.Segment{
		{URL: server.URL + "/seg0.ts", Duration: 5.0},
		{URL: server.URL + "/seg1.ts", Duration: 5.0},
		{URL: server.URL + "/seg2.ts", Duration: 5.0},
	}

	segDir := t.TempDir()

	result, err := Download(segments, segDir, Options{
		Parallel:   2,
		NoProgress: true,
		MaxRetries: 3,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.SuccessCount != 3 {
		t.Errorf("expected SuccessCount=3, got %d", result.SuccessCount)
	}
	if result.FailCount != 0 {
		t.Errorf("expected FailCount=0, got %d", result.FailCount)
	}
	if result.TotalBytes <= 0 {
		t.Errorf("expected TotalBytes > 0, got %d", result.TotalBytes)
	}
	if len(result.FailedSegments) != 0 {
		t.Errorf("expected no failed segments, got %v", result.FailedSegments)
	}

	// Verify files exist on disk
	for i := 0; i < 3; i++ {
		path := filepath.Join(segDir, SegmentFilename(i))
		info, err := os.Stat(path)
		if err != nil {
			t.Errorf("segment file %s not found: %v", path, err)
			continue
		}
		if info.Size() == 0 {
			t.Errorf("segment file %s is empty", path)
		}
	}
}

func TestDownloadWithFailures(t *testing.T) {
	var reqCount atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail.ts" {
			reqCount.Add(1)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok-data"))
	}))
	defer server.Close()

	segments := []manifest.Segment{
		{URL: server.URL + "/ok.ts", Duration: 5.0},
		{URL: server.URL + "/fail.ts", Duration: 5.0},
	}

	segDir := t.TempDir()

	result, err := Download(segments, segDir, Options{
		Parallel:   2,
		NoProgress: true,
		MaxRetries: 3,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.SuccessCount != 1 {
		t.Errorf("expected SuccessCount=1, got %d", result.SuccessCount)
	}
	if result.FailCount != 1 {
		t.Errorf("expected FailCount=1, got %d", result.FailCount)
	}
	if len(result.FailedSegments) != 1 || result.FailedSegments[0] != 1 {
		t.Errorf("expected FailedSegments=[1], got %v", result.FailedSegments)
	}

	// Verify the failing segment was retried (3 attempts)
	count := int(reqCount.Load())
	if count != 3 {
		t.Errorf("expected 3 retry attempts for failing segment, got %d", count)
	}

	// Verify successful segment file exists
	path := filepath.Join(segDir, SegmentFilename(0))
	if _, err := os.Stat(path); err != nil {
		t.Errorf("successful segment file not found: %v", err)
	}

	// Verify failed segment file does NOT exist
	failPath := filepath.Join(segDir, SegmentFilename(1))
	if _, err := os.Stat(failPath); !os.IsNotExist(err) {
		t.Errorf("expected failed segment file to not exist, but it does")
	}
}

func TestDownloadWithCustomHeaders(t *testing.T) {
	var gotReferer, gotUserAgent string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReferer = r.Header.Get("Referer")
		gotUserAgent = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("data"))
	}))
	defer server.Close()

	segments := []manifest.Segment{
		{URL: server.URL + "/seg.ts", Duration: 5.0},
	}

	segDir := t.TempDir()

	_, err := Download(segments, segDir, Options{
		Parallel:   1,
		NoProgress: true,
		MaxRetries: 3,
		Headers: map[string]string{
			"Referer":    "https://example.com",
			"User-Agent": "sjdl/1.0",
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotReferer != "https://example.com" {
		t.Errorf("expected Referer=https://example.com, got %q", gotReferer)
	}
	if gotUserAgent != "sjdl/1.0" {
		t.Errorf("expected User-Agent=sjdl/1.0, got %q", gotUserAgent)
	}
}

func TestSegmentFilename(t *testing.T) {
	tests := []struct {
		index    int
		expected string
	}{
		{0, "segment_0001.ts"},
		{1, "segment_0002.ts"},
		{99, "segment_0100.ts"},
		{9999, "segment_10000.ts"},
	}

	for _, tt := range tests {
		got := SegmentFilename(tt.index)
		if got != tt.expected {
			t.Errorf("SegmentFilename(%d) = %q, want %q", tt.index, got, tt.expected)
		}
	}
}
