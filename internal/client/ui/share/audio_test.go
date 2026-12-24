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

// decoded is the song at source, all of it in.
func decoded(t *testing.T, source string) *Sound {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	sound, err := OpenSound(Stream{URL: source}, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sound.Close)
	<-sound.ended
	if _, err := sound.Ended(); err != nil {
		t.Fatalf("read %s: %v", source, err)
	}
	return sound
}

// A pure tone lights the band it falls in brightest, so the bars follow
// the music and not noise.
func TestSpectrumFindsATone(t *testing.T) {
	levels, err := decoded(t, tone(t, 440, 4)).Audio(0).spectrum(30, 60)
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
func TestSoundReadsADownloadURL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Kendrick Lamar")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	song := filepath.Join(dir, "Not Like Us [phLb_SoPBlA].wav")
	if err := os.Rename(tone(t, 440, 3), song); err != nil {
		t.Fatal(err)
	}
	link := (&url.URL{Scheme: "file", Path: song}).String()
	if in := decoded(t, link).Seconds(); math.Abs(in-3) > .05 {
		t.Fatalf("%s: %.2f s came in, want 3", link, in)
	}
}

// A video made with the song's audio carries it, for the whole 12 s.
func TestVideoCarriesSound(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes a full video")
	}
	source := tone(t, 220, 20)
	path := filepath.Join(t.TempDir(), "card.mp4")
	card := Card{look.CardLook{Style: look.CardLyrics}, look.CardSquare, testSong, look.NewCardArt(testCover(t)), testDesign, decoded(t, source).Audio(3)}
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
	if math.Abs(duration-look.CardLoop.Seconds()) > .2 {
		t.Fatalf("video runs %.2f s, want %.0f", duration, look.CardLoop.Seconds())
	}
}

// A video's sound lines up with its frames: a beat 5 s into the song, cut
// from 3 s, is heard 2 s into the video, which is when the frame for 5 s
// is shown. Downloads are Opus, whose seek and pre-skip can shift it.
func TestVideoSoundLinesUpWithFrames(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes a full video")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	for _, ext := range []string{".wav", ".opus"} {
		source := filepath.Join(t.TempDir(), "beat"+ext)
		args := []string{"-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i",
			"sine=frequency=1000:duration=0.15,adelay=5000|5000,apad=whole_dur=20", "-ac", "2", source}
		if err := ffmpeg(context.Background(), args, nil); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "card.mp4")
		card := Card{look.CardLook{Style: look.CardLyrics}, look.CardSquare, loopSong, look.NewCardArt(nil), testDesign, decoded(t, source).Audio(3)}
		if err := Save(context.Background(), path, Video, card, nil); err != nil {
			if strings.Contains(err.Error(), "renderer") {
				t.Skipf("no GPU for headless rendering: %v", err)
			}
			t.Fatal(err)
		}
		pcm := filepath.Join(t.TempDir(), "out.pcm")
		if err := ffmpeg(context.Background(), []string{"-hide_banner", "-loglevel", "error", "-y", "-i", path, "-vn", "-ac", "1", "-ar", "48000", "-f", "s16le", pcm}, nil); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(pcm)
		if err != nil {
			t.Fatal(err)
		}
		onset := -1.0
		for i := 0; i+1 < len(raw); i += 2 {
			if v := int16(raw[i]) | int16(raw[i+1])<<8; v > 1000 || v < -1000 {
				onset = float64(i/2) / 48000
				break
			}
		}
		if math.Abs(onset-2) > .03 {
			t.Fatalf("%s: the beat is heard %.3f s into the video, want 2.000", ext, onset)
		}
	}
}
