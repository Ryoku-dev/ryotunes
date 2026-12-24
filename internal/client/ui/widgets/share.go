package widgets

import (
	"context"
	"errors"
	"image"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/symbols"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/share"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

var shareIcons = struct{ lock, sticker *widget.Icon }{kit.Icon(symbols.Lock), kit.Icon(symbols.PictureInPictureAlt)}

// ShareStudio is the full-window screen that makes a share card of a song.
// The card plays live in the middle with the song's own sound; under it a
// dial turns through its looks and a wave slides under a window to choose
// the part it plays. One button makes it, saves it and copies it.
type ShareStudio struct {
	Open  bool
	track model.Track
	fresh bool

	set    *shareSong
	rise   anim.Spring
	back   look.Backdrop
	live   liveCard
	room   image.Point
	design design.Style

	dial    dial
	picker  sectionPicker
	kindBar kit.Segmented
	shapes  [4]pick
	grounds [3]pick
	shape   int
	ground  int
	length  int
	touched bool // the look was chosen by hand
	moved   bool // the start was chosen by hand

	leave, send kit.Plaque
	files       kit.Plaque
	span, play  roundButton
	keys        byte
	focused     bool
	backs       byte

	// the card's clock: playing from t0, or held at rest
	playing  bool
	dragging bool
	t0       time.Time
	rest     float64
	player   *share.Player
	turn     int // which player heard belongs to
	playsAt  [2]float64
	waits    time.Time
	paused   bool // the music was paused for the card's sound
	bands    func(time.Duration) []float32
	bandsAt  [2]float64

	job     *shareJob
	ran     anim.Spring
	done    *shareDone
	checked anim.Spring
}

// shareJob is a card being made.
type shareJob struct {
	cancel   context.CancelFunc
	progress atomic.Uint32
}

func (j *shareJob) at() float32 { return math.Float32frombits(j.progress.Load()) }

// shareDone is a card that is out, and when.
type shareDone struct {
	path, message string
	at            time.Time
}

// shareLengths are the lengths the length button goes round.
var shareLengths = []time.Duration{15 * time.Second, 30 * time.Second, 10 * time.Second}

// shareKinds are what the card can be sent as, the best first.
var shareKinds = []share.Kind{share.Video, share.GIF, share.Picture}

// OpenFor starts the screen for track.
func (d *ShareStudio) OpenFor(track model.Track) { d.track, d.Open, d.fresh = track, true, true }

// Shown reports whether any of the screen can be seen.
func (d *ShareStudio) Shown() bool { return d.Open || d.set != nil }

// Covers reports whether the screen hides all that is under it.
func (d *ShareStudio) Covers() bool {
	return d.Open && d.set != nil && d.rise.Target() == 1 && !d.rise.Moving()
}

func (d *ShareStudio) kind() share.Kind        { return shareKinds[d.kindBar.Selected] }
func (d *ShareStudio) format() look.CardFormat { return look.CardFormats[d.shape] }

// runs is how long the card runs, which a GIF's size limits.
func (d *ShareStudio) runs() time.Duration {
	if d.kind() != share.Video {
		return min(shareLengths[d.length], look.CardLoop)
	}
	return shareLengths[d.length]
}

func (d *ShareStudio) begin(e *env.Env) {
	d.drop(e)
	d.fresh, d.focused, d.moved = false, false, false
	d.kindBar.Labels = i18n.Words(names(shareKinds, share.Kind.Name))
	d.playing, d.dragging, d.t0, d.rest = true, false, time.Time{}, 0
	d.done, d.bands, d.bandsAt, d.waits = nil, nil, [2]float64{-1, 0}, time.Time{}
	d.live.shown, d.live.fade = cardKey{}, anim.Spring{}
	var set *shareSong
	set = openShareSong(e, d.track, func() {
		if d.set == set {
			d.learn()
		}
	})
	d.set = set
	if !d.touched {
		d.dial.items = nil
	}
	d.setLooks()
	if !d.moved {
		set.song.Position = d.fit(set.firstStart())
	}
}

// learn takes in what turned up about the song.
func (d *ShareStudio) learn() {
	s := d.set
	d.setLooks()
	if sound, _ := s.heard(); s.lyrics && len(s.marks) == 0 && !s.loudest && sound != nil {
		if ended, err := sound.Ended(); ended && err == nil {
			s.loudest, s.marks = true, loudest(sound.Level, sound.Seconds())
		}
	}
	if !d.moved && s.lyrics {
		if start := d.fit(s.firstStart()); start != s.song.Position {
			d.start(start)
		}
		// a song that is only now read may still get its loud parts, but by
		// then the card has played: it stays where it is
		d.moved = true
	}
}

// setLooks fills the dial with what the song has earned. A look chosen by
// hand stays; else the song's best finish is up, or the cover while it has
// earned none.
func (d *ShareStudio) setLooks() {
	items := lookChoices(d.set.earned)
	if slices.Equal(items, d.dial.items) {
		return
	}
	at := slices.Index(items, lookChoice{style: look.CardCover})
	if d.set.earned > look.RarityCommon {
		at = slices.Index(items, lookChoice{style: look.CardHolo, rarity: d.set.earned})
	}
	if d.touched {
		if kept := slices.Index(items, d.dial.items[d.dial.at]); kept >= 0 {
			at = kept
		}
	}
	d.dial.set(items, at)
}

func (d *ShareStudio) fit(start float64) float64 {
	return clampStart(start, d.runs().Seconds(), d.set.seconds())
}

// start moves the card to another part of the song.
func (d *ShareStudio) start(at float64) {
	if at != d.set.song.Position {
		d.set.song.Position, d.done = at, nil
		d.t0, d.rest = time.Time{}, 0
	}
}

// drop lets the song go: its sound stops, the music comes back.
func (d *ShareStudio) drop(e *env.Env) {
	if d.set == nil {
		return
	}
	d.stopSound()
	d.resume(e)
	d.set.release()
	d.set = nil
}

func (d *ShareStudio) stopSound() {
	d.player.Stop()
	d.player = nil
	d.turn++
}

// alone reports whether the music is the listener's own to pause, and not a
// room's.
func alone(e *env.Env) bool { return e.Store.Snapshot().LT.RoomCode == nil }

// quiet pauses the music for the card's sound; resume gives it back.
func (d *ShareStudio) quiet(e *env.Env) {
	if playback := e.Store.Snapshot().Playback; !d.paused && playback.Now != nil && !playback.Paused {
		d.paused = true
		act.Call[protocol.Null](e, protocol.MethodTogglePause, protocol.Null{}, nil)
	}
}

func (d *ShareStudio) resume(e *env.Env) {
	if d.paused && e.Store.Snapshot().Playback.Paused {
		act.Call[protocol.Null](e, protocol.MethodTogglePause, protocol.Null{}, nil)
	}
	d.paused = false
}

// hear keeps the card's sound in step with the screen: playing the part
// under the window whenever a video plays, and never while it is dragged.
func (d *ShareStudio) hear(gtx layout.Context, e *env.Env) {
	s := d.set
	sound, _ := s.heard()
	start, length := s.song.Position, d.runs().Seconds()
	part := [2]float64{start, length}
	want := d.Open && d.playing && !d.dragging && d.kind() == share.Video && alone(e)
	if d.player != nil && (!want || d.playsAt != part) {
		d.stopSound()
	}
	if d.kind() != share.Video {
		d.resume(e)
	}
	in := sound.Has(start, length)
	if want && d.player == nil && in {
		turn := d.turn
		player, err := sound.Play(start, length, e.Store.Snapshot().Playback.Volume, func() {
			wake(e, func() {
				if d.turn == turn && d.player != nil {
					d.quiet(e)
				}
			})
		})
		if err == nil {
			d.player, d.playsAt = player, part
			d.waits = gtx.Now.Add(1500 * time.Millisecond)
			d.t0 = time.Time{}
		}
	}
	if d.bandsAt != part && !d.dragging {
		d.bands = nil
		if in {
			d.bandsAt = part
			e.Go(func(context.Context) {
				bands := sound.Spectrum(start, secondsOf(length))
				act.Dispatch(func() {
					if d.bandsAt == part {
						d.bands = bands
					}
				})
			})
		}
	}
}

func secondsOf(seconds float64) time.Duration { return time.Duration(seconds * float64(time.Second)) }

// clock is how far into the card it is, in seconds: where its sound is when
// it can be heard, else a clock of its own.
func (d *ShareStudio) clock(now time.Time) float64 {
	length := d.runs().Seconds()
	switch {
	case d.dragging:
		// far enough in that the line it starts on shows
		return min(1.1, length)
	case !d.playing:
		return d.rest
	case d.player != nil:
		if at, ok := d.player.At(now); ok {
			// at the turn of the loop mpv can say it is just before the start
			at = math.Mod(max(at-d.set.song.Position, 0), length)
			d.t0 = now.Add(-secondsOf(at))
			return at
		}
		if now.Before(d.waits) && d.t0.IsZero() {
			return 0
		}
	}
	if d.t0.IsZero() {
		d.t0 = now
	}
	return math.Mod(now.Sub(d.t0).Seconds(), length)
}

// moving reports whether the card needs frames.
func (d *ShareStudio) moving() bool {
	return d.playing && !d.dragging && d.kind() != share.Picture && !anim.Reduced()
}

// card is the card as chosen.
func (d *ShareStudio) card() share.Card {
	item := d.dial.items[d.dial.at]
	song := d.set.from(d.set.song.Position, d.runs())
	if d.kind() == share.Video {
		song.Spectrum = d.bands
	}
	return share.Card{
		Look:   look.CardLook{Style: item.style, Rarity: item.rarity, Ground: look.CardGrounds[d.ground]},
		Format: d.format(), Song: song, Art: d.set.art, Design: d.design,
	}
}

// makeCard and copyCard are package share's, for the tests to stand in for.
var makeCard, copyCard = share.Make, share.Copy

// share makes the card, saves it and copies it.
func (d *ShareStudio) share(e *env.Env) {
	s := d.set
	if d.job != nil || !s.artIn || !s.lyrics {
		return
	}
	card, kind, start, length := d.card(), d.kind(), s.song.Position, d.runs().Seconds()
	path := share.Path(kind, card)
	ctx, cancel := context.WithCancel(context.Background())
	job := &shareJob{cancel: cancel}
	d.job, d.done = job, nil
	d.ran.Snap(0)
	s.hold()
	e.Go(func(context.Context) {
		defer s.release()
		defer cancel()
		if kind == share.Video {
			select {
			case <-s.soundIn:
			case <-ctx.Done():
			}
			if sound, _ := s.heard(); sound != nil && sound.Wait(ctx, start, length) == nil {
				card.Audio = sound.Audio(start)
			}
		}
		err := makeCard(ctx, path, kind, card, s.cover, func(p float32) { job.progress.Store(math.Float32bits(p)) })
		silent := kind == share.Video && (card.Audio == nil || errors.Is(err, share.ErrSilent))
		if errors.Is(err, share.ErrSilent) {
			err = nil
		}
		message := i18n.T("Copied. Paste it into any chat or post.")
		if err == nil && ctx.Err() == nil {
			if copyErr := copyCard(path, kind); copyErr != nil {
				message = i18n.Tf("Saved to %s.", shortPath(path))
			}
			if silent {
				message += " " + i18n.T("It has no sound: this song gives none.")
			}
		}
		stopped := ctx.Err() != nil // asked here: the context ends with this function
		act.Dispatch(func() {
			if d.job == job {
				d.job = nil
			}
			switch {
			case stopped:
			case err != nil:
				e.Toast(i18n.Tf("Could not make the card: %s", err.Error()), env.ToastError)
			case d.Open && d.set == s:
				d.done = &shareDone{path: path, message: message, at: time.Now()}
				d.checked.Snap(0)
			default:
				e.Toast(message, env.ToastSuccess)
			}
		})
	})
}

func (d *ShareStudio) toggle(now time.Time) {
	if d.playing {
		d.rest = d.clock(now)
	}
	d.playing = !d.playing
	d.t0 = now.Add(-secondsOf(d.rest))
}

// update takes the buttons and the keyboard.
func (d *ShareStudio) update(gtx layout.Context, e *env.Env) {
	s := d.set
	if d.leave.Clicked(gtx) {
		d.Open = false
	}
	if d.send.Clicked(gtx) {
		if d.job != nil {
			d.job.cancel()
			d.job = nil
		} else {
			d.share(e)
		}
	}
	if d.files.Clicked(gtx) && d.done != nil {
		d.showFile(e)
	}
	if d.play.click.Clicked(gtx) {
		d.toggle(gtx.Now)
	}
	if d.span.click.Clicked(gtx) {
		d.length = (d.length + 1) % len(shareLengths)
		d.done = nil
		s.song.Position = d.fit(s.song.Position)
		d.t0, d.rest = time.Time{}, 0
	}
	if _, changed := d.kindBar.Changed(); changed {
		d.done, d.t0, d.rest = nil, time.Time{}, 0
		s.song.Position = d.fit(s.song.Position)
	}
	for i := range d.shapes {
		if d.shapes[i].click.Clicked(gtx) && d.shape != i {
			d.shape, d.done = i, nil
		}
	}
	for i := range d.grounds {
		if d.grounds[i].click.Clicked(gtx) && d.ground != i {
			d.ground, d.done = i, nil
		}
	}
	if d.live.update(gtx) {
		d.ground, d.done = (d.ground+1)%len(look.CardGrounds), nil
	}
	for {
		raw, ok := gtx.Event(
			key.Filter{Name: key.NameEscape}, key.Filter{Name: key.NameSpace},
			key.Filter{Focus: &d.keys, Name: key.NameReturn}, key.Filter{Focus: &d.keys, Name: key.NameEnter},
			key.Filter{Focus: &d.keys, Name: key.NameLeftArrow, Optional: key.ModShift}, key.Filter{Focus: &d.keys, Name: key.NameRightArrow, Optional: key.ModShift},
			key.Filter{Focus: &d.keys, Name: key.NameUpArrow}, key.Filter{Focus: &d.keys, Name: key.NameDownArrow},
		)
		if !ok {
			break
		}
		press, ok := raw.(key.Event)
		if !ok || press.State != key.Press {
			continue
		}
		step := 1
		if press.Name == key.NameLeftArrow || press.Name == key.NameUpArrow {
			step = -1
		}
		switch press.Name {
		case key.NameEscape:
			d.Open = false
		case key.NameSpace:
			d.toggle(gtx.Now)
		case key.NameReturn, key.NameEnter:
			d.share(e)
		case key.NameLeftArrow, key.NameRightArrow:
			if press.Modifiers.Contain(key.ModShift) {
				d.moved = true
				d.start(d.fit(s.song.Position + float64(step)))
			} else if to := d.dial.at + step; to >= 0 && to < len(d.dial.items) && d.dial.turn(gtx, to) {
				d.touched, d.done = true, nil
			}
		default:
			d.shape, d.done = (d.shape+step+len(look.CardFormats))%len(look.CardFormats), nil
		}
	}
}

func (d *ShareStudio) showFile(e *env.Env) {
	cmd := exec.Command("xdg-open", share.Dir())
	if err := cmd.Start(); err != nil {
		e.Toast(i18n.T("Opening the folder needs xdg-open."), env.ToastError)
		return
	}
	go func() { _ = cmd.Wait() }()
}

// The least the screen is laid out in; a smaller window shows it smaller.
const studioMinWidth, studioMinHeight = 480, 540

// Layout draws the screen over the whole window and runs its actions.
func (d *ShareStudio) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	size := gtx.Constraints.Max
	whole := layout.Dimensions{Size: size}
	if d.fresh {
		d.begin(e)
	}
	if d.set == nil {
		return whole
	}
	d.design = e.Th.Design
	th := e.Th
	if small := min(float32(size.X)/gtx.Metric.PxPerDp/studioMinWidth, float32(size.Y)/gtx.Metric.PxPerDp/studioMinHeight); small < 1 {
		gtx.Metric.PxPerDp *= small
		gtx.Metric.PxPerSp *= small
	}

	spring := th.Spec().Spring.Move
	d.rise.Damping, d.rise.Stiffness, d.rise.Rest = spring.Damping, spring.Stiffness, .001
	if d.rise.Target() == 0 && d.Open && !d.rise.Moving() {
		d.rise.Snap(0)
	}
	d.rise.Set(boolFloat(d.Open))
	up := d.rise.Value(gtx)
	if d.Open {
		d.update(gtx, e)
	} else {
		d.stopSound()
		if up <= .001 {
			d.drop(e)
			gtx.Execute(op.InvalidateCmd{})
			return whole
		}
		gtx = gtx.Disabled()
	}
	if d.set == nil {
		return whole
	}
	d.hear(gtx, e)

	stack := op.Offset(image.Pt(0, int((1-up)*float32(size.Y)))).Push(gtx.Ops)
	defer stack.Pop()
	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	defer area.Pop()
	// nothing under the screen gets the pointer; a press on its ground gives
	// the keyboard back to it
	event.Op(gtx.Ops, &d.backs)
	event.Op(gtx.Ops, &d.keys)
	for {
		raw, ok := gtx.Event(pointer.Filter{Target: &d.backs, Kinds: pointer.Press | pointer.Scroll}, key.FocusFilter{Target: &d.keys})
		if !ok {
			break
		}
		if press, ok := raw.(pointer.Event); ok && press.Kind == pointer.Press {
			gtx.Execute(key.FocusCmd{Tag: &d.keys})
		}
	}
	if !d.focused && d.Open {
		d.focused = true
		gtx.Execute(key.FocusCmd{Tag: &d.keys})
	}
	// A plain fill of the whole window makes Gio 0.10 forget what lies under
	// it but not that layer's opacities, which then eat parts of the screen;
	// a gradient of one colour is not taken for one.
	paint.LinearGradientOp{Stop2: layout.FPt(size), Color1: th.R.Ground, Color2: th.R.Ground}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	cover := ""
	if d.track.Thumbnail != nil {
		cover = *d.track.Thumbnail
	}
	d.back.Paint(gtx, th, e.Art, cover, th.R.Ground, image.Rectangle{Max: size}, [4]int{})

	margin := gtx.Dp(16)
	top := gtx.Dp(64)
	roomy := size.Y > gtx.Dp(620)
	caption, row, strip, foot := gtx.Dp(44), gtx.Dp(48), gtx.Dp(64), gtx.Dp(20)
	if !roomy {
		caption, strip, foot = gtx.Dp(24), gtx.Dp(52), gtx.Dp(12)
	}
	controls := gtx.Dp(dialHeight) + caption + row + gtx.Dp(8) + strip + foot
	at := func(rect image.Rectangle, w layout.Widget) {
		place := op.Offset(rect.Min).Push(gtx.Ops)
		cell := gtx
		cell.Constraints = layout.Exact(rect.Size())
		w(cell)
		place.Pop()
	}
	at(image.Rect(margin, 0, size.X-margin, top), func(gtx layout.Context) layout.Dimensions { return d.layoutTop(gtx, e) })
	at(image.Rect(0, top, size.X, size.Y-controls), func(gtx layout.Context) layout.Dimensions { return d.layoutStage(gtx, e) })
	y := size.Y - controls
	wide := min(size.X-2*margin, gtx.Dp(680))
	left := (size.X - wide) / 2
	at(image.Rect(left, y, left+wide, y+gtx.Dp(dialHeight)), func(gtx layout.Context) layout.Dimensions {
		if d.dial.update(gtx, wide) {
			d.touched, d.done = true, nil
			gtx.Execute(key.FocusCmd{Tag: &d.keys})
		}
		return d.dial.Layout(gtx, th, d.set)
	})
	y += gtx.Dp(dialHeight)
	at(image.Rect(left, y, left+wide, y+caption), func(gtx layout.Context) layout.Dimensions { return d.layoutCaption(gtx, e, roomy) })
	y += caption
	at(image.Rect(left, y, left+wide, y+row), func(gtx layout.Context) layout.Dimensions { return d.layoutRow(gtx, e) })
	y += row + gtx.Dp(8)
	at(image.Rect(left, y, left+wide, y+strip), func(gtx layout.Context) layout.Dimensions {
		now := d.part(gtx.Now)
		start, moving, ended := d.picker.updateStrip(gtx, wide, now)
		d.drag(gtx, start, moving || d.picker.lineHeld, ended)
		return d.picker.layoutStrip(gtx, th, d.part(gtx.Now))
	})
	return whole
}

