package widgets

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
)

type nrgba = color.NRGBA

// sectionPicker chooses the part of the song a card plays: the whole song
// as a line with its best parts marked, and the part itself as a wave that
// slides under a window standing still.
type sectionPicker struct {
	strip, line byte
	id          pointer.ID
	held, moved bool
	from        float32
	startAt     float64
	wheelAt     time.Time
	lineHeld    bool
	lineID      pointer.ID
}

// part is the section as the picker shows it.
type part struct {
	start, length, whole float64
	// played is how far into the section the sound is, in seconds
	played float64
	marks  []float64
	level  func(at float64) (float32, bool)
}

// clampStart keeps a section inside the song.
func clampStart(start, length, whole float64) float64 {
	if whole > 0 {
		start = min(start, whole-length)
	}
	return max(start, 0)
}

// windowWidth is how wide the window over the wave is.
func windowWidth(gtx layout.Context, width int) int { return min(width*11/20, gtx.Dp(330)) }

// updateStrip takes a drag or the wheel over the wave. moving is true while
// the start is still under the hand.
func (p *sectionPicker) updateStrip(gtx layout.Context, width int, now part) (start float64, moving, ended bool) {
	start = now.start
	scale := now.length / float64(windowWidth(gtx, width))
	for {
		raw, ok := gtx.Event(pointer.Filter{
			Target: &p.strip, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
		})
		if !ok {
			break
		}
		ev, ok := raw.(pointer.Event)
		if !ok {
			continue
		}
		switch ev.Kind {
		case pointer.Press:
			if !p.held && (ev.Source != pointer.Mouse || ev.Buttons == pointer.ButtonPrimary) {
				p.held, p.moved, p.id, p.from, p.startAt = true, false, ev.PointerID, ev.Position.X, start
			}
		case pointer.Drag:
			if !p.held || ev.PointerID != p.id {
				continue
			}
			if !p.moved && math.Abs(float64(ev.Position.X-p.from)) > float64(gtx.Dp(3)) {
				p.moved = true
				gtx.Execute(pointer.GrabCmd{Tag: &p.strip, ID: ev.PointerID})
			}
			if p.moved {
				start = clampStart(p.startAt+float64(p.from-ev.Position.X)*scale, now.length, now.whole)
			}
		case pointer.Release, pointer.Cancel:
			if p.held && ev.PointerID == p.id {
				p.held = false
				ended = ended || p.moved
			}
		case pointer.Scroll:
			start = clampStart(start+float64(ev.Scroll.X+ev.Scroll.Y)*scale*.5, now.length, now.whole)
			p.wheelAt = gtx.Now
		}
	}
	if !p.wheelAt.IsZero() {
		// the wheel has no release: it has stopped once it rests a moment
		if rest := p.wheelAt.Add(250 * time.Millisecond); gtx.Now.Before(rest) {
			gtx.Execute(op.InvalidateCmd{At: rest})
		} else {
			p.wheelAt, ended = time.Time{}, true
		}
	}
	return start, p.held && p.moved || !p.wheelAt.IsZero(), ended
}

// layoutStrip draws the wave and its window.
func (p *sectionPicker) layoutStrip(gtx layout.Context, th *look.Theme, now part) layout.Dimensions {
	size := gtx.Constraints.Max
	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	event.Op(gtx.Ops, &p.strip)
	semantic.LabelOp(i18n.Tf("The part of the song, from %s to %s", clockText(now.start), clockText(now.start+now.length))).Add(gtx.Ops)
	pointer.CursorGrab.Add(gtx.Ops)
	defer area.Pop()

	wide := windowWidth(gtx, size.X)
	window := image.Rect((size.X-wide)/2, 0, (size.X+wide)/2, size.Y).Inset(gtx.Dp(2))
	corner, cut := th.Spec().Corner.Card, gtx.Dp(th.Cut.Mid)
	look.FillPart(gtx, th, window, cut, corner, veil(th, .14))

	from, to := th.Accent.Fill, look.Warmer(th.Accent.Fill)
	pitch, bar := gtx.Dp(6), gtx.Dp(3)
	perSecond := float64(window.Dx()) / now.length
	step := float64(pitch) / perSecond
	first := int(math.Ceil((now.start - float64(window.Min.X)/perSecond) / step))
	tall := float64(size.Y) * .74
	for i := max(first, 0); ; i++ {
		at := float64(i) * step
		x := window.Min.X + int((at-now.start)*perSecond)
		if x > size.X || now.whole > 0 && at >= now.whole {
			break
		}
		level, known := float32(0), false
		if now.level != nil {
			for k := range 4 {
				if v, ok := now.level(at + step*float64(k)/4); ok {
					level, known = max(level, v), true
				}
			}
		}
		ink := veil(th, .42)
		inside := x >= window.Min.X && x < window.Max.X
		switch {
		case inside && at-now.start <= now.played:
			ink = palette.Mix(from, to, float32(x-window.Min.X)/float32(window.Dx()))
		case inside:
			ink = veil(th, .92)
		}
		h := math.Pow(float64(level), .8) * tall
		if !known {
			// not in yet: a faint wave of the same step stands in for it
			h = tall * (.16 + .1*math.Abs(math.Sin(float64(i)*1.7)*math.Sin(float64(i)*.43)))
			ink = veil(th, .3)
		}
		// the wave fades out toward both ends of the strip
		if edge := min(x, size.X-x); edge < gtx.Dp(48) {
			ink.A = uint8(int(ink.A) * max(edge, 0) / gtx.Dp(48))
		}
		high := max(int(h), bar)
		rect := image.Rect(x, (size.Y-high)/2, x+bar, (size.Y+high)/2)
		if th.Engraved() {
			paint.FillShape(gtx.Ops, ink, clip.Rect(rect).Op())
		} else {
			paint.FillShape(gtx.Ops, ink, clip.UniformRRect(rect, bar/2).Op(gtx.Ops))
		}
	}
	strokeSlope(gtx, th, window, cut, corner, float32(gtx.Dp(3)), from, to)
	return layout.Dimensions{Size: size}
}

