// Package merger provides ffmpeg integration for remuxing/re-encoding
// downloaded TS segments into MP4 (or keeping as TS).
package merger

import (
	"fmt"
	"log"
	"math"
	"net/url"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"
)

// genericNames are filenames that should trigger fallback naming.
var genericNames = map[string]bool{
	"playlist":  true,
	"index":     true,
	"master":    true,
	"main":      true,
	"stream":    true,
	"chunklist": true,
}

// CheckDependencies verifies ffmpeg and ffprobe are on PATH.
// Returns error with install instructions if missing.
func CheckDependencies() error {
	var missing []string
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			missing = append(missing, bin)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf(
			"%s not found on PATH. Install instructions:\n"+
				"  macOS:   brew install ffmpeg\n"+
				"  Ubuntu:  sudo apt install ffmpeg\n"+
				"  Windows: choco install ffmpeg  (or download from https://ffmpeg.org)",
			strings.Join(missing, ", "),
		)
	}
	return nil
}

// buildFastCopyArgs returns ffmpeg args for a fast stream-copy remux.
func buildFastCopyArgs(inputTS, outputMP4 string) []string {
	return []string{"-i", inputTS, "-c", "copy", "-y", outputMP4}
}

// buildReencodeArgs returns ffmpeg args for a full re-encode.
func buildReencodeArgs(inputTS, outputMP4 string) []string {
	return []string{
		"-fflags", "+genpts",
		"-i", inputTS,
		"-c:v", "libx264", "-crf", "18", "-preset", "fast",
		"-c:a", "aac",
		"-y", outputMP4,
	}
}

// Remux converts inputTS to outputMP4. Tries fast copy first.
// If fast copy fails or duration validation fails, falls back to re-encode.
// If expectedDuration <= 0, duration validation is skipped with a warning.
func Remux(inputTS, outputMP4 string, expectedDuration float64, verbose bool) error {
	// Try fast copy first.
	args := buildFastCopyArgs(inputTS, outputMP4)
	if verbose {
		log.Printf("[merger] fast copy: ffmpeg %s", strings.Join(args, " "))
	}

	cmd := exec.Command("ffmpeg", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		if verbose {
			log.Printf("[merger] fast copy failed: %v\n%s", err, out)
		}
		return reencode(inputTS, outputMP4, expectedDuration, verbose)
	}

	// Validate duration if expected is provided.
	if expectedDuration <= 0 {
		if verbose {
			log.Printf("[merger] no expected duration provided, skipping validation")
		}
		return nil
	}

	actual, err := ProbeDuration(outputMP4)
	if err != nil {
		if verbose {
			log.Printf("[merger] could not probe output duration: %v, falling back to re-encode", err)
		}
		return reencode(inputTS, outputMP4, expectedDuration, verbose)
	}

	if !validateDuration(expectedDuration, actual) {
		if verbose {
			log.Printf("[merger] duration mismatch: expected %.1fs, got %.1fs, falling back to re-encode", expectedDuration, actual)
		}
		return reencode(inputTS, outputMP4, expectedDuration, verbose)
	}

	return nil
}

// reencode performs a full re-encode and optionally validates duration.
func reencode(inputTS, outputMP4 string, expectedDuration float64, verbose bool) error {
	args := buildReencodeArgs(inputTS, outputMP4)
	if verbose {
		log.Printf("[merger] re-encode: ffmpeg %s", strings.Join(args, " "))
	}

	cmd := exec.Command("ffmpeg", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg re-encode failed: %w\n%s", err, out)
	}

	// Validate duration after re-encode.
	if expectedDuration > 0 {
		actual, err := ProbeDuration(outputMP4)
		if err != nil {
			log.Printf("[merger] warning: could not probe re-encoded output: %v", err)
		} else if !validateDuration(expectedDuration, actual) {
			log.Printf("[merger] warning: duration mismatch after re-encode: expected %.1fs, got %.1fs (keeping file)", expectedDuration, actual)
		}
	}

	return nil
}

// ProbeDuration returns the duration in seconds of a media file via ffprobe.
func ProbeDuration(filePath string) (float64, error) {
	cmd := exec.Command("ffprobe",
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		filePath,
	)
	out, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("ffprobe failed: %w", err)
	}
	return parseFFprobeDuration(string(out))
}

// parseFFprobeDuration parses the raw output from ffprobe into a float64.
func parseFFprobeDuration(raw string) (float64, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "N/A" {
		return 0, fmt.Errorf("invalid duration: %q", raw)
	}
	d, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("could not parse duration %q: %w", s, err)
	}
	return d, nil
}

// validateDuration checks whether actual duration is within 10% of expected.
func validateDuration(expected, actual float64) bool {
	if expected <= 0 {
		return true
	}
	tolerance := expected * 0.1
	return math.Abs(actual-expected) <= tolerance
}

// DeriveFilename generates an output filename from the m3u8 URL.
// Skips generic names (playlist, index, master, main, stream, chunklist),
// falls back to sjdl_YYYYMMDD_HHMMSS.
// Extension is .mp4 unless raw is true (.ts).
func DeriveFilename(rawURL string, raw bool) string {
	ext := ".mp4"
	if raw {
		ext = ".ts"
	}

	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fallbackName(ext)
	}

	// Get last path segment.
	segment := path.Base(parsed.Path)
	if segment == "" || segment == "." || segment == "/" {
		return fallbackName(ext)
	}

	// Strip file extension.
	if dotIdx := strings.LastIndex(segment, "."); dotIdx > 0 {
		segment = segment[:dotIdx]
	}

	// Check against generic names.
	if segment == "" || genericNames[strings.ToLower(segment)] {
		return fallbackName(ext)
	}

	return segment + ext
}

// fallbackName generates a timestamped fallback filename.
func fallbackName(ext string) string {
	return "sjdl_" + time.Now().Format("20060102_150405") + ext
}
