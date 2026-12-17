package share

import (
	"context"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

// tone writes seconds of a sine at hz to a file ffmpeg can read.
func tone(t *testing.T, hz int, seconds float64) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	path := filepath.Join(t.TempDir(), "tone.wav")
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i",
		"sine=frequency=" + strconv.Itoa(hz) + ":duration=" + strconv.FormatFloat(seconds, 'f', 1, 64), path}
	if err := ffmpeg(context.Background(), args, nil); err != nil {
		t.Fatal(err)
	}
	return path
}

// A pure tone lights the band it falls in brightest, so the bars follow
// the music and not noise.
func TestSpectrumFindsATone(t *testing.T) {
	pcm := filepath.Join(t.TempDir(), "clip.pcm")
	if err := cutAudio(context.Background(), Audio{URL: tone(t, 440, 4)}, 2, pcm); err != nil {
		t.Fatal(err)
	}
	levels, err := spectrum(pcm, 30, 60)
	if err != nil {
		t.Fatal(err)
	}
	frame := levels[30]
	loudest := 0
	for band := range frame {
		if frame[band] > frame[loudest] {
			loudest = band
		}
	}
	low := 50 * math.Pow(14000.0/50, float64(loudest)/audioBands)
	high := 50 * math.Pow(14000.0/50, float64(loudest+1)/audioBands)
	if low > 440 || high < 440 {
		t.Fatalf("loudest band %d covers %.0f to %.0f Hz, want 440 Hz in it", loudest, low, high)
	}
}

// A downloaded song comes as a file:// URL with its spaces and brackets
// escaped, which ffmpeg cannot open as given.
func TestCutAudioReadsADownloadURL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Kendrick Lamar")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	song := filepath.Join(dir, "Not Like Us [phLb_SoPBlA].wav")
	if err := os.Rename(tone(t, 440, 3), song); err != nil {
		t.Fatal(err)
	}
	link := (&url.URL{Scheme: "file", Path: song}).String()
	pcm := filepath.Join(t.TempDir(), "clip.pcm")
	if err := cutAudio(context.Background(), Audio{URL: link}, 1, pcm); err != nil {
		t.Fatalf("cut %s: %v", link, err)
	}
}

// A video made with the song's audio carries it, for the whole 12 s.
func TestVideoCarriesSound(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes a full video")
	}
	source := tone(t, 220, 20)
	path := filepath.Join(t.TempDir(), "card.mp4")
	card := Card{look.CardLook{Style: look.CardLyrics}, look.CardSquare, testSong, look.NewCardArt(testCover(t)), testDesign, &Audio{URL: source, Start: 3}}
	if err := Save(context.Background(), path, Video, card, nil); err != nil {
		if strings.Contains(err.Error(), "renderer") {
			t.Skipf("no GPU for headless rendering: %v", err)
		}
		t.Fatal(err)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_type:format=duration", "-of", "csv=p=0", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	report := string(out)
	if !strings.Contains(report, "audio") {
		t.Fatalf("video has no audio stream: %q", report)
	}
	lines := strings.Fields(report)
	duration, _ := strconv.ParseFloat(lines[len(lines)-1], 64)
	if math.Abs(duration-videoSeconds.Seconds()) > .2 {
		t.Fatalf("video runs %.2f s, want %.0f", duration, videoSeconds.Seconds())
	}
}
