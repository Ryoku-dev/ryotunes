package recap

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

// The reel tells the week the way an Instagram reel tells a day and Spotify
// Wrapped tells a year: a page per beat of the story, kinetic type rising
// on the emphasized curve, the page's own song playing while it stands,
// eight seconds to the turn. Tap anywhere hurries it; the last page offers
// the whole week as a queue.

// storyPageMs is how long a page holds before it turns.
const storyPageMs = 8 * time.Second

const (
	storyEnterMs   = 300 * time.Millisecond
	storyStepMs    = 80 * time.Millisecond
	storySwapMs    = 400 * time.Millisecond
	storyRise      = unit.Dp(24)
	storyCover     = unit.Dp(264)
	storyHintDelay = 2 * time.Second
	storyWidth     = unit.Dp(640)
)

// reelPage is one page: its key, the song it plays once on arrival, and
// its drawing.
type reelPage struct {
	id    string
	track *model.Track
	cover string
	draw  func(gtx layout.Context, e *env.Env, since time.Duration) layout.Dimensions
}

// reel is the page machine, living inside the recap page and taking the
// whole pane while open.
type reel struct {
	open      bool
	index     int
	started   time.Time
	tap       kit.Click
	closeBtn  kit.IconPlaque
	play      kit.Plaque
	done      kit.Plaque
	pages     []reelPage
	built     uint64
	pending   int
	sounding  string
	swap      look.Swap
	backdrop  look.Backdrop
	stage     look.Stage
	tint      look.Accent
	tintFrom  look.Accent
	tintTo    look.Accent
	tintTween anim.Tween
	tintSet   bool
}

// begin opens the story from its first page.
func (r *reel) begin(p *Page, e *env.Env, now time.Time) {
	r.build(p, e, 0)
	r.openAt(now, 0)
}

// openAt opens the story at one page, for deep links (recap:reel:3). The
// page waits for the week's data: until it lands the reel keeps its
// requested index as pending, so the link cannot be clamped against an
// empty story.
func (r *reel) openAt(now time.Time, index int) {
	r.open = true
	r.pending = index
	r.started = now
}

// Close ends the reel. The song a page started keeps playing: a reel's
// audio outlives its frames, and the player bar is the way to stop it.
func (r *reel) Close() { r.open = false }

// build lays out the week's story; empty chapters drop out.
func (r *reel) build(p *Page, e *env.Env, revision uint64) {
	if r.built == revision && len(r.pages) > 0 {
		return
	}
	r.built = revision
	r.pages = nil
	week := p.recap
	anchor := ""
	if len(week.Songs) > 0 {
		anchor = thumbnailURL(week.Songs[0].Track)
	}
	r.pages = append(r.pages, reelPage{id: "intro", cover: anchor, draw: func(gtx layout.Context, e *env.Env, since time.Duration) layout.Dimensions {
		th := e.Th
		return r.stack(gtx, th, since,
			reelHead(th, dayRange(week.FirstDate)),
			reelText(th, th.T.Section, th.R.Fg, i18n.T("Your week in music")),
			reelText(th, th.T.Body, th.R.Fg2, acrossPlays(listenTime(week.TotalMs), week.Plays)),
		)
	}})
	for index, song := range week.Songs {
		page := song
		track := page.Track
		r.pages = append(r.pages, reelPage{
			id:    "song-" + strconv.Itoa(index),
			track: &track,
			cover: thumbnailURL(track),
			draw: func(gtx layout.Context, e *env.Env, since time.Duration) layout.Dimensions {
				return r.songPage(gtx, e, since, page)
			},
		})
	}
	if len(week.Artists) > 0 {
		artist := week.Artists[0]
		if track := p.trackByArtist(artist.Name); track != nil {
			heard := *track
			r.pages = append(r.pages, reelPage{
				id:    "artist",
				track: &heard,
				cover: thumbnailURL(heard),
				draw: func(gtx layout.Context, e *env.Env, since time.Duration) layout.Dimensions {
					th := e.Th
					return r.stack(gtx, th, since,
						reelHead(th, i18n.T("The voice of the week")),
						reelText(th, th.T.Section, th.R.Fg, artist.Name),
						reelText(th, th.T.Body, th.R.Fg2, listenTime(artist.Ms)+" · "+songCount(artist.Songs)),
					)
				},
			})
		}
	}
	var fresh []model.RecapTrack
	for _, song := range week.Songs {
		if song.New {
			fresh = append(fresh, song)
		}
	}
	if len(fresh) > 0 {
		heard := fresh[0].Track
		r.pages = append(r.pages, reelPage{
			id:    "new",
			track: &heard,
			cover: thumbnailURL(heard),
			draw: func(gtx layout.Context, e *env.Env, since time.Duration) layout.Dimensions {
				return r.newPage(gtx, e, since, fresh)
			},
		})
	}
	if week.Hours != nil {
		r.pages = append(r.pages, reelPage{id: "hours", cover: anchor, draw: func(gtx layout.Context, e *env.Env, since time.Duration) layout.Dimensions {
			return r.hoursPage(gtx, e, since, week)
		}})
	}
	r.pages = append(r.pages, reelPage{id: "outro", cover: anchor, draw: func(gtx layout.Context, e *env.Env, since time.Duration) layout.Dimensions {
		return r.outroPage(gtx, e, since, p)
	}})
	if r.pending >= 0 {
		r.index = min(r.pending, len(r.pages)-1)
		r.pending = -1
		r.started = time.Now()
	}
	if r.index >= len(r.pages) {
		r.index = len(r.pages) - 1
	}
}

