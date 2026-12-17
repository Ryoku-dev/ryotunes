package widgets

import (
	"context"
	"errors"
	"image"
	"strings"
	"sync"
	"time"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/conn"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/share"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// ShareDialog makes a share card of a song: the card playing in a preview
// beside its choices (the look, the shape for the app it goes to, and
// picture, video or GIF), then Copy for pasting into a chat or a post and
// Save into Pictures/Ryotunes.
type ShareDialog struct {
	Open  bool
	Track model.Track

	dialog kit.Dialog
	style  look.FlowChoice
	format look.FlowChoice
	kind   look.FlowChoice
	cancel kit.Plaque
	save   kit.Plaque
	copy   kit.Plaque

	wasOpen bool
	cancelJ context.CancelFunc // the preview's render
	busy    context.CancelFunc // a save or copy in flight

	mu       sync.Mutex
	song     look.CardSong
	art      *look.CardArt
	design   design.Style
	lyricsIn bool
	artIn    bool
	frames   []paint.ImageOp
	still    *paint.ImageOp
	shownFor previewKey
	started  time.Time
	progress float32
	working  string
}

type previewKey struct {
	style  look.CardStyle
	format look.CardFormat
	height int
	ready  bool
}

const (
	shareDialogWidth unit.Dp = 860
	sharePreview     unit.Dp = 470
	sharePreviewFPS          = 12
	shareLyricLines          = 3
)

// OpenFor starts the dialog for track.
func (d *ShareDialog) OpenFor(track model.Track) {
	d.Track = track
	d.Open = true
}

func (d *ShareDialog) begin(e *env.Env) {
	d.style.Labels = names(look.CardStyles, look.CardStyle.Name)
	d.format.Labels = names(look.CardFormats, look.CardFormat.Name)
	d.kind.Labels = names(share.Kinds, share.Kind.Name)
	track := d.Track
	song := look.CardSong{Title: strings.TrimSpace(track.Title), Artists: strings.TrimSpace(track.Artists)}
	snapshot := e.Store.Snapshot()
	playing := snapshot.Playback.Now != nil && snapshot.Playback.Now.VideoID == track.VideoID
	position := 0.0
	if playing {
		position = e.Store.PositionAt(time.Now())
		song.Position, song.Duration = position, snapshot.Playback.Duration
	}
	d.mu.Lock()
	d.design = e.Th.Design
	d.song, d.art, d.lyricsIn, d.artIn = song, nil, false, false
	d.frames, d.still, d.shownFor, d.progress, d.working = nil, nil, previewKey{}, 0, ""
	d.mu.Unlock()

	cover := ""
	if track.Thumbnail != nil {
		cover = *track.Thumbnail
	}
	e.Go(func(ctx context.Context) {
		var art *look.CardArt
		if cover != "" && e.Art != nil {
			loadCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			img, err := e.Art.Fetch(loadCtx, cover, 1024)
			cancel()
			if err == nil {
				art = look.NewCardArt(img)
			}
		}
		if art == nil {
			art = look.NewCardArt(nil)
		}
		d.mu.Lock()
		d.art, d.artIn = art, true
		d.mu.Unlock()
	})

	params := protocol.LyricsParams{VideoID: track.VideoID, Title: track.Title, Artists: track.Artists, Album: track.Album}
	if playing && snapshot.Playback.Duration > 0 {
		duration := snapshot.Playback.Duration
		params.Duration = &duration
	}
	act.Call[*model.Lyrics](e, protocol.MethodGetLyrics, params, func(document *model.Lyrics, err error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.lyricsIn = true
		if err != nil || document == nil || document.Instrumental {
			return
		}
		d.song.Lines = cardLines(document, position, playing)
	})
}

// cardLines picks the lyric the card quotes: the line playing now and the
// ones after it, or the song's opening lines when it is not playing or its
// words are not timed.
func cardLines(document *model.Lyrics, position float64, playing bool) []string {
	start := 0
	if playing && document.Synced {
		at := uint64(position * 1000)
		for index, line := range document.Lines {
			if line.TimeMS != nil && *line.TimeMS <= at && strings.TrimSpace(line.Text) != "" {
				start = index
			}
		}
	}
	var lines []string
	for _, line := range document.Lines[start:] {
		if text := strings.TrimSpace(line.Text); text != "" && !strings.HasPrefix(text, "♪") {
			lines = append(lines, text)
		}
		if len(lines) == shareLyricLines {
			break
		}
	}
	return lines
}

func names[T any](values []T, name func(T) string) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = name(value)
	}
	return out
}

