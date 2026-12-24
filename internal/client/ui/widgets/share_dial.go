package widgets

import (
	"image"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
)

// lookChoice is one stop of the dial: a look, or a finish of the Holo card.
type lookChoice struct {
	style  look.CardStyle
	rarity look.CardRarity
	// locked is a finish the song has not earned yet
	locked bool
}

// lookChoices are the dial's stops for a song that earned a finish: the
// looks, then the Holo card in each finish it may wear, best first, then
// the ones still to earn.
func lookChoices(earned look.CardRarity) []lookChoice {
	out := []lookChoice{{style: look.CardSticker}, {style: look.CardWords}, {style: look.CardCover}, {style: look.CardLyrics}, {style: look.CardTyped}}
	for rarity := int(earned); rarity >= 0; rarity-- {
		out = append(out, lookChoice{style: look.CardHolo, rarity: look.CardRarities[rarity]})
	}
	for _, rarity := range look.CardRarities[earned+1:] {
		out = append(out, lookChoice{style: look.CardHolo, rarity: rarity, locked: true})
	}
	return out
}

func (c lookChoice) name() string {
	if c.style == look.CardHolo {
		return i18n.Word(c.rarity.Name() + " card")
	}
	return i18n.Word(c.style.Name())
}

// hint says what the look does, or what the finish took.
func (c lookChoice) hint(plays int) string {
	switch {
	case c.locked:
		left := c.rarity.Plays() - plays
		if left == 1 {
			return i18n.T("1 more play this month unlocks it")
		}
		return i18n.Tf("%d more plays this month unlock it", left)
	case c.style == look.CardHolo && plays == 1:
		return i18n.T("Played once this month")
	case c.style == look.CardHolo && plays > 1:
		return i18n.Tf("Played %d times this month", plays)
	}
	return map[look.CardStyle]string{
		look.CardHolo:    i18n.T("Play the song more to unlock better ones"),
		look.CardCover:   i18n.T("The cover, edge to edge"),
		look.CardSticker: i18n.T("A small label over the colours"),
		look.CardWords:   i18n.T("Every word lands as it is sung"),
		look.CardLyrics:  i18n.T("The lyric cut from the cover"),
		look.CardTyped:   i18n.T("The lyric typed as it is sung"),
	}[c.style]
}

// dial is a row of round choices that turns under a ring in its middle: drag
// it, tap one, or step it. What stands in the ring is chosen.
type dial struct {
	items []lookChoice
	at    int
	// told is the locked item last tapped, whose hint shows until told runs out
	told      int
	toldUntil time.Time

	pos      anim.Spring
	shake    anim.Spring
	tag      byte
	id       pointer.ID
	held     bool
	moved    bool
	from     float32
	startPos float32
	last     float32
	lastAt   time.Duration
	speed    float32
	wheel    float32
}

const (
	dialPitch  unit.Dp = 74
	dialDisc   unit.Dp = 62
	dialHeight unit.Dp = 82
)

// set gives the dial its stops and turns it to at without moving.
func (d *dial) set(items []lookChoice, at int) {
	d.items, d.at = items, at
	d.pos.Snap(float32(at))
}

// open is how many stops can be chosen; the locked ones stand after them.
func (d *dial) open() int {
	n := 0
	for _, item := range d.items {
		if !item.locked {
			n++
		}
	}
	return n
}

// turn brings item at to the middle. A locked one shakes its head instead.
func (d *dial) turn(gtx layout.Context, at int) (changed bool) {
	at = min(max(at, 0), len(d.items)-1)
	if d.items[at].locked {
		d.told, d.toldUntil = at, gtx.Now.Add(2200*time.Millisecond)
		d.shake.Snap(1)
		d.shake.Set(0)
		at = d.open() - 1
		if d.at != at {
			at = d.at
		}
	}
	changed = at != d.at
	d.at = at
	d.pos.Set(float32(at))
	return changed
}

