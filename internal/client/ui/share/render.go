// Package share makes share cards: the playing song drawn as a poster
// (look.DrawCard) and saved as a picture, a video or a GIF for social apps.
package share

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
)

// Kind is what a card is saved as.
type Kind uint8

const (
	Picture Kind = iota
	Video
	GIF
)

// Kinds lists every kind in picker order.
var Kinds = []Kind{Picture, Video, GIF}

// Name is the kind as the picker shows it.
func (k Kind) Name() string {
	return [...]string{"Picture", "Video", "GIF"}[k]
}

func (k Kind) ext() string {
	return [...]string{".png", ".mp4", ".gif"}[k]
}

// The loop is drawn at videoFPS. A GIF has no motion compression and
// every pixel of a card moves, so it is drawn smaller and slower, stepping
// down until it fits under uploadLimit.
const (
	videoFPS = 30
	// gifMost is the longest a GIF runs, which its size allows
	gifMost = look.CardLoop
	// uploadLimit keeps a video or GIF under Discord's free upload, 10 MB
	uploadLimit = 9 << 20
	// videoRate and soundRate cap a video's bits a second; a long video
	// takes less, so it still fits uploadLimit. crf 18 alone made a busy
	// cover's story 10 MB, and noise 20.
	videoRate, soundRate = 5_000_000, 160_000
)

// rateFor is the most bits a second a video of seconds may take.
func rateFor(seconds float64) int {
	return min(videoRate, int(uploadLimit*8*.96/seconds)-soundRate)
}

var gifSteps = []struct {
	scale        float32
	fps, colours int
}{{.45, 12, 192}, {.36, 10, 128}, {.3, 10, 96}}

// mu keeps one card on the GPU at a time.
var mu sync.Mutex

// lanes says how many renderers draw a card's frames side by side and how
// many frames each draws in one window. Gio makes its context current
// twice for every window it draws and reads back, which on NVIDIA costs
// more than the drawing, so there a few frames share one round trip;
// elsewhere one frame at a time keeps each job on the GPU short, and the
// desktop gets its turn between them.
var lanes = sync.OnceValues(func() (crews, batch int) {
	if _, err := os.Stat("/sys/module/nvidia"); err == nil && os.Getenv("EGL_PLATFORM") != "surfaceless" {
		return 1, 6
	}
	return 3, 1
})

// atlasSide bounds the window a batch is drawn in.
const atlasSide = 4096

// Card is one card to draw: its look, its shape, what it says and its art.
type Card struct {
	Look   look.CardLook
	Format look.CardFormat
	Song   look.CardSong
	Art    *look.CardArt
	// Design is the desktop's style, whose corners the card wears.
	Design design.Style
	// Audio is the song's sound for a video; nil makes a silent one.
	Audio *Audio
}

// ErrSilent says a video was saved but without its sound, and why.
var ErrSilent = errors.New("saved without sound")

// renderer draws frames on a headless window, a batch at a time, each
// frame in its own cell of the window.
type renderer struct {
	window     *headless.Window
	th         *look.Theme
	ops        op.Ops
	router     input.Router
	card       Card
	scale      float32
	out        image.Point
	cols, rows int
	// spare are frames done with, to draw the next ones into
	spare *sync.Pool
}

func newRenderer(card Card, scale float32, frames int) (*renderer, error) {
	size := card.Format.Size()
	out := image.Pt(int(float32(size.X)*scale+.5)&^1, int(float32(size.Y)*scale+.5)&^1)
	cols := max(1, min(atlasSide/out.X, frames))
	rows := max(1, min(atlasSide/out.Y, (frames+cols-1)/cols))
	window, err := headless.NewWindow(out.X*cols, out.Y*rows)
	if err != nil {
		return nil, fmt.Errorf("start the card renderer: %w", err)
	}
	// the house type and colours on any desktop; only the shapes follow it
	th := look.NewTheme(palette.Signature(true), libtheme.Comfortable)
	th.Design = card.Design
	return &renderer{
		window: window,
		th:     th,
		card:   card, scale: scale, out: out, cols: cols, rows: rows, spare: new(sync.Pool),
	}, nil
}