func (d *ShareDialog) card() (share.Card, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.artIn || !d.lyricsIn {
		return share.Card{}, false
	}
	return share.Card{
		Style:  look.CardStyles[d.style.Selected],
		Format: look.CardFormats[d.format.Selected],
		Song:   d.song,
		Art:    d.art,
		Design: d.design,
	}, true
}

// preview keeps a render of the chosen card going at the preview's size:
// a still first, so the choice answers at once, then the moving loop.
func (d *ShareDialog) preview(gtx layout.Context, e *env.Env, height int) {
	card, ready := d.card()
	key := previewKey{height: height, ready: ready}
	if ready {
		key.style, key.format = card.Style, card.Format
	}
	d.mu.Lock()
	same := d.shownFor == key
	d.mu.Unlock()
	if same || !ready {
		return
	}
	if d.cancelJ != nil {
		d.cancelJ()
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancelJ = cancel
	d.mu.Lock()
	d.shownFor, d.frames, d.still = key, nil, nil
	d.mu.Unlock()
	scale := float32(height) / float32(card.Format.Size().Y)
	e.Go(func(context.Context) {
		_ = share.Frames(ctx, card, scale, 1, true, func(img *image.RGBA) error {
			still := paint.NewImageOp(img)
			d.mu.Lock()
			if ctx.Err() == nil {
				d.still = &still
			}
			d.mu.Unlock()
			return nil
		})
		e.Go(func(context.Context) {
			var frames []paint.ImageOp
			err := share.Frames(ctx, card, scale, sharePreviewFPS, false, func(img *image.RGBA) error {
				frames = append(frames, paint.NewImageOp(img))
				return nil
			})
			d.mu.Lock()
			if err == nil && ctx.Err() == nil {
				d.frames, d.started = frames, time.Now()
			}
			d.mu.Unlock()
		})
	})
}

func (d *ShareDialog) close() {
	if d.cancelJ != nil {
		d.cancelJ()
		d.cancelJ = nil
	}
	d.mu.Lock()
	d.frames, d.still = nil, nil
	d.mu.Unlock()
}

// run saves the card as chosen, then copies it when asked.
func (d *ShareDialog) run(e *env.Env, copyIt bool) {
	card, ready := d.card()
	if !ready || d.busy != nil {
		return
	}
	kind := share.Kinds[d.kind.Selected]
	path := share.Path(kind, card)
	ctx, cancel := context.WithCancel(context.Background())
	d.busy = cancel
	verb := map[share.Kind]string{share.Picture: "Drawing the picture", share.Video: "Making the video", share.GIF: "Making the GIF"}[kind]
	d.mu.Lock()
	d.working, d.progress = verb, 0
	d.mu.Unlock()
	track := d.Track
	e.Go(func(context.Context) {
		noStream := false
		if kind == share.Video && e.Conn != nil {
			// the sound comes from the stream playback would use; a source
			// that gives none still saves, silent, and says so below
			params := protocol.PrefetchStreamParams{VideoID: track.VideoID}
			if track.IsUpload {
				upload := true
				params.IsUpload = &upload
			}
			streamCtx, cancelStream := context.WithTimeout(ctx, 20*time.Second)
			stream, err := conn.Do[protocol.PrefetchStreamParams, model.Stream](streamCtx, e.Conn, protocol.MethodGetStream, params)
			cancelStream()
			if err == nil && stream.URL != "" && !stream.IsLive {
				card.Audio = &share.Audio{URL: stream.URL, Headers: stream.Headers, UserAgent: stream.UserAgent, Start: card.Song.Position}
			} else {
				noStream = true
			}
		}
		err := share.Save(ctx, path, kind, card, func(p float32) {
			d.mu.Lock()
			d.progress = p
			d.mu.Unlock()
		})
		silent := noStream || errors.Is(err, share.ErrSilent)
		if silent {
			err = nil
		}
		message, toastKind := "", env.ToastSuccess
		switch {
		case ctx.Err() != nil:
		case err != nil:
			message, toastKind = "Could not make the card: "+err.Error(), env.ToastError
		case copyIt:
			if copyErr := share.Copy(path, kind); copyErr != nil {
				message = "Saved to " + shortPath(path) + ". " + copyErr.Error() + " to copy it."
			} else if kind == share.Picture {
				message = "Copied the card. Paste it into a chat or a post."
			} else {
				message = "Copied the " + strings.ToLower(kind.Name()) + ". Paste it into a chat or a post."
			}
		default:
			message = "Saved to " + shortPath(path)
		}
		if silent && message != "" {
			if !strings.HasSuffix(message, ".") {
				message += "."
			}
			message += " It has no sound: this song's audio could not be read."
		}
		d.mu.Lock()
		d.working = ""
		d.mu.Unlock()
		act.Dispatch(func() {
			d.busy = nil
			if message != "" && e.Toast != nil {
				e.Toast(message, toastKind)
			}
			if err == nil && ctx.Err() == nil {
				d.Open = false
			}
		})
	})
}

func shortPath(path string) string {
	if at := strings.Index(path, "/Pictures/"); at >= 0 {
		return path[at+1:]
	}
	return path
}

// Layout draws the dialog and runs its actions.
func (d *ShareDialog) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	if d.Open && !d.wasOpen {
		d.begin(e)
	}
	d.wasOpen = d.Open
	th := e.Th
	if d.cancel.Clicked(gtx) {
		if d.busy != nil {
			d.busy()
			d.busy = nil
		}
		d.Open = false
	}
	if d.save.Clicked(gtx) {
		d.run(e, false)
	}
	if d.copy.Clicked(gtx) {
		d.run(e, true)
	}
	d.mu.Lock()
	working := d.working
	d.mu.Unlock()
	_, ready := d.card()
	d.cancel.Kind, d.cancel.Label = kit.PlaqueQuiet, "Cancel"
	d.save.Kind, d.save.Label, d.save.Busy = kit.PlaqueQuiet, "Save", working != "" || !ready
	d.copy.Kind, d.copy.Label, d.copy.Busy = kit.PlaqueGold, "Copy", working != "" || !ready
	d.copy.Icon = look.Icon.Share
	if working != "" {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	}

	d.dialog.Open = d.Open
	d.dialog.Width = shareDialogWidth
	dims := d.dialog.Layout(gtx, th.Theme, "Share card", func(gtx layout.Context) layout.Dimensions {
		return d.body(gtx, e)
	}, look.DialogActions(
		func(gtx layout.Context) layout.Dimensions { return d.cancel.Layout(gtx, th.Theme) },
		func(gtx layout.Context) layout.Dimensions { return d.save.Layout(gtx, th.Theme) },
		func(gtx layout.Context) layout.Dimensions { return d.copy.Layout(gtx, th.Theme) },
	))
	if d.dialog.Closed() {
		d.Open = false
	}
	if !d.Open && d.wasOpen {
		d.close()
		d.wasOpen = false
	}
	return dims
}

