package share

import (
	"context"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

// testCover is a stand-in cover with real colour in it; set
// RYOTUNES_CARD_COVER to draw from a real one.
func testCover(t *testing.T) image.Image {
	if path := os.Getenv("RYOTUNES_CARD_COVER"); path != "" {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		img, _, err := image.Decode(file)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	img := image.NewNRGBA(image.Rect(0, 0, 400, 400))
	for y := range 400 {
		for x := range 400 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(200 - y/3), G: uint8(40 + x/4), B: uint8(120 + y/4), A: 255})
		}
	}
	return img
}

// testDesign is the style the cards are drawn in: RYOTUNES_CARD_DESIGN
// names one, Material when unset.
var testDesign = func() design.Style {
	if style, ok := design.Parse(os.Getenv("RYOTUNES_CARD_DESIGN")); ok {
		return style
	}
	return design.Material
}()

var testSong = look.CardSong{
	Title: "Midnight on the Overpass", Artists: "Lumen Drift",
	Position: 74, Duration: 228, Plays: 14, Serial: 427,
	Lines: []look.CardLine{
		{Text: "we were never lost, just early for the light", Start: 72.5},
		{Text: "counting every streetlamp like it owed us something", Start: 75.8},
		{Text: "you said the city hums in a key only we know", Start: 79.4},
		{Text: "so we sang it back until the morning came", Start: 83.1},
		{Text: "and the overpass held its breath for us", Start: 86.6},
	},
}

// loopSong has no lyric: a sung lyric runs on with the song and does not
// loop, everything else on a card does.
var loopSong = func() look.CardSong {
	song := testSong
	song.Lines = nil
	return song
}()