// draw draws the frames at moments, at most cols*rows of them.
func (r *renderer) draw(moments []time.Duration) ([]*image.RGBA, error) {
	r.ops.Reset()
	for i, at := range moments {
		cell := image.Pt(i%r.cols*r.out.X, i/r.cols*r.out.Y)
		area := clip.Rect(image.Rectangle{Min: cell, Max: cell.Add(r.out)}).Push(&r.ops)
		// a context with no source draws every label as disabled ink
		gtx := layout.Context{Ops: &r.ops, Source: r.router.Source(), Now: time.Unix(0, 0).Add(at), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(r.card.Format.Size())}
		stack := op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(r.scale, r.scale)).Offset(layout.FPt(cell))).Push(&r.ops)
		look.DrawCard(gtx, r.th, r.card.Look, r.card.Format, r.card.Song, r.card.Art, at)
		stack.Pop()
		area.Pop()
	}
	if err := r.window.Frame(&r.ops); err != nil {
		return nil, fmt.Errorf("draw the card: %w", err)
	}
	atlas, ok := r.spare.Get().(*image.RGBA)
	if !ok {
		atlas = image.NewRGBA(image.Rect(0, 0, r.out.X*r.cols, r.out.Y*r.rows))
	}
	if err := r.window.Screenshot(atlas); err != nil {
		return nil, fmt.Errorf("read the card back: %w", err)
	}
	if r.cols*r.rows == 1 {
		return []*image.RGBA{atlas}, nil
	}
	frames := make([]*image.RGBA, len(moments))
	for i := range moments {
		cell := image.Pt(i%r.cols*r.out.X, i/r.cols*r.out.Y)
		frames[i] = image.NewRGBA(image.Rectangle{Max: r.out})
		draw.Draw(frames[i], frames[i].Rect, atlas, cell, draw.Src)
	}
	r.spare.Put(atlas)
	return frames, nil
}

// Frames draws the card's frames at scale and hands each to sink in
// order. A still is one frame at look.CardStillAt; a moving card is
// its whole length at fps, which every look but the sung lyric draws to
// end where it began.
func Frames(ctx context.Context, card Card, scale float32, fps int, still bool, sink func(*image.RGBA) error) error {
	if still {
		return drawAt(ctx, card, scale, []time.Duration{look.CardStillAt(card.Look.Style, card.Song)}, false, sink)
	}
	return drawAt(ctx, card, scale, moments(card.Song.Loop(), fps), false, sink)
}

// moments are the frames' moments over span at fps.
func moments(span time.Duration, fps int) []time.Duration {
	step := time.Second / time.Duration(max(fps, 1))
	out := make([]time.Duration, 0, int(span/step))
	for i := range int(span / step) {
		out = append(out, time.Duration(i)*step)
	}
	return out
}

// drawAt draws the card at each moment, in order, handing the frames to
// sink. Several renderers draw at once, each its own batch in turn, and
// none runs more than a batch ahead of the sink. With reuse a frame is the
// sink's only while it runs.
func drawAt(ctx context.Context, card Card, scale float32, moments []time.Duration, reuse bool, sink func(*image.RGBA) error) error {
	mu.Lock()
	defer mu.Unlock()
	crews, batch := lanes()
	first, err := newRenderer(card, scale, min(batch, len(moments)))
	if err != nil {
		return err
	}
	size := first.cols * first.rows
	batches := (len(moments) + size - 1) / size
	renderers := []*renderer{first}
	for len(renderers) < min(crews, batches) {
		next, err := newRenderer(card, scale, min(batch, len(moments)))
		if err != nil {
			break
		}
		renderers = append(renderers, next)
	}
	ctx, cancel := context.WithCancel(ctx)
	var working sync.WaitGroup
	defer func() {
		cancel()
		working.Wait()
		// a release ends EGL for every context on the display, so none may
		// still be drawing
		for _, r := range renderers {
			r.window.Release()
		}
	}()
	type drawn struct {
		frames []*image.RGBA
		err    error
	}
	ready := make([]chan drawn, len(renderers))
	for i, r := range renderers {
		ready[i] = make(chan drawn, 1)
		working.Go(func() {
			for n := i; n < batches && ctx.Err() == nil; n += len(renderers) {
				frames, err := r.draw(moments[n*size : min((n+1)*size, len(moments))])
				select {
				case ready[i] <- drawn{frames, err}:
				case <-ctx.Done():
				}
				if err != nil {
					return
				}
			}
		})
	}
	for n := range batches {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case got := <-ready[n%len(ready)]:
			if got.err != nil {
				return got.err
			}
			for _, img := range got.frames {
				if err := sink(img); err != nil {
					return err
				}
				if reuse && size == 1 {
					renderers[n%len(renderers)].spare.Put(img)
				}
			}
		}
	}
	return nil
}