func itoa(n int) string {
	if n <= 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

func (d *ShareDialog) body(gtx layout.Context, e *env.Env) layout.Dimensions {
	th := e.Th
	return layout.Flex{Alignment: layout.Start}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.previewBox(gtx, e)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(28)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			group := func(title string, choice *look.FlowChoice, hint string) layout.Widget {
				return func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return kit.Label{Style: th.T.Label, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, title)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return choice.Layout(gtx, th) }),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if hint == "" {
								return layout.Dimensions{}
							}
							return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return kit.Label{Style: th.T.Detail, Color: th.R.Fg3, MaxLines: 2}.Layout(gtx, th.Theme, hint)
							})
						}),
					)
				}
			}
			kindHint := map[share.Kind]string{
				share.Picture: "A still, sharp at full size.",
				share.Video:   "Twelve seconds that loop. Stories, Reels and X play it.",
				share.GIF:     "Loops anywhere, smaller. Discord and Telegram play it.",
			}[share.Kinds[d.kind.Selected]]
			lookHint := [...]string{
				look.CardHolo:   "The song on a foil card that turns in the light.",
				look.CardLyrics: "The lyric playing now, its letters lit from the cover.",
			}[look.CardStyles[d.style.Selected]]
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(group("Look", &d.style, lookHint)),
				layout.Rigid(layout.Spacer{Height: unit.Dp(22)}.Layout),
				layout.Rigid(group("Shape", &d.format, look.CardFormats[d.format.Selected].Hint())),
				layout.Rigid(layout.Spacer{Height: unit.Dp(22)}.Layout),
				layout.Rigid(group("Save as", &d.kind, kindHint)),
			)
		}),
	)
}

