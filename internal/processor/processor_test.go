package processor

import (
	"os"
	"path/filepath"
	"testing"
)

// Helper: build fake PNG-wrapped TS data with a given padding size between PNG header and TS start.
func makePNGWrappedTS(paddingSize int) []byte {
	// PNG magic bytes
	pngMagic := []byte{0x89, 0x50, 0x4E, 0x47}
	// Padding (arbitrary non-0x47 bytes)
	padding := make([]byte, paddingSize)
	for i := range padding {
		padding[i] = 0xAA
	}
	// Fake TS data: two sync bytes 188 apart, then some trailing data
	tsData := make([]byte, 400)
	tsData[0] = 0x47   // first sync byte
	tsData[188] = 0x47 // second sync byte at offset 188
	for i := 1; i < 188; i++ {
		tsData[i] = 0xBB
	}
	for i := 189; i < 400; i++ {
		tsData[i] = 0xCC
	}

	var data []byte
	data = append(data, pngMagic...)
	data = append(data, padding...)
	data = append(data, tsData...)
	return data
}

// Helper: build standard TS data (no PNG wrapper).
func makeStandardTS() []byte {
	tsData := make([]byte, 400)
	tsData[0] = 0x47
	tsData[188] = 0x47
	for i := 1; i < 188; i++ {
		tsData[i] = 0xDD
	}
	for i := 189; i < 400; i++ {
		tsData[i] = 0xEE
	}
	return tsData
}

// Test 1: DetectPNGWrapper with PNG-wrapped data (verify correct offset)
func TestDetectPNGWrapper_WithPNGWrappedData(t *testing.T) {
	paddingSize := 50
	data := makePNGWrappedTS(paddingSize)
	offset, found := DetectPNGWrapper(data)
	if !found {
		t.Fatal("expected PNG wrapper to be detected")
	}
	expectedOffset := 4 + paddingSize // PNG magic (4) + padding
	if offset != expectedOffset {
		t.Fatalf("expected offset %d, got %d", expectedOffset, offset)
	}
	if data[offset] != 0x47 {
		t.Fatalf("expected byte at offset to be 0x47, got 0x%02X", data[offset])
	}
}

// Test 2: DetectPNGWrapper with standard TS data (no PNG detected)
func TestDetectPNGWrapper_StandardTS(t *testing.T) {
	data := makeStandardTS()
	offset, found := DetectPNGWrapper(data)
	if found {
		t.Fatal("expected no PNG wrapper detected for standard TS data")
	}
	if offset != 0 {
		t.Fatalf("expected offset 0, got %d", offset)
	}
}

// Test 3: DetectPNGWrapper — PNG header but no TS sync bytes
func TestDetectPNGWrapper_PNGHeaderNoTSSyncBytes(t *testing.T) {
	data := []byte{0x89, 0x50, 0x4E, 0x47}
	// Add some data that doesn't have TS sync pattern
	filler := make([]byte, 500)
	for i := range filler {
		filler[i] = 0xAA
	}
	data = append(data, filler...)

	offset, found := DetectPNGWrapper(data)
	if found {
		t.Fatal("expected no TS sync bytes detected")
	}
	if offset != 0 {
		t.Fatalf("expected offset 0, got %d", offset)
	}
}

// Test 4: StripPNGWrapper — strips PNG wrapper, returns TS data starting with 0x47
func TestStripPNGWrapper_StripsPNGWrapper(t *testing.T) {
	paddingSize := 30
	data := makePNGWrappedTS(paddingSize)
	stripped := StripPNGWrapper(data)
	if stripped[0] != 0x47 {
		t.Fatalf("expected stripped data to start with 0x47, got 0x%02X", stripped[0])
	}
	expectedLen := 400 // the TS portion
	if len(stripped) != expectedLen {
		t.Fatalf("expected stripped length %d, got %d", expectedLen, len(stripped))
	}
}

// Test 5: StripPNGWrapper — returns non-PNG data unchanged
func TestStripPNGWrapper_NonPNGUnchanged(t *testing.T) {
	data := makeStandardTS()
	stripped := StripPNGWrapper(data)
	if len(stripped) != len(data) {
		t.Fatalf("expected same length %d, got %d", len(data), len(stripped))
	}
	for i := range data {
		if stripped[i] != data[i] {
			t.Fatalf("data differs at index %d", i)
		}
	}
}

