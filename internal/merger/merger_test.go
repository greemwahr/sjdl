package merger

import (
	"math"
	"testing"
	"time"
)

func TestCheckDependencies(t *testing.T) {
	err := CheckDependencies()
	if err != nil {
		t.Skipf("ffmpeg/ffprobe not installed, skipping: %v", err)
	}
}

func TestBuildFastCopyArgs(t *testing.T) {
	args := buildFastCopyArgs("input.ts", "output.mp4")
	expected := []string{"-i", "input.ts", "-c", "copy", "-y", "output.mp4"}
	if len(args) != len(expected) {
		t.Fatalf("expected %d args, got %d: %v", len(expected), len(args), args)
	}
	for i, arg := range expected {
		if args[i] != arg {
			t.Errorf("arg[%d] = %q, want %q", i, args[i], arg)
		}
	}
}

func TestBuildReencodeArgs(t *testing.T) {
	args := buildReencodeArgs("input.ts", "output.mp4")

	argStr := ""
	for _, a := range args {
		argStr += a + " "
	}

	requiredFlags := []string{"+genpts", "libx264", "18", "fast", "aac", "-y"}
	for _, flag := range requiredFlags {
		found := false
		for _, a := range args {
			if a == flag || a == "-fflags" || a == "+genpts" {
				if a == flag {
					found = true
					break
				}
			}
		}
		if !found {
			t.Errorf("missing required flag/value %q in args: %v", flag, args)
		}
	}

	// Verify -fflags appears before +genpts
	fflagsIdx := -1
	genptsIdx := -1
	for i, a := range args {
		if a == "-fflags" {
			fflagsIdx = i
		}
		if a == "+genpts" {
			genptsIdx = i
		}
	}
	if fflagsIdx < 0 || genptsIdx < 0 || genptsIdx != fflagsIdx+1 {
		t.Errorf("-fflags +genpts not in correct order: %v", args)
	}

	// Verify input and output are present
	if args[len(args)-1] != "output.mp4" {
		t.Errorf("last arg should be output.mp4, got %q", args[len(args)-1])
	}
}

func TestParseFFprobeDuration(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    float64
		wantErr bool
	}{
		{
			name:    "normal duration",
			input:   "2491.5\n",
			want:    2491.5,
			wantErr: false,
		},
		{
			name:    "precise duration",
			input:   "120.003\n",
			want:    120.003,
			wantErr: false,
		},
		{
			name:    "empty string",
			input:   "",
			want:    0,
			wantErr: true,
		},
		{
			name:    "N/A value",
			input:   "N/A\n",
			want:    0,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseFFprobeDuration(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("parseFFprobeDuration(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
				return
			}
			if !tt.wantErr && math.Abs(got-tt.want) > 0.001 {
				t.Errorf("parseFFprobeDuration(%q) = %f, want %f", tt.input, got, tt.want)
			}
		})
	}
}

func TestDeriveFilename(t *testing.T) {
	tests := []struct {
		name   string
		rawURL string
		raw    bool
		want   string // empty means check fallback pattern
	}{
		{
			name:   "meaningful name",
			rawURL: "https://example.com/videos/my-video.m3u8",
			raw:    false,
			want:   "my-video.mp4",
		},
		{
			name:   "meaningful name raw",
			rawURL: "https://example.com/videos/my-video.m3u8",
			raw:    true,
			want:   "my-video.ts",
		},
		{
			name:   "generic playlist",
			rawURL: "https://example.com/videos/playlist.m3u8",
			raw:    false,
			want:   "", // fallback
		},
		{
			name:   "generic index",
			rawURL: "https://example.com/videos/index.m3u8",
			raw:    false,
			want:   "", // fallback
		},
		{
			name:   "generic master",
			rawURL: "https://example.com/videos/master.m3u8",
			raw:    false,
			want:   "", // fallback
		},
		{
			name:   "generic main case-insensitive",
			rawURL: "https://example.com/videos/MAIN.m3u8",
			raw:    false,
			want:   "", // fallback
		},
		{
			name:   "generic stream",
			rawURL: "https://example.com/videos/Stream.m3u8",
			raw:    false,
			want:   "", // fallback
		},
		{
			name:   "generic chunklist",
			rawURL: "https://example.com/videos/chunklist.m3u8",
			raw:    false,
			want:   "", // fallback
		},
		{
			name:   "URL with query params",
			rawURL: "https://example.com/videos/lecture-01.m3u8?token=abc123&exp=999",
			raw:    false,
			want:   "lecture-01.mp4",
		},
		{
			name:   "no path segment",
			rawURL: "https://example.com/",
			raw:    false,
			want:   "", // fallback
		},
	}

	now := time.Now()
	fallbackPrefix := "sjdl_" + now.Format("20060102")

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DeriveFilename(tt.rawURL, tt.raw)
			if tt.want != "" {
				if got != tt.want {
					t.Errorf("DeriveFilename(%q, %v) = %q, want %q", tt.rawURL, tt.raw, got, tt.want)
				}
			} else {
				// Check fallback pattern: sjdl_YYYYMMDD_HHMMSS.mp4
				ext := ".mp4"
				if tt.raw {
					ext = ".ts"
				}
				if len(got) < len(fallbackPrefix) {
					t.Errorf("DeriveFilename(%q, %v) = %q, too short for fallback", tt.rawURL, tt.raw, got)
					return
				}
				if got[:len(fallbackPrefix)] != fallbackPrefix {
					t.Errorf("DeriveFilename(%q, %v) = %q, doesn't start with %q", tt.rawURL, tt.raw, got, fallbackPrefix)
				}
				if got[len(got)-len(ext):] != ext {
					t.Errorf("DeriveFilename(%q, %v) = %q, doesn't end with %q", tt.rawURL, tt.raw, got, ext)
				}
			}
		})
	}
}