// update turns pages: tap advances, arrows step, Escape ends. A page holds
// eight seconds unless the reader prefers no motion, and then the reel
// waits for them.
func (r *reel) update(gtx layout.Context, p *Page) {
	if gtx.Focused(&r.tap.Clickable) {
		for {
			raw, ok := gtx.Event(
				key.Filter{Focus: &r.tap.Clickable, Name: key.NameEscape},
				key.Filter{Focus: &r.tap.Clickable, Name: key.NameRightArrow},
				key.Filter{Focus: &r.tap.Clickable, Name: key.NameReturn},
				key.Filter{Focus: &r.tap.Clickable, Name: key.NameSpace},
				key.Filter{Focus: &r.tap.Clickable, Name: key.NameLeftArrow},
			)
			if !ok {
				break
			}
			pressed, ok := raw.(key.Event)
			if !ok || pressed.State != key.Press {
				continue
			}
			switch pressed.Name {
			case key.NameEscape:
				r.Close()
			case key.NameRightArrow, key.NameReturn, key.NameSpace:
				r.turn(1, gtx.Now)
			case key.NameLeftArrow:
				r.turn(-1, gtx.Now)
			}
		}
	}
	if r.tap.Clicked(gtx) {
		r.turn(1, gtx.Now)
	}
	if r.closeBtn.Clicked(gtx) {
		r.Close()
	}
	if anim.Reduced() {
		return
	}
	if r.index+1 < len(r.pages) && gtx.Now.Sub(r.started) >= storyPageMs {
		r.turn(1, gtx.Now)
	}
	gtx.Execute(op.InvalidateCmd{})
}

func (r *reel) turn(delta int, now time.Time) {
	next := r.index + delta
	if next < 0 {
		next = 0
	}
	if next >= len(r.pages) {
		next = len(r.pages) - 1
	}
	if next == r.index {
		return
	}
	r.index = next
	r.started = now
}

// Layout takes the whole pane: the story under a tap field, the pour line
// filling the page's eight seconds, the quiet close in the corner.
func (r *reel) Layout(gtx layout.Context, e *env.Env, p *Page) layout.Dimensions {
	th := e.Th
	r.update(gtx, p)
	if !r.open {
		return layout.Dimensions{}
	}
	if len(r.pages) == 0 {
		r.Close()
		return layout.Dimensions{}
	}
	size := gtx.Constraints.Max
	page := r.pages[r.index]
	if page.track != nil && page.id != r.sounding {
		r.sounding = page.id
		act.Play(e, *page.track)
	}
	if !gtx.Focused(&r.tap.Clickable) {
		gtx.Execute(key.FocusCmd{Tag: &r.tap.Clickable})
	}
	tint := r.resolveTint(gtx, e, page.cover)
	cuts := [4]int{}
	return look.FieldBackdrop(gtx, th, tint, cuts, &r.backdrop, e.Art, page.cover, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = size
		return r.tap.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			dims := r.swap.Layout(gtx, th, page.id, storyRise, storySwapMs, func(gtx layout.Context, _ string) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return page.draw(gtx, e, gtx.Now.Sub(r.started))
				})
			})
			r.chrome(gtx, e, th, size)
			r.pour(gtx, th, size)
			return dims
		})
	})
}

