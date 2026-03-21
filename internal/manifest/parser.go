// Package manifest provides parsing for HLS m3u8 playlists.
package manifest

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
)

// Stream represents a variant stream in a master playlist.
type Stream struct {
	Bandwidth  int
	Resolution string
	URL        string
}

// Segment represents a media segment in a media playlist.
type Segment struct {
	URL      string
	Duration float64
}

// Playlist represents a parsed m3u8 playlist, either master or media.
type Playlist struct {
	IsMaster      bool
	Streams       []Stream
	Segments      []Segment
	TotalDuration float64
}

// Parse parses m3u8 content and resolves relative URLs against manifestURL.
func Parse(content string, manifestURL string) (*Playlist, error) {
	baseURL, err := url.Parse(manifestURL)
	if err != nil {
		return nil, fmt.Errorf("invalid manifest URL: %w", err)
	}

	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "#EXTM3U" {
		return nil, fmt.Errorf("invalid m3u8: missing #EXTM3U header")
	}

	// Detect master vs media playlist
	isMaster := false
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "#EXT-X-STREAM-INF:") {
			isMaster = true
			break
		}
	}

	playlist := &Playlist{IsMaster: isMaster}

	if isMaster {
		parseMaster(lines, baseURL, playlist)
	} else {
		parseMedia(lines, baseURL, playlist)
	}

	return playlist, nil
}

func parseMaster(lines []string, baseURL *url.URL, playlist *Playlist) {
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			continue
		}

		attrs := line[len("#EXT-X-STREAM-INF:"):]
		stream := Stream{}
		stream.Bandwidth = parseAttrInt(attrs, "BANDWIDTH")
		stream.Resolution = parseAttrString(attrs, "RESOLUTION")

		// Next non-empty, non-comment line is the URL
		if i+1 < len(lines) {
			uri := strings.TrimSpace(lines[i+1])
			stream.URL = resolveURL(baseURL, uri)
			i++
		}

		playlist.Streams = append(playlist.Streams, stream)
	}
}

func parseMedia(lines []string, baseURL *url.URL, playlist *Playlist) {
	var totalDuration float64

	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "#EXTINF:") {
			continue
		}

		// Parse duration from #EXTINF:duration,
		durationStr := line[len("#EXTINF:"):]
		if idx := strings.Index(durationStr, ","); idx >= 0 {
			durationStr = durationStr[:idx]
		}
		duration, _ := strconv.ParseFloat(strings.TrimSpace(durationStr), 64)

		// Next line is the segment URL
		if i+1 < len(lines) {
			uri := strings.TrimSpace(lines[i+1])
			seg := Segment{
				URL:      resolveURL(baseURL, uri),
				Duration: duration,
			}
			totalDuration += duration
			playlist.Segments = append(playlist.Segments, seg)
			i++
		}
	}

	playlist.TotalDuration = totalDuration
}

// resolveURL resolves a potentially relative URI against a base URL.
func resolveURL(baseURL *url.URL, uri string) string {
	ref, err := url.Parse(uri)
	if err != nil {
		return uri
	}
	return baseURL.ResolveReference(ref).String()
}

// parseAttrInt extracts an integer attribute value from an HLS attribute list.
func parseAttrInt(attrs, key string) int {
	val := parseAttrString(attrs, key)
	if val == "" {
		return 0
	}
	n, _ := strconv.Atoi(val)
	return n
}

// parseAttrString extracts a string attribute value from an HLS attribute list.
func parseAttrString(attrs, key string) string {
	// Search for key= in the attribute string
	search := key + "="
	idx := strings.Index(attrs, search)
	if idx < 0 {
		return ""
	}
	val := attrs[idx+len(search):]

	// Handle quoted values
	if len(val) > 0 && val[0] == '"' {
		end := strings.Index(val[1:], "\"")
		if end >= 0 {
			return val[1 : end+1]
		}
		return val[1:]
	}

	// Unquoted: read until comma or end
	if end := strings.Index(val, ","); end >= 0 {
		return val[:end]
	}
	return val
}

// SelectQuality selects a stream based on a quality selector.
// Supported selectors: "best", "worst", resolution shorthand like "720p" or "1080p",
// or a numeric index into the streams slice.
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
	}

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

	// Try numeric index
	if idx, err := strconv.Atoi(selector); err == nil {
		if idx < 0 || idx >= len(streams) {
			return Stream{}, fmt.Errorf("stream index %d out of range (0-%d)", idx, len(streams)-1)
		}
		return streams[idx], nil
	}

	return Stream{}, fmt.Errorf("unknown quality selector: %s", selector)
}

// ValidateDuration checks whether actual duration is within 10% of expected.
// Returns true if expected <= 0 (no validation possible).
func ValidateDuration(expected, actual float64) bool {
	if expected <= 0 {
		return true
	}
	tolerance := expected * 0.1
	return math.Abs(actual-expected) <= tolerance
}