// part is the section as chosen, for the picker.
func (d *ShareStudio) part(now time.Time) part {
	p := part{start: d.set.song.Position, length: d.runs().Seconds(), whole: d.set.seconds(), marks: d.set.marks, played: d.clock(now)}
	if d.dragging || d.kind() == share.Picture {
		p.played = 0
	}
	if sound, _ := d.set.heard(); sound != nil {
		p.level = sound.Level
	}
	return p
}

// drag takes a start still moving under the hand, or let go.
func (d *ShareStudio) drag(gtx layout.Context, start float64, moving, ended bool) {
	if start != d.set.song.Position {
		d.moved = true
		d.start(start)
	}
	if ended {
		d.start(d.fit(d.set.snap(d.set.song.Position)))
		moving = false
	}
	if d.dragging != moving {
		d.dragging = moving
		d.t0, d.rest = time.Time{}, 0
		gtx.Execute(op.InvalidateCmd{})
	}
}

// layoutTop is the bar with the way out, the song, what to make and Share.
func (d *ShareStudio) layoutTop(gtx layout.Context, e *env.Env) layout.Dimensions {
	th, size := e.Th, gtx.Constraints.Max
	put := func(x int, part recorded) {
		at := op.Offset(image.Pt(x, (size.Y-part.dims.Size.Y)/2)).Push(gtx.Ops)
		part.call.Add(gtx.Ops)
		at.Pop()
	}
	cell := gtx
	cell.Constraints = layout.Constraints{Max: size}
	d.leave.Kind, d.leave.Label = kit.PlaqueQuiet, i18n.T("Cancel")
	if d.done != nil {
		d.leave.Label = i18n.T("Done")
	} else if d.job != nil {
		d.leave.Label = i18n.T("Close")
	}
	leave := record(cell, func(gtx layout.Context) layout.Dimensions { return d.leave.Layout(gtx, th.Theme) })
	d.send.Kind, d.send.Label, d.send.Icon = kit.PlaqueGold, i18n.T("Share"), look.Icon.Share
	if d.job != nil {
		d.send.Kind, d.send.Label, d.send.Icon = kit.PlaqueLine, i18n.T("Stop"), look.Icon.Close
	}
	send := record(cell, func(gtx layout.Context) layout.Dimensions {
		if !d.set.artIn || !d.set.lyrics {
			gtx = gtx.Disabled()
		}
		return d.send.Layout(gtx, th.Theme)
	})
	kinds := record(cell, func(gtx layout.Context) layout.Dimensions {
		if d.job != nil {
			gtx = gtx.Disabled()
		}
		return d.kindBar.Layout(gtx, th.Theme)
	})
	put(0, leave)
	put(size.X-send.dims.Size.X, send)
	kindsAt := size.X - send.dims.Size.X - gtx.Dp(12) - kinds.dims.Size.X
	put(kindsAt, kinds)

	// the song stands in the middle when there is room beside the rest
	thumb, gap := gtx.Dp(40), gtx.Dp(12)
	side := max(leave.dims.Size.X, size.X-kindsAt) + gtx.Dp(24)
	room := size.X - 2*side - thumb - gap
	if room < gtx.Dp(90) {
		return layout.Dimensions{Size: size}
	}
	cell.Constraints = layout.Constraints{Max: image.Pt(min(room, gtx.Dp(260)), size.Y)}
	words := record(cell, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return kit.Label{Style: th.T.Label, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, d.set.song.Title)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return kit.Label{Style: th.T.Detail, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, d.set.song.Artists)
			}),
		)
	})
	x := (size.X - thumb - gap - words.dims.Size.X) / 2
	rect := image.Rect(x, (size.Y-thumb)/2, x+thumb, (size.Y+thumb)/2)
	shape := clip.Outline{Path: look.PartPath(gtx, th, rect, gtx.Dp(th.Cut.Token), th.Spec().Corner.Card)}.Op().Push(gtx.Ops)
	if d.set.artIn {
		look.PaintCardCover(gtx, d.set.art, rect)
	} else {
		paint.Fill(gtx.Ops, th.R.Stone3)
	}
	shape.Pop()
	put(x+thumb+gap, words)
	return layout.Dimensions{Size: size}
}