// update takes the pointer over the dial, width px wide, and reports whether
// another stop was chosen.
func (d *dial) update(gtx layout.Context, width int) (changed bool) {
	pitch := float32(gtx.Dp(dialPitch))
	last := float32(d.open() - 1)
	for {
		raw, ok := gtx.Event(pointer.Filter{
			Target: &d.tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}, ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
		})
		if !ok {
			break
		}
		ev, ok := raw.(pointer.Event)
		if !ok {
			continue
		}
		x := ev.Position.X
		switch ev.Kind {
		case pointer.Press:
			if d.held || ev.Buttons != pointer.ButtonPrimary && ev.Source == pointer.Mouse {
				continue
			}
			d.held, d.moved, d.id = true, false, ev.PointerID
			d.from, d.startPos, d.last, d.lastAt, d.speed = x, d.pos.Value(gtx), x, ev.Time, 0
		case pointer.Drag:
			if !d.held || ev.PointerID != d.id {
				continue
			}
			if !d.moved && math.Abs(float64(x-d.from)) > float64(gtx.Dp(5)) {
				d.moved = true
				gtx.Execute(pointer.GrabCmd{Tag: &d.tag, ID: ev.PointerID})
			}
			if !d.moved {
				continue
			}
			if dt := float32((ev.Time - d.lastAt).Seconds()); dt > 0 {
				d.speed += ((d.last-x)/pitch/dt - d.speed) * .5
				d.last, d.lastAt = x, ev.Time
			}
			pos := d.startPos + (d.from-x)/pitch
			// past either end the dial gives way, but less and less
			switch {
			case pos < 0:
				pos = -.7 * (1 - 1/(1-pos))
			case pos > last:
				pos = last + .7*(1-1/(1+pos-last))
			}
			d.pos.Snap(pos)
			if at := int(min(max(pos, 0), last) + .5); at != d.at {
				d.at, changed = at, true
			}
		case pointer.Release, pointer.Cancel:
			if !d.held || ev.PointerID != d.id {
				continue
			}
			d.held = false
			if d.moved {
				to := int(math.Round(float64(min(max(d.pos.Value(gtx)+d.speed*.12, 0), last))))
				changed = d.turn(gtx, to) || changed
				continue
			}
			if ev.Kind == pointer.Release {
				hit := int(math.Round(float64(d.pos.Value(gtx) + (x-float32(width)/2)/pitch)))
				if hit >= 0 && hit < len(d.items) {
					changed = d.turn(gtx, hit) || changed
				}
			}
		case pointer.Scroll:
			d.wheel += ev.Scroll.X + ev.Scroll.Y
			if notch := float32(gtx.Dp(36)); d.wheel >= notch || d.wheel <= -notch {
				step := 1
				if d.wheel < 0 {
					step = -1
				}
				d.wheel = 0
				if to := d.at + step; to >= 0 && to <= int(last) {
					changed = d.turn(gtx, to) || changed
				}
			}
		}
	}
	return changed
}

// caption is the name and hint under the dial: the chosen look's, or for a
// moment those of a locked one just tapped.
func (d *dial) caption(gtx layout.Context, plays int) (name, hint string) {
	item := d.items[d.at]
	if gtx.Now.Before(d.toldUntil) && d.told < len(d.items) {
		item = d.items[d.told]
		gtx.Execute(op.InvalidateCmd{At: d.toldUntil})
	}
	return item.name(), item.hint(plays)
}

// Layout draws the discs over the width it is given.
func (d *dial) Layout(gtx layout.Context, th *look.Theme, s *shareSong) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(dialHeight))
	spec := th.Spec()
	d.pos.Damping, d.pos.Stiffness, d.pos.Rest = spec.Spring.Mark.Damping, spec.Spring.Mark.Stiffness, .002
	d.shake.Damping, d.shake.Stiffness, d.shake.Rest = .22, 1500, .004
	pos, shake := d.pos.Value(gtx), d.shake.Value(gtx)

	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	event.Op(gtx.Ops, &d.tag)
	semantic.LabelOp(i18n.Tf("Look: %s", d.items[d.at].name())).Add(gtx.Ops)
	pointer.CursorGrab.Add(gtx.Ops)
	pitch, disc := float32(gtx.Dp(dialPitch)), gtx.Dp(dialDisc)
	middle := f32.Pt(float32(size.X)/2, float32(size.Y)/2)
	reach := float32(size.X)/2 - float32(disc)/3
	for i, item := range d.items {
		away := float32(i) - pos
		x := middle.X + away*pitch
		if gtx.Now.Before(d.toldUntil) && i == d.told {
			x += shake * float32(gtx.Dp(7))
		}
		edge := (reach - float32(math.Abs(float64(x-middle.X)))) / pitch
		if edge <= -.6 {
			continue
		}
		near := 1 - min(float32(math.Abs(float64(away))), 1)
		scale := .78 + .22*near
		fade := min(max(edge+.6, 0), 1)
		stack := op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale)).Offset(f32.Pt(x, middle.Y))).Push(gtx.Ops)
		if fade < 1 {
			layer := paint.PushOpacity(gtx.Ops, fade)
			d.disc(gtx, th, s, item, disc, near)
			layer.Pop()
		} else {
			d.disc(gtx, th, s, item, disc, near)
		}
		stack.Pop()
	}
	// the ring stays; the discs turn under it
	ring := image.Rectangle{Min: middle.Round(), Max: middle.Round()}.Inset(-disc/2 - gtx.Dp(6))
	strokeSlope(gtx, th, ring, ring.Dx()*29/100, spec.Corner.SwitchKnob, float32(gtx.Dp(3)), th.Accent.Fill, look.Warmer(th.Accent.Fill))
	area.Pop()
	return layout.Dimensions{Size: size}
}

