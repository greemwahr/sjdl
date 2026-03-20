Build a CLI tool called `sjdl` written in Go that downloads HLS (HTTP Live Streaming) videos from m3u8 manifest URLs and saves them as MP4 files.

## Core Workflow

1. Download and parse the m3u8 manifest URL
2. If it's a master playlist (contains `#EXT-X-STREAM-INF`), extract all quality levels and either pick the highest bandwidth or let the user choose
3. If it's a media playlist, extract all segment URLs
4. Download all segments in parallel using goroutines (configurable concurrency, default 5)
5. Detect and strip PNG wrappers from segments (see below)
6. Concatenate stripped segments into a single MPEG-TS file
7. Remux to MP4 using ffmpeg (`-c copy` mode, no re-encoding)
8. Validate the output duration matches the expected duration from the manifest
9. If fast copy fails or duration is wrong, fall back to re-encoding with `-fflags +genpts -c:v libx264 -crf 18 -preset fast -c:a aac`
10. Clean up temp files

## Critical: PNG Wrapper Detection and Stripping

Some CDNs (notably TikTok) wrap MPEG-TS video segments in fake PNG images so they can be served through image CDN infrastructure. The segments literally start with a valid 1x1 PNG image, followed by 0xFF padding, followed by the actual MPEG-TS data.

Structure of a wrapped segment:
```
Bytes 0-119:    Valid PNG image (starts with 89 50 4E 47 magic bytes)
Bytes 120-N:    0xFF padding (variable length)  
Bytes N+:       Actual MPEG-TS data (starts with 0x47 sync byte)
```

Detection and stripping logic:
1. Check if the first 4 bytes of the first downloaded segment are `89 50 4E 47` (PNG magic bytes)
2. If PNG detected, scan forward to find two consecutive 0x47 bytes exactly 188 bytes apart (MPEG-TS packet size = 188 bytes, each starting with 0x47 sync byte)
3. The byte offset where this pattern is found is the strip offset
4. Strip that many bytes from the beginning of EVERY segment before concatenating
5. Check the first segment only for the offset, apply it to all segments (assume uniform offset)
6. If no PNG header is detected, concatenate segments as-is (standard MPEG-TS)

## Manifest Parsing

Parse m3u8 playlists according to the HLS spec:

Master playlist example:
```
#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=1280x720
https://example.com/720p.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360
https://example.com/360p.m3u8
```

Media playlist example:
```
#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:5
#EXT-X-MEDIA-SEQUENCE:1
#EXT-X-PLAYLIST-TYPE:VOD
#EXTINF:5.005000,
https://cdn.example.com/segment1.ts
#EXTINF:5.005011,
https://cdn.example.com/segment2.ts
```

Key parsing requirements:
- Extract BANDWIDTH and RESOLUTION from `#EXT-X-STREAM-INF` lines
- Extract segment duration from `#EXTINF` lines (sum all for expected total duration)
- Handle both absolute and relative segment URLs (resolve relative URLs against the manifest base URL)
- Handle both master -> media playlist chain and direct media playlists

## CLI Interface

```
sjdl <url> [flags]

Flags:
  -o, --output <path>        Output file path (default: derived from URL, saved to current directory)
  -d, --dir <path>           Output directory (default: current directory)
  -p, --parallel <n>         Number of parallel downloads (default: 5)
  -q, --quality <selector>   Quality selection: "best", "worst", "720p", "1080p", or index number (default: "best")
  -l, --list                 List available qualities and exit
  -v, --verbose              Show detailed progress
  -h, --help                 Show help
```

Example usage:
```
sjdl https://example.com/master.m3u8
sjdl https://example.com/master.m3u8 -o movie.mp4 -p 10
sjdl https://example.com/master.m3u8 -q 720p -d ~/Videos
sjdl https://example.com/master.m3u8 --list
```

## Parallel Download Implementation

- Use a worker pool pattern with configurable number of goroutines
- Each segment gets a numbered filename (segment_0001.ts, segment_0002.ts, etc.) to maintain order
- Show a progress bar during download: `Downloading: [####------] 250/499 (50%) 8.2 MB/s`
- Track total bytes downloaded and calculate speed
- Handle HTTP errors with retry logic (3 retries with exponential backoff)
- Segments may have signed, expiring URLs so download should be fast

## Output and Progress Display

Show clear, formatted output at each stage:
```
==> Downloading manifest...
    Master playlist: 3 quality levels found
    Selected: 1280x720 @ 2.0 Mbps
    Expected duration: 41m 31s
    
==> Downloading 499 segments (5 in parallel)...
    [########--------------------------------] 102/499 (20%) 12.3 MB/s ETA: 45s

==> Processing segments...
    PNG wrapper detected (stripping 205 bytes per segment)
    [########################################] 499/499 (100%)
    
==> Converting to MP4...
    Fast copy: success
    
==> Done!
    File: ~/Videos/movie.mp4
    Duration: 41:30
    Size: 516.5 MB
```

## Dependencies

- Use `cobra` for CLI framework
- Use standard library `net/http` for downloads (no external HTTP libraries needed)
- Require `ffmpeg` and `ffprobe` as external dependencies (check for them at startup)
- Use standard library for everything else (no need for m3u8 parsing libraries, implement it directly)

## Error Handling

- Check that ffmpeg and ffprobe are installed at startup, show install instructions if missing
- Validate the manifest URL is accessible before proceeding
- Handle segment download failures with retries
- If a segment permanently fails, show which segment and allow partial output
- Validate output file duration against expected duration (within 10% tolerance)
- If fast copy produces wrong duration, automatically fall back to re-encoding
- Show clear error messages, not raw ffmpeg output

## Project Structure

```
sjdl/
├── main.go
├── go.mod
├── go.sum
├── cmd/
│   └── root.go              # CLI setup with cobra
├── internal/
│   ├── manifest/
│   │   └── parser.go        # M3U8 parsing (master + media playlists)
│   ├── downloader/
│   │   └── downloader.go    # Parallel segment downloader with progress
│   ├── processor/
│   │   └── processor.go     # PNG detection, stripping, concatenation
│   ├── merger/
│   │   └── merger.go        # ffmpeg integration (copy + re-encode fallback)
│   └── progress/
│       └── progress.go      # Progress bar rendering
└── README.md
```

## Testing

Write tests for:
- M3U8 master playlist parsing
- M3U8 media playlist parsing  
- Relative URL resolution
- PNG wrapper detection (test with both PNG-wrapped and standard TS segments)
- MPEG-TS sync byte finding algorithm
- Duration calculation from EXTINF values
- Duration validation (within 10% check)