// layoutCaption names the look under the dial; once the card is out it says
// what to do with it instead.
func (d *ShareStudio) layoutCaption(gtx layout.Context, e *env.Env, roomy bool) layout.Dimensions {
	th, size := e.Th, gtx.Constraints.Max
	cell := gtx
	cell.Constraints = layout.Constraints{Max: size}
	centre := func(part recorded, y int) {
		at := op.Offset(image.Pt((size.X-part.dims.Size.X)/2, y)).Push(gtx.Ops)
		part.call.Add(gtx.Ops)
		at.Pop()
	}
	label := func(style theme.TextStyle, ink nrgba, value string) recorded {
		return record(cell, func(gtx layout.Context) layout.Dimensions {
			return kit.Label{Style: style, Color: ink, MaxLines: 1}.Layout(gtx, th.Theme, value)
		})
	}
	if d.done != nil {
		d.files.Kind, d.files.Small, d.files.Label, d.files.Icon = kit.PlaqueTonal, true, i18n.T("Open folder"), look.Icon.Folder
		line := record(cell, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = 0
					return kit.Label{Style: th.T.Label, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, d.done.message)
				}),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.files.Layout(gtx, th.Theme) }),
			)
		})
		centre(line, max((size.Y-line.dims.Size.Y)/2, 0))
		return layout.Dimensions{Size: size}
	}
	name, hint := d.dial.caption(gtx, d.set.song.Plays)
	if sound, settled := d.set.heard(); settled && sound == nil && d.kind() == share.Video {
		hint = i18n.T("This song gives no sound, so its video is silent")
	}
	first := label(th.T.Label, th.R.Fg, name)
	centre(first, 0)
	if roomy {
		centre(label(th.T.Detail, th.R.Fg2, hint), first.dims.Size.Y)
	}
	return layout.Dimensions{Size: size}
}

