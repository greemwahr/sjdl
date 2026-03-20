# Technical Spec: sjdl

## Overview

Technical specification for `sjdl`, a Go CLI tool that downloads HLS videos from m3u8 manifest URLs and saves them as MP4 files. This document defines all types, interfaces, algorithms, data flow, concurrency model, and behavioral contracts.

**Companion documents:**
- PRD: `docs/plans/2026-03-20-sjdl-prd.md`
- Implementation Plan: `docs/plans/2026-03-20-sjdl-implementation-plan.md`

---

## Data Types

### `internal/manifest`

```go
// Stream represents a quality level from a master playlist.
type Stream struct {
    Bandwidth  int    // bits per second, from BANDWIDTH attribute
    Resolution string // e.g. "1280x720", from RESOLUTION attribute
    URL        string // absolute URL to the media playlist
}

// Segment represents a single video chunk from a media playlist.
type Segment struct {
    URL      string  // absolute URL to the .ts segment
    Duration float64 // seconds, from #EXTINF tag
}

// Playlist is the parsed result of any m3u8 file.
type Playlist struct {
    IsMaster      bool
    Streams       []Stream  // populated only for master playlists
    Segments      []Segment // populated only for media playlists
    TotalDuration float64   // sum of all segment durations (0 if unavailable)
}
```

### `internal/downloader`

```go
// Options configures download behavior.
type Options struct {
    Parallel   int               // worker count (default: 5)
    Headers    map[string]string // custom HTTP headers
    NoProgress bool              // disable all progress output
    NonTTY     bool              // use line-by-line output instead of animated bar
    MaxRetries int               // per-segment retry limit (default: 3)
}

// Result reports what happened during download.
type Result struct {
    SuccessCount   int   // segments successfully downloaded
    FailCount      int   // segments that permanently failed
    TotalBytes     int64 // total bytes downloaded
    FailedSegments []int // 0-based indices of failed segments
}
```

### `internal/processor`

```go
// ProcessResult reports what happened during segment processing.
type ProcessResult struct {
    PNGDetected   bool // true if any segment had a PNG wrapper
    StrippedCount int  // number of segments that had PNG wrappers stripped
    SkippedCount  int  // missing segments (failed downloads)
}
```

### `internal/merger`

No custom types — wraps ffmpeg/ffprobe CLI calls.

### `internal/progress`

```go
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
```

---

## Package Interfaces

### `internal/manifest`

```go
// Parse takes raw m3u8 content and the manifest's URL (for resolving relative paths).
// Returns a Playlist — caller checks IsMaster to determine what was parsed.
func Parse(content string, manifestURL string) (*Playlist, error)

// SelectQuality picks a stream from the list based on a selector string.
// Accepts: "best", "worst", "720p", "1080p", or "0", "1", "2" (index).
// Returns error if selector doesn't match any stream.
func SelectQuality(streams []Stream, selector string) (Stream, error)

// ValidateDuration returns true if actual is within 10% of expected.
// Returns true if expected <= 0 (unknown duration — skip validation).
func ValidateDuration(expected, actual float64) bool
```

### `internal/downloader`

```go
// Download fetches all segments in parallel and writes them to segDir
// as segment_0001.ts, segment_0002.ts, etc.
// Never returns error for individual segment failures — those are reported in Result.
// Returns error only for unrecoverable issues (e.g. can't create files).
func Download(segments []manifest.Segment, segDir string, opts Options) (*Result, error)

// SegmentFilename returns the filename for a 0-based segment index.
// e.g. index 0 -> "segment_0001.ts"
func SegmentFilename(index int) string
```

### `internal/processor`

```go
// StripPNGWrapper checks data for PNG magic bytes and locates the TS start.
// Returns the TS data portion. If no PNG wrapper, returns original data unchanged.
func StripPNGWrapper(data []byte) []byte

// DetectPNGWrapper checks if data has a PNG wrapper and returns the offset.
// Used for logging/reporting only — StripPNGWrapper handles the actual stripping.
func DetectPNGWrapper(data []byte) (int, bool)

// ProcessSegments reads segments from segDir in parallel, strips PNG wrappers
// per-segment, writes stripped versions to strippedDir, then concatenates
// in order to outputPath.
func ProcessSegments(segDir string, count int, parallel int, outputPath string) (*ProcessResult, error)

// SegmentFilename returns the filename for a 0-based segment index.
func SegmentFilename(index int) string
```