// Test 6: StripPNGWrapper — variable offsets across segments (different padding sizes)
func TestStripPNGWrapper_VariableOffsets(t *testing.T) {
	paddings := []int{0, 10, 100, 250}
	for _, pad := range paddings {
		data := makePNGWrappedTS(pad)
		stripped := StripPNGWrapper(data)
		if stripped[0] != 0x47 {
			t.Fatalf("padding=%d: expected stripped data to start with 0x47, got 0x%02X", pad, stripped[0])
		}
		if len(stripped) != 400 {
			t.Fatalf("padding=%d: expected stripped length 400, got %d", pad, len(stripped))
		}
	}
}

// Test 7: ProcessSegments — PNG-wrapped segments with varying wrapper sizes
func TestProcessSegments_PNGWrappedSegments(t *testing.T) {
	tmpDir := t.TempDir()
	segDir := filepath.Join(tmpDir, "segments")
	if err := os.MkdirAll(segDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(tmpDir, "output.ts")

	// Write 3 segments with different padding sizes
	paddings := []int{20, 50, 100}
	for i, pad := range paddings {
		data := makePNGWrappedTS(pad)
		fname := filepath.Join(segDir, SegmentFilename(i))
		if err := os.WriteFile(fname, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := ProcessSegments(segDir, 3, 2, outputPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.PNGDetected {
		t.Fatal("expected PNGDetected to be true")
	}
	if result.StrippedCount != 3 {
		t.Fatalf("expected StrippedCount 3, got %d", result.StrippedCount)
	}
	if result.SkippedCount != 0 {
		t.Fatalf("expected SkippedCount 0, got %d", result.SkippedCount)
	}

	// Verify output file exists and has correct size (3 * 400 bytes of TS data)
	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatalf("output file not found: %v", err)
	}
	if info.Size() != int64(3*400) {
		t.Fatalf("expected output size %d, got %d", 3*400, info.Size())
	}

	// Verify output starts with 0x47
	outData, _ := os.ReadFile(outputPath)
	if outData[0] != 0x47 {
		t.Fatalf("expected output to start with 0x47, got 0x%02X", outData[0])
	}
}

// Test 8: ProcessSegments — standard TS segments (no wrapper)
func TestProcessSegments_StandardTSSegments(t *testing.T) {
	tmpDir := t.TempDir()
	segDir := filepath.Join(tmpDir, "segments")
	if err := os.MkdirAll(segDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(tmpDir, "output.ts")

	for i := 0; i < 3; i++ {
		data := makeStandardTS()
		fname := filepath.Join(segDir, SegmentFilename(i))
		if err := os.WriteFile(fname, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := ProcessSegments(segDir, 3, 2, outputPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.PNGDetected {
		t.Fatal("expected PNGDetected to be false")
	}
	if result.StrippedCount != 0 {
		t.Fatalf("expected StrippedCount 0, got %d", result.StrippedCount)
	}

	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatalf("output file not found: %v", err)
	}
	if info.Size() != int64(3*400) {
		t.Fatalf("expected output size %d, got %d", 3*400, info.Size())
	}
}

// Test 9: ProcessSegments — missing segments (skipped correctly)
func TestProcessSegments_MissingSegments(t *testing.T) {
	tmpDir := t.TempDir()
	segDir := filepath.Join(tmpDir, "segments")
	if err := os.MkdirAll(segDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(tmpDir, "output.ts")

	// Write only segment 0 and 2, skip 1
	for _, i := range []int{0, 2} {
		data := makeStandardTS()
		fname := filepath.Join(segDir, SegmentFilename(i))
		if err := os.WriteFile(fname, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := ProcessSegments(segDir, 3, 2, outputPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.SkippedCount != 1 {
		t.Fatalf("expected SkippedCount 1, got %d", result.SkippedCount)
	}

	// Output should only contain 2 segments
	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatalf("output file not found: %v", err)
	}
	if info.Size() != int64(2*400) {
		t.Fatalf("expected output size %d, got %d", 2*400, info.Size())
	}
}

// Test 10: SegmentFilename — correct naming
func TestSegmentFilename(t *testing.T) {
	tests := []struct {
		index    int
		expected string
	}{
		{0, "segment_0001.ts"},
		{1, "segment_0002.ts"},
		{9, "segment_0010.ts"},
		{99, "segment_0100.ts"},
		{999, "segment_1000.ts"},
	}
	for _, tc := range tests {
		got := SegmentFilename(tc.index)
		if got != tc.expected {
			t.Errorf("SegmentFilename(%d) = %q, want %q", tc.index, got, tc.expected)
		}
	}
}