// chrome is the corner close and the one-line hint, the hint waiting two
// seconds so the first page lands before the instructions do.
func (r *reel) chrome(gtx layout.Context, e *env.Env, th *look.Theme, size image.Point) {
	r.closeBtn.Kind, r.closeBtn.Icon, r.closeBtn.Description = kit.PlaqueQuiet, look.Icon.Close, i18n.T("End the reel")
	cell := gtx
	cell.Constraints = layout.Exact(image.Pt(gtx.Dp(48), gtx.Dp(48)))
	stack := op.Offset(image.Pt(size.X-cell.Constraints.Max.X-gtx.Dp(8), gtx.Dp(8))).Push(gtx.Ops)
	r.closeBtn.Layout(cell, th.Theme)
	stack.Pop()
	hintCell := gtx
	hintCell.Constraints = layout.Constraints{Max: image.Pt(size.X, gtx.Dp(20))}
	stack2 := op.Offset(image.Pt(0, size.Y-gtx.Dp(36))).Push(gtx.Ops)
	layout.Center.Layout(hintCell, func(gtx layout.Context) layout.Dimensions {
		alpha := clampF(float32(gtx.Now.Sub(r.started)-storyHintDelay) / float32(400*time.Millisecond))
		return kit.Label{Style: th.NumSm(), Color: palette.WithAlpha(th.R.Fg3, alpha), MaxLines: 1}.Layout(gtx, th.Theme,
			i18n.T("click to continue · esc to end"))
	})
	stack2.Pop()
}

// pour draws the page's eight seconds as a line under the story. The last
// page waits for the reader, so it pours nothing.
func (r *reel) pour(gtx layout.Context, th *look.Theme, size image.Point) {
	if anim.Reduced() || r.index+1 >= len(r.pages) {
		return
	}
	fraction := float32(gtx.Now.Sub(r.started)) / float32(storyPageMs)
	if fraction > 1 {
		fraction = 1
	}
	width := int(float32(size.X-gtx.Dp(80)) * fraction)
	if width < 1 {
		return
	}
	bounds := image.Rect(gtx.Dp(40), size.Y-gtx.Dp(14), gtx.Dp(40)+width, size.Y-gtx.Dp(12))
	cut := gtx.Dp(th.Cut.Token)
	paint.FillShape(gtx.Ops, th.Accent.Ink, clip.Outline{Path: kit.Shape(gtx, th.Theme, bounds, cut, cut, cut, cut)}.Op())
}

// stack centers a page's lines and staggers their entrance: each rises on
// the emphasized decelerate, one step after the line above.
func (r *reel) stack(gtx layout.Context, th *look.Theme, since time.Duration, lines ...layout.Widget) layout.Dimensions {
	children := make([]layout.FlexChild, 0, 2*len(lines))
	for index, line := range lines {
		step, child := index, line
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			progress := storyProgress(th, since, step)
			rise := float32(gtx.Dp(storyRise)) * (1 - progress)
			stack := op.Affine(f32.AffineId().Offset(f32.Pt(0, rise))).Push(gtx.Ops)
			opacity := paint.PushOpacity(gtx.Ops, progress)
			dims := child(gtx)
			opacity.Pop()
			stack.Pop()
			return dims
		}))
		if index+1 < len(lines) {
			children = append(children, layout.Rigid(layout.Spacer{Height: th.Sp.S2}.Layout))
		}
	}
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(storyWidth)), gtx.Constraints.Max.Y)}
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(cell, children...)
}