### `internal/merger`

```go
// CheckDependencies verifies ffmpeg and ffprobe are on PATH.
// Returns error with install instructions if missing.
func CheckDependencies() error

// Remux converts inputTS to outputMP4. Tries fast copy first.
// If fast copy fails or duration validation fails, falls back to re-encode.
// If expectedDuration <= 0, duration validation is skipped with a warning.
func Remux(inputTS, outputMP4 string, expectedDuration float64, verbose bool) error

// ProbeDuration returns the duration in seconds of a media file via ffprobe.
func ProbeDuration(filePath string) (float64, error)

// DeriveFilename generates an output filename from the m3u8 URL.
// Skips generic names (playlist, index, master), falls back to sjdl_YYYYMMDD_HHMMSS.
// Extension is .mp4 unless raw is true (.ts).
func DeriveFilename(rawURL string, raw bool) string
```

### `internal/progress`

```go
// NewBar creates a progress bar that writes to writer.
// total is the number of items, width is the bar character width.
// If nonTTY is true, outputs periodic line-by-line updates instead of animated bar.
func NewBar(total, width int, writer io.Writer, nonTTY bool) *Bar

// Update renders the bar at current count with totalBytes downloaded so far.
// Thread-safe. In non-TTY mode, rate-limited to one line per 5 seconds.
func (b *Bar) Update(current int, totalBytes int64)

// Finish prints the completed bar and a trailing newline.
func (b *Bar) Finish()

// FormatBytes formats bytes into human-readable string (B, KB, MB, GB).
func FormatBytes(bytes int64) string

// FormatDuration formats seconds into "Xh Ym Zs" string.
func FormatDuration(seconds float64) string
```

---

## Data Flow

The CLI orchestrator (`cmd/root.go`) drives a linear pipeline. Each stage produces output consumed by the next.

```
┌─────────────┐     raw string      ┌─────────────────┐
│  HTTP fetch  │ ──────────────────> │ manifest.Parse() │
│  (manifest)  │                     └────────┬────────┘
└─────────────┘                               │
                                              │ *Playlist (IsMaster=true)
                                              ▼
                                     ┌─────────────────┐
                                     │ SelectQuality()  │
                                     └────────┬────────┘
                                              │ Stream.URL
                                              ▼
┌─────────────┐     raw string      ┌─────────────────┐
│  HTTP fetch  │ ──────────────────> │ manifest.Parse() │
│  (media)     │                     └────────┬────────┘
└─────────────┘                               │
                                              │ *Playlist (IsMaster=false)
                                              │ .Segments []Segment
                                              ▼
                                     ┌─────────────────┐
                                     │   downloader.    │
                                     │   Download()     │
                                     └────────┬────────┘
                                              │ segment files on disk
                                              │ + Result{SuccessCount, FailedSegments}
                                              ▼
                                     ┌─────────────────┐
                                     │ ProcessSegments  │
                                     │ (parallel strip  │
                                     │  + sequential    │
                                     │  concatenate)    │
                                     └────────┬────────┘
                                              │ combined.ts on disk
                                              ▼
                                   ┌───────────────────┐
                              ┌─── │  --raw flag set?   │
                              │    └───────────────────┘
                              │ yes              │ no
                              ▼                  ▼
                       ┌────────────┐   ┌─────────────────┐
                       │ Move .ts   │   │  merger.Remux()  │
                       │ to output  │   │  (fast copy →    │
                       └────────────┘   │   re-encode      │
                                        │   fallback)      │
                                        └────────┬────────┘
                                                 │ output.mp4
                                                 ▼
                                        ┌─────────────────┐
                                        │  Cleanup tmpDir  │
                                        │  Print summary   │
                                        └─────────────────┘
```

**Key data hand-offs:**
- Manifest content is a raw string — no intermediate file
- Segments are files on disk in a temp directory, named `segment_0001.ts` through `segment_NNNN.ts`
- Stripped segments are written to a `stripped/` subdirectory in the temp directory
- The concatenated `.ts` is a single file in the temp directory
- Only the final output file is written outside the temp directory
- Temp directory is cleaned up on success, interrupt, or error

