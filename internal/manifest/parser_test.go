package manifest

import (
	"math"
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
	if math.Abs(playlist.TotalDuration-expectedTotal) > 1e-6 {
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
		{100.0, 100.0, true},
		{100.0, 95.0, true},
		{100.0, 89.0, false},
		{100.0, 111.0, false},
		{100.0, 110.0, true},
		{0, 50.0, true},
	}

	for _, tt := range tests {
		result := ValidateDuration(tt.expected, tt.actual)
		if result != tt.valid {
			t.Errorf("ValidateDuration(%f, %f) = %v, want %v", tt.expected, tt.actual, result, tt.valid)
		}
	}
}
