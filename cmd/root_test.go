package cmd

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/shadowsyntax/sjdl/internal/downloader"
	"github.com/shadowsyntax/sjdl/internal/manifest"
	"github.com/shadowsyntax/sjdl/internal/processor"
)

// makeFakeTSData creates fake MPEG-TS data: n packets of 188 bytes each,
// each starting with the 0x47 sync byte.
func makeFakeTSData(packets int) []byte {
	data := make([]byte, packets*188)
	for i := 0; i < packets; i++ {
		data[i*188] = 0x47
		// Fill rest with recognizable pattern
		for j := 1; j < 188; j++ {
			data[i*188+j] = byte(i & 0xFF)
		}
	}
	return data
}

// makePNGWrappedTS creates a PNG-wrapped TS segment: PNG magic + padding + TS data.
func makePNGWrappedTS(packets int) []byte {
	tsData := makeFakeTSData(packets)
	// PNG magic (8 bytes) + some padding (20 bytes) = 28 bytes before TS data
	pngHeader := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	padding := make([]byte, 20) // zeros
	var buf bytes.Buffer
	buf.Write(pngHeader)
	buf.Write(padding)
	buf.Write(tsData)
	return buf.Bytes()
}

func TestFullPipelineMediaPlaylist(t *testing.T) {
	// Create fake TS segment data (2 packets each)
	seg1Data := makeFakeTSData(2)
	seg2Data := makeFakeTSData(2)

	// Set up local HTTP server
	mux := http.NewServeMux()
	mux.HandleFunc("/media.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:5.0,\nseg1.ts\n#EXTINF:5.0,\nseg2.ts\n#EXT-X-ENDLIST\n")
	})
	mux.HandleFunc("/seg1.ts", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		w.Write(seg1Data)
	})
	mux.HandleFunc("/seg2.ts", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		w.Write(seg2Data)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	// Fetch and parse the manifest
	resp, err := http.Get(server.URL + "/media.m3u8")
	if err != nil {
		t.Fatalf("failed to fetch manifest: %v", err)
	}
	defer resp.Body.Close()
	body := new(bytes.Buffer)
	body.ReadFrom(resp.Body)

	playlist, err := manifest.Parse(body.String(), server.URL+"/media.m3u8")
	if err != nil {
		t.Fatalf("manifest.Parse failed: %v", err)
	}

	if playlist.IsMaster {
		t.Fatal("expected media playlist, got master")
	}
	if len(playlist.Segments) != 2 {
		t.Fatalf("expected 2 segments, got %d", len(playlist.Segments))
	}

	// Create temp directory for segments
	tmpDir := t.TempDir()
	segDir := filepath.Join(tmpDir, "segments")
	if err := os.MkdirAll(segDir, 0o755); err != nil {
		t.Fatalf("failed to create segment dir: %v", err)
	}

	// Download segments
	result, err := downloader.Download(playlist.Segments, segDir, downloader.Options{
		Parallel:   2,
		NoProgress: true,
		MaxRetries: 1,
	})
	if err != nil {
		t.Fatalf("downloader.Download failed: %v", err)
	}
	if result.FailCount != 0 {
		t.Fatalf("expected 0 failures, got %d (failed: %v)", result.FailCount, result.FailedSegments)
	}
	if result.SuccessCount != 2 {
		t.Fatalf("expected 2 successes, got %d", result.SuccessCount)
	}

	// Process segments (strip + concatenate) in raw mode
	outputPath := filepath.Join(tmpDir, "output.ts")
	procResult, err := processor.ProcessSegments(segDir, 2, 2, outputPath)
	if err != nil {
		t.Fatalf("processor.ProcessSegments failed: %v", err)
	}

	// No PNG wrapping in this test
	if procResult.PNGDetected {
		t.Error("expected no PNG detection for plain TS segments")
	}
	if procResult.StrippedCount != 0 {
		t.Errorf("expected 0 stripped, got %d", procResult.StrippedCount)
	}

	// Verify output file
	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatalf("output file does not exist: %v", err)
	}
	expectedSize := int64(len(seg1Data) + len(seg2Data))
	if info.Size() != expectedSize {
		t.Errorf("expected output size %d, got %d", expectedSize, info.Size())
	}
	if info.Size() == 0 {
		t.Fatal("output file is empty")
	}

	// Verify the output content matches the concatenation of both segments
	outputData, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("failed to read output: %v", err)
	}
	expected := append(seg1Data, seg2Data...)
	if !bytes.Equal(outputData, expected) {
		t.Error("output content does not match expected concatenation of segments")
	}
}