// songPage pastes the cover big, the name under it, and the time it took.
func (r *reel) songPage(gtx layout.Context, e *env.Env, since time.Duration, song model.RecapTrack) layout.Dimensions {
	th := e.Th
	size := gtx.Dp(storyCover)
	cover := func(gtx layout.Context) layout.Dimensions {
		return r.stage.Layout(gtx, th, image.Pt(size, size), look.Shape{Cut: 16}, func(gtx layout.Context) layout.Dimensions {
			cell := gtx
			cell.Constraints = layout.Exact(image.Pt(size, size))
			angle := tapeAngle(song.Track.VideoID)
			if anim.Reduced() {
				angle = 0
			}
			stack := op.Affine(f32.AffineId().Rotate(f32.Point{X: float32(size) / 2, Y: float32(size) / 2}, angle)).Push(cell.Ops)
			look.Art(cell, th, e.Art, thumbnailURL(song.Track), image.Pt(size, size), look.Shape{Cut: 16})
			stack.Pop()
			return layout.Dimensions{Size: image.Pt(size, size)}
		})
	}
	return r.stack(gtx, th, since,
		cover,
		reelText(th, th.T.Section, th.R.Fg, song.Track.Title),
		reelText(th, th.T.Body, th.R.Fg2, song.Track.Artists),
		reelText(th, th.Num(), th.Accent.Ink, thisWeek(listenTime(song.Ms), song.Plays)),
	)
}

// newPage names what the week introduced.
func (r *reel) newPage(gtx layout.Context, e *env.Env, since time.Duration, fresh []model.RecapTrack) layout.Dimensions {
	th := e.Th
	lines := []layout.Widget{
		reelHead(th, i18n.T("First heard this week")),
	}
	for _, song := range fresh[:min(3, len(fresh))] {
		line := song
		lines = append(lines, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(reelText(th, th.T.Section, th.R.Fg, line.Track.Title)),
				layout.Rigid(reelText(th, th.T.Detail, th.R.Fg2, line.Track.Artists)),
			)
		})
	}
	return r.stack(gtx, th, since, lines...)
}

// hoursPage tells when the week listened, engraved like the days.
func (r *reel) hoursPage(gtx layout.Context, e *env.Env, since time.Duration, week model.WeekRecap) layout.Dimensions {
	th := e.Th
	values := make([]float64, len(week.Hours))
	for hour, ms := range week.Hours {
		values[hour] = float64(ms) / 60_000
	}
	ticks := make([]string, len(week.Hours))
	for hour := range ticks {
		if hour%6 == 0 {
			ticks[hour] = pad2(hour)
		}
	}
	chart := func(gtx layout.Context) layout.Dimensions {
		width := min(gtx.Constraints.Max.X, gtx.Dp(560))
		cell := gtx
		cell.Constraints = layout.Constraints{Max: image.Pt(width, gtx.Constraints.Max.Y)}
		return kit.EngravedChart{Values: values, Min: 0, Max: math.NaN(), Height: 44, Ticks: ticks}.Layout(cell, th.Theme)
	}
	return r.stack(gtx, th, since,
		reelHead(th, i18n.T("When you listened")),
		reelText(th, th.T.Section, th.R.Fg, hourTitle(week.PeakHour)),
		chart,
	)
}

// outroPage ends the story where Valen's does: play these, or done.
func (r *reel) outroPage(gtx layout.Context, e *env.Env, since time.Duration, p *Page) layout.Dimensions {
	th := e.Th
	week := p.recap
	actions := func(gtx layout.Context) layout.Dimensions {
		r.play.Kind, r.play.Icon, r.play.Label = kit.PlaqueGold, look.Icon.Play, i18n.T("Play these")
		r.done.Kind, r.done.Label = kit.PlaqueQuiet, i18n.T("Done")
		dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				size := r.play.Layout(gtx, th.Theme)
				if r.play.Clicked(gtx) {
					act.PlayCollection(e, p.weekTracks(), 0, "recap", weekSource, false, nil)
					r.Close()
				}
				return size
			}),
			layout.Rigid(layout.Spacer{Width: th.Sp.S3}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				size := r.done.Layout(gtx, th.Theme)
				if r.done.Clicked(gtx) {
					r.Close()
				}
				return size
			}),
		)
		return dims
	}
	return r.stack(gtx, th, since,
		reelHead(th, dayRange(week.FirstDate)),
		reelText(th, th.T.Section, th.R.Fg, i18n.T("That was your week")),
		reelText(th, th.T.Body, th.R.Fg2, kept(len(week.Songs), listenTime(week.TotalMs))),
		actions,
	)
}