// layoutRow is the length button, the line of the whole song and play. A
// picture has no length and does not play, so it has the line alone.
func (d *ShareStudio) layoutRow(gtx layout.Context, e *env.Env) layout.Dimensions {
	size := gtx.Constraints.Max
	side, gap := gtx.Dp(44), gtx.Dp(18)
	edge := func(x int, b *roundButton, name string, icon *widget.Icon, word string) {
		at := op.Offset(image.Pt(x, (size.Y-side)/2)).Push(gtx.Ops)
		cell := gtx
		cell.Constraints = layout.Exact(image.Pt(side, side))
		b.layout(cell, e, name, icon, word)
		at.Pop()
	}
	if d.kind() != share.Picture {
		seconds := strconv.Itoa(int(d.runs().Seconds()))
		edge(0, &d.span, i18n.Tf("%s seconds. Click to change", seconds), nil, seconds)
		icon, name := look.Icon.Pause, i18n.T("Pause")
		if !d.playing {
			icon, name = look.Icon.Play, i18n.T("Play")
		}
		edge(size.X-side, &d.play, name, icon, "")
	}
	middle := op.Offset(image.Pt(side+gap, 0)).Push(gtx.Ops)
	line := gtx
	line.Constraints = layout.Exact(image.Pt(size.X-2*(side+gap), size.Y))
	start, moving, ended := d.picker.updateLine(line, line.Constraints.Max.X, d.part(gtx.Now))
	if moving || ended {
		d.drag(gtx, start, moving, ended)
	}
	d.picker.layoutLine(line, e.Th, d.part(gtx.Now))
	middle.Pop()
	return layout.Dimensions{Size: size}
}