// updateLine takes a press or drag on the line of the whole song.
func (p *sectionPicker) updateLine(gtx layout.Context, width int, now part) (start float64, moving, ended bool) {
	start = now.start
	for {
		raw, ok := gtx.Event(pointer.Filter{Target: &p.line, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		ev, ok := raw.(pointer.Event)
		if !ok {
			continue
		}
		switch ev.Kind {
		case pointer.Press:
			if p.lineHeld || ev.Source == pointer.Mouse && ev.Buttons != pointer.ButtonPrimary {
				continue
			}
			p.lineHeld, p.lineID = true, ev.PointerID
			gtx.Execute(pointer.GrabCmd{Tag: &p.line, ID: ev.PointerID})
		case pointer.Drag:
			if !p.lineHeld || ev.PointerID != p.lineID {
				continue
			}
		case pointer.Release, pointer.Cancel:
			if p.lineHeld && ev.PointerID == p.lineID {
				p.lineHeld, ended = false, true
			}
			continue
		}
		start = lineStart(ev.Position.X, float32(width), float32(gtx.Dp(9)), now)
	}
	return start, p.lineHeld, ended
}

// lineStart is the start a press at x on the whole song's line means: the
// best part marked there, or a section with x in its middle.
func lineStart(x, width, near float32, now part) float64 {
	perSecond := float64(width) / max(now.whole, 1)
	for _, mark := range now.marks {
		if math.Abs(mark*perSecond-float64(x)) <= float64(near) {
			return clampStart(mark, now.length, now.whole)
		}
	}
	return clampStart(float64(x)/perSecond-now.length/2, now.length, now.whole)
}

// layoutLine draws the whole song as a line, its best parts as dots and the
// section on it, with the time the section starts.
func (p *sectionPicker) layoutLine(gtx layout.Context, th *look.Theme, now part) layout.Dimensions {
	size := gtx.Constraints.Max
	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	event.Op(gtx.Ops, &p.line)
	semantic.LabelOp(i18n.T("The whole song")).Add(gtx.Ops)
	pointer.CursorPointer.Add(gtx.Ops)
	defer area.Pop()

	mid, thick := size.Y/2, gtx.Dp(3)
	perSecond := float64(size.X) / max(now.whole, now.length)
	bar := func(x0, x1, thick int, ink nrgba) {
		rect := image.Rect(x0, mid-thick/2, x1, mid-thick/2+thick)
		if th.Engraved() {
			paint.FillShape(gtx.Ops, ink, clip.Rect(rect).Op())
			return
		}
		paint.FillShape(gtx.Ops, ink, clip.UniformRRect(rect, thick/2).Op(gtx.Ops))
	}
	bar(0, size.X, thick, veil(th, .34))
	from := int(now.start * perSecond)
	to := max(int((now.start+now.length)*perSecond), from+gtx.Dp(8))
	bar(from, min(to, size.X), gtx.Dp(7), th.Accent.Fill)
	dot := gtx.Dp(7)
	for _, mark := range now.marks {
		x := int(mark * perSecond)
		ink := th.R.Fg
		if x >= from-dot/2 && x < to {
			ink = look.Warmer(th.Accent.Fill)
		}
		rect := image.Rect(x-dot/2, mid-dot/2, x-dot/2+dot, mid-dot/2+dot)
		look.FillPart(gtx, th, rect, dot*3/10, th.Spec().Corner.SwitchKnob, ink)
	}
	cell := gtx
	cell.Constraints = layout.Constraints{Max: size}
	text := record(cell, func(gtx layout.Context) layout.Dimensions {
		return kit.Label{Style: th.T.MonoSm, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, clockText(now.start))
	})
	x := min(max((from+to-text.dims.Size.X)/2, 0), size.X-text.dims.Size.X)
	if y := mid + gtx.Dp(7); y+text.dims.Size.Y <= size.Y {
		at := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		text.call.Add(gtx.Ops)
		at.Pop()
	}
	return layout.Dimensions{Size: size}
}
