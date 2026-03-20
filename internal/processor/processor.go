// Package processor provides per-segment PNG wrapper detection and stripping
// for HLS video segments, with parallel processing support.
package processor

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

// ProcessResult holds the outcome of processing a batch of segments.
type ProcessResult struct {
	PNGDetected   bool // true if any segment had a PNG wrapper
	StrippedCount int  // number of segments that had PNG wrappers stripped
	SkippedCount  int  // missing segments (failed downloads)
}

// pngMagic is the first 4 bytes of any PNG file.
var pngMagic = []byte{0x89, 0x50, 0x4E, 0x47}

// tsSyncByte is the MPEG-TS synchronization byte.
const tsSyncByte = 0x47

// tsPacketSize is the standard MPEG-TS packet size.
const tsPacketSize = 188

// DetectPNGWrapper checks if data starts with PNG magic bytes and locates
// the MPEG-TS start offset. Returns (offset, true) if found, (0, false) otherwise.
func DetectPNGWrapper(data []byte) (int, bool) {
	if len(data) < 4 {
		return 0, false
	}
	// Check PNG magic
	for i := 0; i < 4; i++ {
		if data[i] != pngMagic[i] {
			return 0, false
		}
	}
	// Scan for TS sync pattern: byte[i] == 0x47 && byte[i+188] == 0x47
	for i := 4; i+tsPacketSize < len(data); i++ {
		if data[i] == tsSyncByte && data[i+tsPacketSize] == tsSyncByte {
			return i, true
		}
	}
	return 0, false
}

// StripPNGWrapper checks data for PNG magic bytes and locates the TS start.
// Returns the TS data portion. If no PNG wrapper, returns original data unchanged.
func StripPNGWrapper(data []byte) []byte {
	offset, found := DetectPNGWrapper(data)
	if !found {
		return data
	}
	return data[offset:]
}

// SegmentFilename returns the filename for a 0-based segment index.
// e.g. index 0 -> "segment_0001.ts"
func SegmentFilename(index int) string {
	return fmt.Sprintf("segment_%04d.ts", index+1)
}

// ProcessSegments reads segments from segDir in parallel, strips PNG wrappers
// per-segment, writes stripped versions to stripped/ subdirectory, then
// concatenates in order to outputPath.
func ProcessSegments(segDir string, count int, parallel int, outputPath string) (*ProcessResult, error) {
	strippedDir := filepath.Join(segDir, "stripped")
	if err := os.MkdirAll(strippedDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating stripped directory: %w", err)
	}

	var pngDetected atomic.Bool
	var strippedCount atomic.Int64
	var skippedCount atomic.Int64

	// Phase 1: parallel strip
	var wg sync.WaitGroup
	sem := make(chan struct{}, parallel)

	for i := 0; i < count; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int) {
			defer wg.Done()
			defer func() { <-sem }()

			fname := SegmentFilename(idx)
			srcPath := filepath.Join(segDir, fname)
			dstPath := filepath.Join(strippedDir, fname)

			data, err := os.ReadFile(srcPath)
			if err != nil {
				if os.IsNotExist(err) {
					skippedCount.Add(1)
					return
				}
				log.Printf("warning: failed to read segment %s: %v", fname, err)
				skippedCount.Add(1)
				return
			}

			stripped := StripPNGWrapper(data)
			if len(stripped) < len(data) {
				pngDetected.Store(true)
				strippedCount.Add(1)
			}

			if err := os.WriteFile(dstPath, stripped, 0o644); err != nil {
				log.Printf("warning: failed to write stripped segment %s: %v", fname, err)
			}
		}(i)
	}
	wg.Wait()

	// Phase 2: sequential concatenation
	outFile, err := os.Create(outputPath)
	if err != nil {
		return nil, fmt.Errorf("creating output file: %w", err)
	}
	defer outFile.Close()

	for i := 0; i < count; i++ {
		fname := SegmentFilename(i)
		srcPath := filepath.Join(strippedDir, fname)

		f, err := os.Open(srcPath)
		if err != nil {
			// Missing (skipped) segment — no stripped file was written
			continue
		}
		if _, err := io.Copy(outFile, f); err != nil {
			f.Close()
			return nil, fmt.Errorf("concatenating segment %s: %w", fname, err)
		}
		f.Close()
	}

	return &ProcessResult{
		PNGDetected:   pngDetected.Load(),
		StrippedCount: int(strippedCount.Load()),
		SkippedCount:  int(skippedCount.Load()),
	}, nil
}