// previewBox fits the card's shape into the preview square and plays it.
func (d *ShareDialog) previewBox(gtx layout.Context, e *env.Env) layout.Dimensions {
	box := gtx.Dp(sharePreview)
	size := look.CardFormats[d.format.Selected].Size()
	height := box
	width := box * size.X / size.Y
	if width > box {
		width, height = box, box*size.Y/size.X
	}
	d.preview(gtx, e, height)
	area := image.Pt(box*3/4, box)
	if size.X > size.Y {
		area.X = box
	}
	outer := layout.Dimensions{Size: area}
	at := image.Pt((area.X-width)/2, (area.Y-height)/2)
	rect := image.Rectangle{Min: at, Max: at.Add(image.Pt(width, height))}
	cut := gtx.Dp(e.Th.Cut.Token)

	d.mu.Lock()
	frames, still, started := d.frames, d.still, d.started
	d.mu.Unlock()
	var frame *paint.ImageOp
	switch {
	case len(frames) > 0:
		elapsed := gtx.Now.Sub(started)
		index := int(elapsed*sharePreviewFPS/time.Second) % len(frames)
		frame = &frames[index]
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / sharePreviewFPS)})
	case still != nil:
		frame = still
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	default:
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	}
	shape := clip.Outline{Path: look.PartPath(gtx, e.Th, rect, cut, e.Th.Spec().Corner.Card)}.Op().Push(gtx.Ops)
	if frame == nil {
		paint.Fill(gtx.Ops, e.Th.R.Stone2)
	} else {
		stack := op.Offset(rect.Min).Push(gtx.Ops)
		cell := gtx
		cell.Constraints = layout.Exact(rect.Size())
		widget.Image{Src: *frame, Fit: widget.Fill, Scale: 1 / gtx.Metric.PxPerDp}.Layout(cell)
		stack.Pop()
	}
	d.mu.Lock()
	working, progress := d.working, d.progress
	d.mu.Unlock()
	if working != "" {
		d.progressOver(gtx, e, rect, working, progress)
	}
	shape.Pop()
	return outer
}

// progressOver dims the playing preview while a card is made and says how
// far along it is, with a bar along the preview's foot.
func (d *ShareDialog) progressOver(gtx layout.Context, e *env.Env, rect image.Rectangle, working string, progress float32) {
	th := e.Th
	paint.FillShape(gtx.Ops, palette.WithAlpha(th.R.Ground, .74), clip.Rect(rect).Op())
	cell := gtx
	cell.Constraints = layout.Constraints{Max: rect.Size()}
	big := record(cell, func(gtx layout.Context) layout.Dimensions {
		return kit.Label{Style: th.T.Title, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, itoa(int(progress*100))+"%")
	})
	small := record(cell, func(gtx layout.Context) layout.Dimensions {
		return kit.Label{Style: th.T.Detail, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, working)
	})
	y := rect.Min.Y + (rect.Dy()-big.dims.Size.Y-small.dims.Size.Y)/2
	for _, line := range []recorded{big, small} {
		stack := op.Offset(image.Pt(rect.Min.X+(rect.Dx()-line.dims.Size.X)/2, y)).Push(gtx.Ops)
		line.call.Add(gtx.Ops)
		stack.Pop()
		y += line.dims.Size.Y
	}
	bar := gtx.Dp(4)
	track := image.Rect(rect.Min.X, rect.Max.Y-bar, rect.Max.X, rect.Max.Y)
	paint.FillShape(gtx.Ops, th.R.Edge, clip.Rect(track).Op())
	track.Max.X = track.Min.X + int(float32(track.Dx())*min(max(progress, 0), 1))
	paint.FillShape(gtx.Ops, th.Accent.Fill, clip.Rect(track).Op())
}

type recorded struct {
	call op.CallOp
	dims layout.Dimensions
}

func record(gtx layout.Context, w layout.Widget) recorded {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	return recorded{macro.Stop(), dims}
}