// Every shape draws at its size, with the cover's light in it rather than
// a blank or black frame. RYOTUNES_CARD_OUT keeps the renders to look at.
func TestCardsDrawEveryFormat(t *testing.T) {
	cover := testCover(t)
	art := look.NewCardArt(cover)
	out := os.Getenv("RYOTUNES_CARD_OUT")
	for _, style := range look.CardStyles {
		for _, format := range look.CardFormats {
			var got *image.RGBA
			err := Frames(context.Background(), Card{look.CardLook{Style: style}, format, testSong, art, testDesign, nil}, 1, 1, true, func(img *image.RGBA) error {
				got = img
				return nil
			})
			if err != nil {
				if strings.Contains(err.Error(), "renderer") {
					t.Skipf("no GPU for headless rendering: %v", err)
				}
				t.Fatal(err)
			}
			if got.Rect.Size() != format.Size() {
				t.Fatalf("%s: size %v, want %v", format.Name(), got.Rect.Size(), format.Size())
			}
			if lit := litShare(got); lit < .02 {
				t.Fatalf("%s: only %.3f of the card is lit", format.Name(), lit)
			}
			if out != "" {
				name := strings.ReplaceAll(strings.ToLower(style.Name()+"-"+format.Name()), " ", "-")
				file, err := os.Create(filepath.Join(out, name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				_ = png.Encode(file, got)
				_ = file.Close()
			}
		}
	}
}

// A moving card's last frame runs into its first: the crossfade leaves no
// jump at the seam bigger than the motion between two neighbouring frames.
func TestMovingCardLoopsWithoutSeam(t *testing.T) {
	if testing.Short() {
		t.Skip("draws a whole loop")
	}
	art := look.NewCardArt(testCover(t))
	for _, style := range look.CardStyles {
		var frames []*image.RGBA
		err := Frames(context.Background(), Card{look.CardLook{Style: style}, look.CardSquare, loopSong, art, testDesign, nil}, .25, 15, false, func(img *image.RGBA) error {
			frames = append(frames, img)
			return nil
		})
		if err != nil {
			if strings.Contains(err.Error(), "renderer") {
				t.Skipf("no GPU for headless rendering: %v", err)
			}
			t.Fatal(err)
		}
		seam := difference(frames[len(frames)-1], frames[0])
		step := 0.0
		for i := 1; i < len(frames); i++ {
			step = max(step, difference(frames[i-1], frames[i]))
		}
		if seam > step*1.5+1 {
			t.Fatalf("%s: seam jumps %.2f, frames step at most %.2f", style.Name(), seam, step)
		}
	}
}

// Frames drawn together in one atlas come out the same as frames drawn
// alone: a cell offset wrong by a pixel shifts or crops every frame.
func TestAtlasFramesMatchSingleFrames(t *testing.T) {
	card := Card{look.CardLook{Style: look.CardLyrics}, look.CardWide, testSong, look.NewCardArt(testCover(t)), testDesign, nil}
	moments := []time.Duration{0, time.Second, 2 * time.Second, 3 * time.Second, 4 * time.Second}
	batch, err := newRenderer(card, .25, len(moments))
	if err != nil {
		t.Skipf("no GPU for headless rendering: %v", err)
	}
	defer batch.window.Release()
	if batch.cols*batch.rows < 2 {
		t.Fatalf("atlas holds %d frames, want several", batch.cols*batch.rows)
	}
	together, err := batch.draw(moments)
	if err != nil {
		t.Fatal(err)
	}
	single, err := newRenderer(card, .25, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer single.window.Release()
	for i, at := range moments {
		alone, err := single.draw([]time.Duration{at})
		if err != nil {
			t.Fatal(err)
		}
		if d := difference(together[i], alone[0]); d > .5 {
			t.Fatalf("frame %d differs by %.2f drawn in the atlas", i, d)
		}
	}
}

func litShare(img *image.RGBA) float64 {
	lit := 0
	for i := 0; i+3 < len(img.Pix); i += 4 {
		if int(img.Pix[i])+int(img.Pix[i+1])+int(img.Pix[i+2]) > 120 {
			lit++
		}
	}
	return float64(lit) / float64(len(img.Pix)/4)
}

func difference(a, b *image.RGBA) float64 {
	total := 0
	for i := range a.Pix {
		d := int(a.Pix[i]) - int(b.Pix[i])
		if d < 0 {
			d = -d
		}
		total += d
	}
	return float64(total) / float64(len(a.Pix))
}

// RYOTUNES_CARD_SAVE writes a moving story and square, as video and GIF,
// for looking at; it is not part of the suite.
func TestSaveMovingCards(t *testing.T) {
	dir := os.Getenv("RYOTUNES_CARD_SAVE")
	if dir == "" {
		t.Skip("set RYOTUNES_CARD_SAVE to a folder")
	}
	art := look.NewCardArt(testCover(t))
	for _, style := range look.CardStyles {
		for _, kind := range []Kind{Video, GIF} {
			format := look.CardStory
			started := time.Now()
			path := filepath.Join(dir, strings.ReplaceAll(strings.ToLower(style.Name()), " ", "-")+kind.ext())
			if err := Save(context.Background(), path, kind, Card{look.CardLook{Style: style}, format, testSong, art, testDesign, nil}, nil); err != nil {
				t.Fatal(err)
			}
			info, _ := os.Stat(path)
			t.Logf("%s: %.1f MB in %v", path, float64(info.Size())/(1<<20), time.Since(started).Round(time.Millisecond))
		}
	}
}

// A saved video must fit Discord's free upload, as a GIF does, even from a
// cover of pure noise, which is the hardest picture to compress.
func TestVideoFitsDiscord(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes a full story video")
	}
	noise := image.NewNRGBA(image.Rect(0, 0, 600, 600))
	state := uint32(1)
	for i := range noise.Pix {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		noise.Pix[i] = uint8(state)
	}
	for i := 3; i < len(noise.Pix); i += 4 {
		noise.Pix[i] = 255
	}
	path := filepath.Join(t.TempDir(), "card.mp4")
	card := Card{look.CardLook{Style: look.CardHolo, Rarity: look.RarityMythic}, look.CardStory, testSong, look.NewCardArt(noise), testDesign, nil}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	if err := Save(context.Background(), path, Video, card, nil); err != nil {
		if strings.Contains(err.Error(), "renderer") {
			t.Skipf("no GPU for headless rendering: %v", err)
		}
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > uploadLimit {
		t.Fatalf("video is %.1f MB, over the %.0f MB limit", float64(info.Size())/(1<<20), float64(uploadLimit)/(1<<20))
	}
}