---

## Concurrency Model

### Segment Download Worker Pool

```
                    ┌──────────┐
                    │ jobs chan │  (buffered, capacity = segment count)
                    └─────┬────┘
                          │
            ┌─────────────┼─────────────┐
            ▼             ▼             ▼
       ┌─────────┐  ┌─────────┐  ┌─────────┐
       │ Worker 1│  │ Worker 2│  │ Worker N│   (N = --parallel flag)
       └────┬────┘  └────┬────┘  └────┬────┘
            │             │             │
            │  each worker:             │
            │  1. receive index from jobs chan
            │  2. HTTP GET segment URL
            │  3. write to segment_NNNN.ts
            │  4. atomic increment counters
            │  5. update progress bar (mutex-protected)
            │  6. loop until jobs chan closed
            │             │             │
            └─────────────┼─────────────┘
                          ▼
                    ┌──────────┐
                    │ wg.Wait()│
                    └──────────┘
```

### PNG Stripping Worker Pool

```
                    ┌──────────────┐
                    │ indices chan  │
                    └──────┬───────┘
                           │
             ┌─────────────┼─────────────┐
             ▼             ▼             ▼
        ┌─────────┐  ┌─────────┐  ┌─────────┐
        │Worker 1 │  │Worker 2 │  │Worker N │
        └────┬────┘  └────┬────┘  └────┬────┘
             │             │             │
             │  each worker:             │
             │  1. read segment file     │
             │  2. StripPNGWrapper()     │
             │  3. write stripped file   │
             │  4. update progress       │
             │             │             │
             └─────────────┼─────────────┘
                           ▼
                    ┌──────────────┐
                    │  wg.Wait()   │
                    └──────┬───────┘
                           ▼
                    ┌──────────────┐
                    │ Sequential   │
                    │ concatenate  │
                    │ (in order)   │
                    └──────────────┘
```

### Thread Safety

| Shared State | Protection | Accessed By |
|---|---|---|
| `totalBytes` | `atomic.Int64` | All download workers (Add), progress bar (Load) |
| `completed` count | `atomic.Int32` | All workers (Add), progress bar (Load) |
| `failedSegments` slice | `sync.Mutex` | All download workers (append) |
| `ProcessResult` counters | `atomic.Int32` | All strip workers |
| Progress bar render | `sync.Mutex` inside `Bar` | All workers via `Update()` |
| Segment files | None needed | Each file written by exactly one worker (index-based partitioning) |

**Retry behavior per download worker:**

```
attempt 0: immediate
attempt 1: sleep 1s
attempt 2: sleep 2s
(give up after 3 attempts, record in failedSegments)
```

Each download worker has its own `http.Client` instance — no shared client, no connection pool contention.

---

## PNG Wrapper Stripping Algorithm

**Per-segment detection, parallelized.**

### Step 1: PNG Detection (per segment)

```
Check bytes[0:4] == [0x89, 0x50, 0x4E, 0x47]
  → No match: return original data unchanged
  → Match: proceed to step 2
```

### Step 2: Scan for MPEG-TS Sync Pattern

Starting at byte offset 4, scan forward:

```
bytes[i] == 0x47 AND bytes[i + 188] == 0x47
```

Where 188 is the MPEG-TS packet size. Two consecutive sync bytes 188 apart confirms valid TS data.

```
Scan range: i = 4 to len(data) - 189
  → Found: strip data[0:i], return data[i:]
  → Not found: return original data unchanged, warn
```

### Visual Example

```
Byte:   0                   120        170                    358
        ├── PNG header ──────┤── 0xFF ──┤── TS packet 1 (188B) ──┤── TS packet 2 ──
        89 50 4E 47 ...      FF FF FF   47 [payload...]          47 [payload...]
                                        ▲
                                        └── strip point (return data from here)
```

### Key Design Decision

Each segment is inspected and stripped independently. This handles the case where different segments (or different streams/CDNs) use different PNG wrapper sizes. The scan cost is negligible (~200-500 bytes scanned per segment vs megabytes of actual data).

---

## Error Types and Propagation