// roundButton is a round button with an icon or a number on it.
type roundButton struct {
	click kit.Click
	plane kit.PressPlane
	tip   look.Tip
	morph look.Morph
}

func (b *roundButton) layout(gtx layout.Context, e *env.Env, name string, icon *widget.Icon, word string) layout.Dimensions {
	th := e.Th
	return b.tip.Layout(gtx, th, e.Overlays, name, func(gtx layout.Context) layout.Dimensions {
		rect := image.Rectangle{Max: gtx.Constraints.Max}
		round, cut := th.Spec().Corner.SwitchKnob, rect.Dx()*29/100
		dims := b.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			semantic.Button.Add(gtx.Ops)
			semantic.LabelOp(name).Add(gtx.Ops)
			look.FillPart(gtx, th, rect, cut, round, veil(th, .16))
			b.plane.Ink = th.R.Fg
			if !th.Engraved() {
				b.plane.Wash(gtx, th.Theme, &b.click, rect, round, false)
			} else if b.click.Hovered() {
				look.FillPart(gtx, th, rect, cut, round, veil(th, .1))
			}
			cell := gtx
			cell.Constraints = layout.Constraints{Max: rect.Max}
			face := record(cell, func(gtx layout.Context) layout.Dimensions {
				if icon != nil {
					return b.morph.Layout(gtx, th, icon, th.R.Fg, 22)
				}
				return kit.Label{Style: th.T.Title, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, word)
			})
			at := op.Offset(rect.Max.Sub(face.dims.Size).Div(2)).Push(gtx.Ops)
			face.call.Add(gtx.Ops)
			at.Pop()
			return layout.Dimensions{Size: rect.Max}
		})
		b.plane.Ring(gtx, th.Theme, &b.click, rect, round)
		return dims
	})
}

// veil is the ink laid thinly over whatever is behind it, to look strength
// strong: Gio mixes in linear light, where the same share of a light ink
// shows far more on dark than a dark one does on light.
func veil(th *look.Theme, strength float64) nrgba {
	alpha := math.Pow(strength, 2.2)
	if !th.R.Dark {
		alpha = 1 - math.Pow(1-strength, 2.2)
	}
	return palette.WithAlpha(th.R.Fg, float32(alpha))
}