// Save draws the card and writes it to path as kind, telling progress how
// far along it is, from 0 to 1.
func Save(ctx context.Context, path string, kind Kind, card Card, progress func(float32)) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	switch kind {
	case Picture:
		return Frames(ctx, card, 1, 1, true, func(img *image.RGBA) error {
			return writeFile(path, func(w io.Writer) error { return png.Encode(w, img) })
		})
	case Video:
		at := moments(card.Song.Loop(), videoFPS)
		seconds := card.Song.Loop().Seconds()
		rate := strconv.Itoa(rateFor(seconds))
		// two threads keep up with the drawing; more only take the
		// processor from the desktop
		args := []string{"-c:v", "libx264", "-preset", "veryfast", "-threads", "2", "-crf", "18", "-maxrate", rate, "-bufsize", rate, "-pix_fmt", "yuv420p", "-movflags", "+faststart", "-tag:v", "avc1"}
		var inputs []string
		var silent error
		if card.Audio != nil {
			levels, err := card.Audio.spectrum(videoFPS, len(at))
			if err != nil {
				silent = fmt.Errorf("%w: %v", ErrSilent, err)
			} else {
				card.Song.Spectrum = spectrumAt(levels, videoFPS)
				inputs = card.Audio.input(seconds)
				args = append(args, "-af", fades(seconds), "-c:a", "aac", "-b:a", strconv.Itoa(soundRate), "-shortest")
			}
		}
		if err := encode(ctx, path, card.Format.Size(), 1, inputs, args, at, videoFPS, card, progress); err != nil {
			return err
		}
		return silent
	default:
		card.Song.Length = min(card.Song.Loop(), gifMost)
		// palettegen once over the whole loop, Bayer dither: a gradient
		// field dithered by error diffusion turns to noise that will not
		// compress
		for _, step := range gifSteps {
			filter := "split[a][b];[a]palettegen=max_colors=" + strconv.Itoa(step.colours) + ":stats_mode=full[p];[b][p]paletteuse=dither=bayer:bayer_scale=4"
			args := []string{"-filter_complex", filter, "-loop", "0"}
			if err := encode(ctx, path, card.Format.Size(), step.scale, nil, args, moments(card.Song.Loop(), step.fps), step.fps, card, progress); err != nil {
				return err
			}
			if info, err := os.Stat(path); err == nil && info.Size() <= uploadLimit {
				return nil
			}
		}
		return nil
	}
}

// encode streams the card's frames at moments into ffmpeg as they are
// drawn, so only a few are held at a time; inputs are any further ffmpeg
// inputs, such as the sound.
func encode(ctx context.Context, path string, size image.Point, scale float32, inputs, args []string, at []time.Duration, fps int, card Card, progress func(float32)) error {
	out := image.Pt(int(float32(size.X)*scale+.5)&^1, int(float32(size.Y)*scale+.5)&^1)
	temp := path + ".part" + filepath.Ext(path)
	defer os.Remove(temp)
	command := []string{"-hide_banner", "-loglevel", "error", "-y",
		"-f", "rawvideo", "-pix_fmt", "rgba", "-s", strconv.Itoa(out.X) + "x" + strconv.Itoa(out.Y), "-r", strconv.Itoa(fps), "-i", "-"}
	command = append(append(append(command, inputs...), args...), temp)
	if err := ffmpeg(ctx, command, func(stdin io.Writer) error {
		drawn := 0
		return drawAt(ctx, card, scale, at, true, func(img *image.RGBA) error {
			drawn++
			if progress != nil {
				progress(float32(drawn) / float32(len(at)))
			}
			_, err := stdin.Write(img.Pix)
			return err
		})
	}); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// ffmpeg runs ffmpeg with args, feeding its stdin from feed when given.
func ffmpeg(ctx context.Context, args []string, feed func(io.Writer) error) error {
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	var stdin io.WriteCloser
	if feed != nil {
		var err error
		if stdin, err = cmd.StdinPipe(); err != nil {
			return err
		}
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start ffmpeg: %w", err)
	}
	var feedErr error
	if feed != nil {
		feedErr = feed(stdin)
		_ = stdin.Close()
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("ffmpeg: %s", strings.TrimSpace(stderr.String()+" "+err.Error()))
	}
	return feedErr
}

func writeFile(path string, encode func(io.Writer) error) error {
	temp := path + ".part"
	file, err := os.Create(temp)
	if err != nil {
		return err
	}
	if err := encode(file); err != nil {
		_ = file.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return os.Rename(temp, path)
}

// Dir is the folder cards are saved in: the pictures folder's Ryotunes.
func Dir() string {
	dir := os.Getenv("XDG_PICTURES_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, i18n.T("Pictures"))
	}
	return filepath.Join(dir, "Ryotunes")
}

// KindOf is the kind of a saved card by its file name.
func KindOf(path string) (Kind, bool) {
	for _, kind := range Kinds {
		if strings.HasSuffix(path, kind.ext()) {
			return kind, true
		}
	}
	return 0, false
}

// Path is where a card is saved: in Dir, named for the song and the shape.
func Path(kind Kind, card Card) string {
	song, format := card.Song, card.Format
	name := strings.TrimSpace(song.Artists + " - " + song.Title)
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == 0 || r == '\\' {
			return '-'
		}
		return r
	}, name)
	if len(name) > 120 {
		name = name[:120]
	}
	return filepath.Join(Dir(), name+" ("+strings.ToLower(format.Name())+")"+kind.ext())
}

// Copy puts a saved card on the clipboard: a picture as its image, a video
// or GIF as the file, which is how chat apps take a moving one (an image
// pasted plays as one still frame).
func Copy(path string, kind Kind) error {
	copier, err := exec.LookPath("wl-copy")
	if err != nil || os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("copying needs wl-clipboard")
	}
	cmd := exec.Command(copier, "--type", "text/uri-list")
	if kind == Picture {
		cmd = exec.Command(copier, "--type", "image/png")
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		cmd.Stdin = file
	} else {
		cmd.Stdin = strings.NewReader((&url.URL{Scheme: "file", Path: path}).String() + "\r\n")
	}
	return cmd.Run()
}