// disc draws one stop round the origin; near is how close to chosen it is.
func (d *dial) disc(gtx layout.Context, th *look.Theme, s *shareSong, item lookChoice, side int, near float32) {
	rect := image.Rect(-side/2, -side/2, side-side/2, side-side/2)
	cut, corner := side*29/100, th.Spec().Corner.SwitchKnob
	plane := palette.Mix(palette.Mix(th.R.Stone4, th.R.Fg, .08), th.R.Fg, near)
	ink := palette.Mix(th.R.Fg, th.R.Ground, near)
	glyph := func(icon *widget.Icon, size int) {
		at := op.Offset(image.Pt(-size/2, -size/2)).Push(gtx.Ops)
		look.DrawGlyph(gtx, th, icon, ink, size, 0, 1)
		at.Pop()
	}
	word := func(value string, mono bool, share float32) {
		style := th.T.Title
		if mono {
			style = th.T.Mono
		}
		style.Face.Weight = font.Bold
		style.Size = unit.Sp(float32(side) * share / gtx.Metric.PxPerSp)
		style.Line = style.Size
		cell := gtx
		cell.Constraints = layout.Constraints{Max: image.Pt(side*2, side*2)}
		text := record(cell, func(gtx layout.Context) layout.Dimensions {
			return kit.Label{Style: style, Color: ink, MaxLines: 1}.Layout(gtx, th.Theme, value)
		})
		at := op.Offset(image.Pt(-text.dims.Size.X/2, -text.dims.Size.Y/2)).Push(gtx.Ops)
		text.call.Add(gtx.Ops)
		at.Pop()
	}
	if item.style == look.CardHolo || item.style == look.CardCover {
		shape := clip.Outline{Path: look.PartPath(gtx, th, rect, cut, corner)}.Op().Push(gtx.Ops)
		switch {
		case !s.artIn:
			paint.Fill(gtx.Ops, plane)
		case item.style == look.CardCover:
			look.PaintCardCover(gtx, s.art, rect)
		default:
			look.PaintImage(gtx, s.foils[item.rarity], rect)
			if item.locked {
				paint.Fill(gtx.Ops, palette.WithAlpha(th.R.Ground, .72))
			}
		}
		shape.Pop()
		if item.locked {
			ink = palette.Mix(th.R.Fg, th.R.Ground, .25)
			glyph(shareIcons.lock, side*36/100)
		}
		return
	}
	look.FillPart(gtx, th, rect, cut, corner, plane)
	switch item.style {
	case look.CardSticker:
		glyph(shareIcons.sticker, side*46/100)
	case look.CardWords:
		word("AA", false, .42)
	case look.CardLyrics:
		glyph(look.Icon.Lyrics, side*44/100)
	case look.CardTyped:
		word("ab|", true, .32)
	}
}

// strokeSlope draws a line round rect in the style's shape, from one colour
// at its top left to another at its bottom right.
func strokeSlope(gtx layout.Context, th *look.Theme, rect image.Rectangle, cut int, corner, width float32, from, to nrgba) {
	line := clip.Stroke{Path: look.PartPath(gtx, th, rect, cut, corner), Width: width}.Op().Push(gtx.Ops)
	paint.LinearGradientOp{Stop1: layout.FPt(rect.Min), Color1: from, Stop2: layout.FPt(rect.Max), Color2: to}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	line.Pop()
}