// storyProgress is a line's entrance: 0 hidden, 1 stood, on the
// emphasized decelerate; reduced motion stands everything at once.
func storyProgress(th *look.Theme, since time.Duration, index int) float32 {
	if anim.Reduced() {
		return 1
	}
	local := since - time.Duration(index)*storyStepMs
	if local <= 0 {
		return 0
	}
	if local >= storyEnterMs {
		return 1
	}
	return th.EaseOpen(float32(local) / float32(storyEnterMs))
}

// reelHead is a page's small line over its words, in capitals in Lithic.
func reelHead(th *look.Theme, value string) layout.Widget {
	if th.Engraved() {
		value = strings.ToUpper(value)
	}
	return reelText(th, th.NumSm(), th.R.Fg2, value)
}

// reelText is a centered label widget in the reel's column.
func reelText(th *look.Theme, style theme.TextStyle, ink color.NRGBA, value string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		maxLines := 2
		if style == th.NumSm() || style == th.Num() {
			maxLines = 1
		}
		return kit.Label{Style: style, Color: ink, MaxLines: maxLines, Align: text.Middle}.Layout(gtx, th.Theme, value)
	}
}

// hourTitle names the week's hour in one line.
func hourTitle(hour int) string {
	if hour < 0 {
		return i18n.T("All hours")
	}
	return i18n.Tf("Mostly at %s:00", pad2(hour))
}

func songCount(n int) string {
	if n == 1 {
		return i18n.T("1 song")
	}
	return i18n.Tf("%d songs", n)
}

func acrossPlays(time string, plays int) string {
	if plays == 1 {
		return i18n.Tf("%s across 1 play", time)
	}
	return i18n.Tf("%s across %d plays", time, plays)
}

func thisWeek(time string, plays int) string {
	if plays == 1 {
		return i18n.Tf("%s this week · 1 play", time)
	}
	return i18n.Tf("%s this week · %d plays", time, plays)
}

func kept(songs int, time string) string {
	if songs == 1 {
		return i18n.Tf("1 song kept, %s heard", time)
	}
	return i18n.Tf("%d songs kept, %s heard", songs, time)
}

func clampF(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// resolveTint keeps the field's colour flowing between pages: the cover's
// own palette when it has been sampled, the app accent otherwise, crossed
// on the field's chisel tween like the library hero does.
func (r *reel) resolveTint(gtx layout.Context, e *env.Env, cover string) look.Accent {
	target := e.Th.Accent
	if cover != "" && e.Art != nil {
		if pal, ready := e.Art.Palette(cover); ready && (pal.Vibrant.A != 0 || pal.Dominant.A != 0) {
			target = e.Th.ArtAccent(pal)
		}
	}
	if !r.tintSet {
		r.tint, r.tintFrom, r.tintTo = target, target, target
		r.tintTween = anim.Tween{Duration: e.Th.Motion.Field, Ease: e.Th.EaseTint}
		r.tintSet = true
		return r.tint
	}
	if r.tintTo != target {
		r.tintFrom, r.tintTo = r.tint, target
		r.tintTween = anim.Tween{Duration: e.Th.Motion.Field, Ease: e.Th.EaseTint}
		r.tintTween.Set(gtx, 0)
		r.tintTween.Set(gtx, 1)
	}
	progress := r.tintTween.Value(gtx)
	r.tint = look.Accent{
		Fill:  palette.Mix(r.tintFrom.Fill, r.tintTo.Fill, progress),
		On:    palette.Mix(r.tintFrom.On, r.tintTo.On, progress),
		Ink:   palette.Mix(r.tintFrom.Ink, r.tintTo.Ink, progress),
		Field: palette.Mix(r.tintFrom.Field, r.tintTo.Field, progress),
	}
	return r.tint
}

// tapeAngle is the page cover's static lean, seeded by the track id so the
// same song is always pasted up the same way: a few degrees, never more.
func tapeAngle(id string) float32 {
	h := uint32(2166136261)
	for i := 0; i < len(id); i++ {
		h ^= uint32(id[i])
		h *= 16777619
	}
	return float32(int(h)%9-4) * math.Pi / 180 * 0.6
}