**Error strategy:** No custom error types. Use `fmt.Errorf` with wrapping (`%w`) throughout. Errors propagate up to `cmd/root.go` which prints them and exits with code 1.

### Error Categories

```
FATAL (exit immediately):
├── ffmpeg/ffprobe not found (unless --raw)
├── Manifest URL unreachable
├── Manifest parsing fails (invalid m3u8, no streams in master)
├── Quality selector matches nothing
├── Can't create temp directory
├── All segments failed to download
└── Disk full during write

WARNING (continue, report to user):
├── Individual segment download fails after retries
├── PNG magic detected but no TS sync found in a segment
├── Duration can't be calculated from manifest
├── Duration mismatch after re-encode
└── ffprobe can't read output duration

AUTOMATIC RECOVERY (no user action):
├── Segment download fails → retry up to 3 times
├── Fast copy produces wrong duration → re-encode
└── os.Rename fails across filesystems → fallback to copy
```

### Propagation Path

```
internal package → returns error
       │
       ▼
cmd/root.go run() → returns error
       │
       ▼
cobra → prints error, exits with code 1
```

### Warning Format

```
    Warning: 3 segments failed (skipped): [42, 178, 203]
    Warning: could not verify duration
    Warning: duration still mismatched after re-encode (expected 2491.0s, got 2510.3s)
```

---

## HTTP Client Behavior

### Manifest Fetching (cmd/root.go)

```
Client timeout:  30 seconds
Retries:         None (fail fast — if manifest is unreachable, exit)
Headers:         Custom headers from -H flag applied
Redirect:        Follow (Go default, up to 10 redirects)
```

### Segment Downloading (internal/downloader)

```
Client timeout:  60 seconds per segment
Retries:         3 attempts with exponential backoff (0s, 1s, 2s)
Headers:         Custom headers from -H flag applied to every request
Redirect:        Follow (Go default)
Client scope:    One http.Client per worker goroutine (no shared client)
```

### Response Validation

```
HTTP 200 → success, write body to file
HTTP 4xx → permanent failure, retry (some CDNs return 403 for expired tokens on first try)
HTTP 5xx → transient failure, retry
Network error → transient failure, retry
```

---

## Filename Derivation Algorithm

### Decision Tree

```
URL parseable?
├── No → timestamp fallback
└── Yes → extract last path segment
          ├── Empty → timestamp fallback
          └── Has value → strip extension
                         ├── Generic name → timestamp fallback
                         └── Meaningful name → use it + extension
```

### Generic Names (case-insensitive)

```
playlist, index, master, main, stream, chunklist
```

### Timestamp Fallback Format

```
sjdl_YYYYMMDD_HHMMSS.mp4  (or .ts with --raw)
Example: sjdl_20260320_143022.mp4
```

### Interaction with CLI Flags

```
-o provided:  use exactly as given (no derivation)
-o not given: derive filename using algorithm above
Final path = filepath.Join(dir, filename)
  where dir = -d flag value (default: ".")
```

---

## Output Behavior

### Stream Destinations

| Content | Destination | Reason |
|---|---|---|
| Status messages (`==> Downloading...`) | stderr | Don't pollute piped output |
| Progress bar | stderr | Same |
| Warnings | stderr | Same |
| `--list` quality listing | stdout | So it can be piped/grepped |
| Final summary (`==> Done!`) | stderr | Consistency |
| Errors | stderr | Standard convention |

### TTY Detection

```go
fi, _ := os.Stderr.Stat()
isTTY := fi.Mode()&os.ModeCharDevice != 0
```

### Output Modes

| Condition | Progress Behavior |
|---|---|
| TTY, `--no-progress` not set | Animated bar with `\r` overwrites |
| Non-TTY, `--no-progress` not set | Line-by-line every 5 seconds |
| `--no-progress` set | No progress output at all |

### `--verbose` Flag

Adds detail within each stage, not a separate mode:

```
Without --verbose:
==> Processing segments...
    PNG wrapper detected

With --verbose:
==> Processing segments...
    PNG wrapper detected (offset: 170 bytes)
    Stripped 499 segments, skipped 0
    Concatenated output: 516.2 MB
```

### Exit Codes

```
0 — success
1 — any error (cobra default)
```