func TestFullPipelinePNGWrapped(t *testing.T) {
	// Create PNG-wrapped TS segments
	seg1Wrapped := makePNGWrappedTS(2)
	seg2Wrapped := makePNGWrappedTS(3)

	// Expected raw TS data (what we expect after stripping)
	seg1TS := makeFakeTSData(2)
	seg2TS := makeFakeTSData(3)

	// Set up local HTTP server
	mux := http.NewServeMux()
	mux.HandleFunc("/media.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:6.0,\nseg1.ts\n#EXTINF:6.0,\nseg2.ts\n#EXT-X-ENDLIST\n")
	})
	mux.HandleFunc("/seg1.ts", func(w http.ResponseWriter, r *http.Request) {
		w.Write(seg1Wrapped)
	})
	mux.HandleFunc("/seg2.ts", func(w http.ResponseWriter, r *http.Request) {
		w.Write(seg2Wrapped)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	// Fetch and parse manifest
	resp, err := http.Get(server.URL + "/media.m3u8")
	if err != nil {
		t.Fatalf("failed to fetch manifest: %v", err)
	}
	defer resp.Body.Close()
	body := new(bytes.Buffer)
	body.ReadFrom(resp.Body)

	playlist, err := manifest.Parse(body.String(), server.URL+"/media.m3u8")
	if err != nil {
		t.Fatalf("manifest.Parse failed: %v", err)
	}

	if len(playlist.Segments) != 2 {
		t.Fatalf("expected 2 segments, got %d", len(playlist.Segments))
	}

	// Create temp directory
	tmpDir := t.TempDir()
	segDir := filepath.Join(tmpDir, "segments")
	if err := os.MkdirAll(segDir, 0o755); err != nil {
		t.Fatalf("failed to create segment dir: %v", err)
	}

	// Download segments
	result, err := downloader.Download(playlist.Segments, segDir, downloader.Options{
		Parallel:   2,
		NoProgress: true,
		MaxRetries: 1,
	})
	if err != nil {
		t.Fatalf("downloader.Download failed: %v", err)
	}
	if result.FailCount != 0 {
		t.Fatalf("expected 0 failures, got %d", result.FailCount)
	}

	// Verify downloaded files contain PNG-wrapped data
	dl1, _ := os.ReadFile(filepath.Join(segDir, "segment_0001.ts"))
	if !bytes.Equal(dl1, seg1Wrapped) {
		t.Error("downloaded segment 1 does not match PNG-wrapped source")
	}

	// Process segments — should detect and strip PNG wrappers
	outputPath := filepath.Join(tmpDir, "output.ts")
	procResult, err := processor.ProcessSegments(segDir, 2, 2, outputPath)
	if err != nil {
		t.Fatalf("processor.ProcessSegments failed: %v", err)
	}

	if !procResult.PNGDetected {
		t.Error("expected PNG detection for wrapped segments")
	}
	if procResult.StrippedCount != 2 {
		t.Errorf("expected 2 stripped segments, got %d", procResult.StrippedCount)
	}

	// Verify output file exists and is non-empty
	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatalf("output file does not exist: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("output file is empty")
	}

	// Verify output contains only raw TS data (no PNG bytes)
	outputData, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("failed to read output: %v", err)
	}

	expectedTS := append(seg1TS, seg2TS...)
	if !bytes.Equal(outputData, expectedTS) {
		t.Errorf("output size mismatch: expected %d bytes of pure TS data, got %d", len(expectedTS), len(outputData))
	}

	// Double-check: output should NOT start with PNG magic
	if len(outputData) >= 4 && outputData[0] == 0x89 && outputData[1] == 0x50 {
		t.Error("output starts with PNG magic bytes — stripping failed")
	}

	// Output should start with TS sync byte
	if len(outputData) > 0 && outputData[0] != 0x47 {
		t.Errorf("output does not start with TS sync byte 0x47, got 0x%02X", outputData[0])
	}
}
