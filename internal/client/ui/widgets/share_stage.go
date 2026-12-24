package widgets

import (
	"image"
	"math"
	"strconv"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/share"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
)

// cardFrameEvery is how often the live card is drawn again.
const cardFrameEvery = time.Second / 30

// liveCard is the card on the screen, drawn by the window itself. It keeps
// its last drawing between frames, and the one before while that fades.
type liveCard struct {
	th    *look.Theme
	ops   [2]op.Ops
	calls [2]op.CallOp
	sizes [2]image.Point
	on    int
	drawn time.Time
	at    time.Duration
	shown cardKey

	pop, fade     anim.Spring
	width, height anim.Spring

	tag              byte
	id               pointer.ID
	pressed, over    bool
	hold, yaw, pitch anim.Spring
	yawTo, pitchTo   float32
	lastSize         image.Point
}

// cardKey is what makes a card another card, not another moment of it.
type cardKey struct {
	look   look.CardLook
	format look.CardFormat
	art    *look.CardArt
}

// update takes the pointer over the card, which leans it, and reports a tap.
func (c *liveCard) update(gtx layout.Context) (tapped bool) {
	for {
		raw, ok := gtx.Event(pointer.Filter{Target: &c.tag, Kinds: pointer.Enter | pointer.Leave | pointer.Move | pointer.Press | pointer.Release | pointer.Drag | pointer.Cancel})
		if !ok {
			return tapped
		}
		ev, ok := raw.(pointer.Event)
		if !ok {
			continue
		}
		switch ev.Kind {
		case pointer.Enter:
			c.over = true
		case pointer.Leave, pointer.Cancel:
			c.over, c.pressed = false, false
		case pointer.Press:
			c.pressed, c.id = true, ev.PointerID
		case pointer.Release:
			tapped = tapped || c.pressed && c.id == ev.PointerID
			c.pressed = false
		}
		if c.lastSize.X > 0 && c.lastSize.Y > 0 {
			c.yawTo = min(max(ev.Position.X/float32(c.lastSize.X)*2-1, -1), 1) * .7
			c.pitchTo = min(max(1-ev.Position.Y/float32(c.lastSize.Y)*2, -1), 1) * .5
		}
	}
}

// draw lays card over rect at moment at of its loop; live says it moves.
func (c *liveCard) draw(gtx layout.Context, e *env.Env, rect image.Rectangle, card share.Card, at time.Duration, live bool) {
	th := e.Th
	spec := th.Spec()
	for _, spring := range []*anim.Spring{&c.pop, &c.fade, &c.hold, &c.yaw, &c.pitch} {
		spring.Damping, spring.Stiffness, spring.Rest = spec.Spring.Move.Damping, spec.Spring.Move.Stiffness, .003
	}
	c.pop.Damping, c.pop.Stiffness = spec.Spring.Mark.Damping*.75, spec.Spring.Mark.Stiffness
	key := cardKey{look: card.Look, format: card.Format, art: card.Art}
	if key != c.shown {
		if c.shown.art != nil {
			c.on = 1 - c.on
			c.pop.Snap(.92)
			c.fade.Snap(1)
		}
		c.shown, c.drawn = key, time.Time{}
	}
	c.pop.Set(1)
	c.fade.Set(0)
	c.hold.Set(0)
	if card.Look.Style == look.CardHolo && c.over && !anim.Reduced() {
		c.hold.Set(1)
		c.yaw.Set(c.yawTo)
		c.pitch.Set(c.pitchTo)
	}
	hold := c.hold.Value(gtx)
	leaning := hold > 0
	card.Look.Hold, card.Look.Yaw, card.Look.Pitch = float64(min(max(hold, 0), 1)), float64(c.yaw.Value(gtx)), float64(c.pitch.Value(gtx))
	card.Look.Preview = true

	if c.th == nil || c.th.Design != card.Design || c.th.Shaper != th.Shaper {
		c.th = look.CardTheme(th.Shaper, card.Design)
	}
	due := c.drawn.Add(cardFrameEvery)
	if c.drawn.IsZero() || (live || leaning || at != c.at) && !gtx.Now.Before(due) {
		ops := &c.ops[c.on]
		ops.Reset()
		macro := op.Record(ops)
		cell := layout.Context{Ops: ops, Source: gtx.Source, Now: gtx.Now, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(card.Format.Size())}
		look.DrawCard(cell, c.th, card.Look, card.Format, card.Song, card.Art, at)
		c.calls[c.on], c.sizes[c.on] = macro.Stop(), card.Format.Size()
		c.drawn, c.at = gtx.Now, at
		due = gtx.Now.Add(cardFrameEvery)
	}
	if live || leaning || at != c.at {
		gtx.Execute(op.InvalidateCmd{At: due})
	}

	pop := c.pop.Value(gtx)
	middle := layout.FPt(rect.Min.Add(rect.Max)).Mul(.5)
	stack := op.Affine(f32.AffineId().Scale(middle, f32.Pt(pop, pop))).Push(gtx.Ops)
	shape := clip.Outline{Path: look.PartPath(gtx, th, rect, gtx.Dp(th.Cut.Large), spec.Corner.Card)}.Op().Push(gtx.Ops)
	c.lay(gtx, c.on, rect)
	if fade := c.fade.Value(gtx); fade > .01 && c.sizes[1-c.on].X > 0 {
		layer := paint.PushOpacity(gtx.Ops, min(fade, 1))
		c.lay(gtx, 1-c.on, rect)
		layer.Pop()
	}
	shape.Pop()
	stack.Pop()
}

// lay covers rect with one kept drawing, from the middle out while the card
// is still changing shape.
func (c *liveCard) lay(gtx layout.Context, i int, rect image.Rectangle) {
	size := layout.FPt(c.sizes[i])
	scale := max(float32(rect.Dx())/size.X, float32(rect.Dy())/size.Y)
	middle := layout.FPt(rect.Min.Add(rect.Max)).Mul(.5)
	stack := op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale)).Offset(middle.Sub(size.Mul(scale / 2)))).Push(gtx.Ops)
	c.calls[i].Add(gtx.Ops)
	stack.Pop()
}

// pick is a small round or square choice beside the card.
type pick struct {
	click kit.Click
	plane kit.PressPlane
	tip   look.Tip
	on    anim.Spring
}

const (
	pickSide unit.Dp = 44
	pickGap  unit.Dp = 12
	railGap  unit.Dp = 24
)

// layoutPick lays one choice out in a square of side px; face draws inside
// it with the ink to use.
func (p *pick) layout(gtx layout.Context, e *env.Env, side int, name string, selected bool, face func(gtx layout.Context, rect image.Rectangle, on float32)) layout.Dimensions {
	th := e.Th
	return p.tip.Layout(gtx, th, e.Overlays, name, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(side, side)
		gtx.Constraints = layout.Exact(size)
		spec := th.Spec()
		p.on.Damping, p.on.Stiffness, p.on.Rest = spec.Spring.Mark.Damping, spec.Spring.Mark.Stiffness, .003
		p.on.Set(boolFloat(selected))
		on := p.on.Value(gtx)
		dims := p.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			semantic.RadioButton.Add(gtx.Ops)
			semantic.LabelOp(name).Add(gtx.Ops)
			semantic.SelectedOp(selected).Add(gtx.Ops)
			face(gtx, image.Rectangle{Max: size}, min(max(on, 0), 1))
			return layout.Dimensions{Size: size}
		})
		return dims
	})
}

func boolFloat(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

// layoutStage draws the card with its shapes on the left and its grounds on
// the right.
func (d *ShareStudio) layoutStage(gtx layout.Context, e *env.Env) layout.Dimensions {
	th, size := e.Th, gtx.Constraints.Max
	c, s := &d.live, d.set
	side, gap, rail := gtx.Dp(pickSide), gtx.Dp(pickGap), gtx.Dp(railGap)
	margin := gtx.Dp(14)
	// the widest a card may be: a square as tall as the stage, so the
	// choices beside it stay where they are whatever its shape
	room := image.Pt(min((size.Y-2*margin)*9/10, size.X-2*(side+rail+margin)), size.Y-2*margin)
	shape := d.format().Size()
	scale := min(float32(room.X)/float32(shape.X), float32(room.Y)/float32(shape.Y))
	spec := th.Spec()
	for _, spring := range []*anim.Spring{&c.width, &c.height} {
		spring.Damping, spring.Stiffness, spring.Rest = spec.Spring.Mark.Damping, spec.Spring.Mark.Stiffness, .5
	}
	want := image.Pt(int(float32(shape.X)*scale), int(float32(shape.Y)*scale))
	if room != d.room {
		// the window changed, not the shape
		d.room = room
		c.width.Snap(float32(want.X))
		c.height.Snap(float32(want.Y))
	}
	c.width.Set(float32(want.X))
	c.height.Set(float32(want.Y))
	card := image.Pt(int(c.width.Value(gtx)), int(c.height.Value(gtx)))
	middle := size.Div(2)
	rect := image.Rectangle{Min: middle.Sub(card.Div(2))}
	rect.Max = rect.Min.Add(card)

	offset := d.clock(gtx.Now)
	at := time.Duration(offset * float64(time.Second))
	face := d.card()
	moving := d.moving()
	if d.kind() == share.Picture || anim.Reduced() && !d.dragging {
		at = look.CardStillAt(face.Look.Style, face.Song)
	}
	if s.artIn {
		bass := float32(.35)
		if moving && face.Song.Spectrum != nil {
			if bands := face.Song.Spectrum(at); len(bands) > 1 {
				bass = (bands[0] + bands[1]) / 2
			}
		}
		glow := rect.Inset(-min(rect.Dx(), rect.Dy()) * 45 / 100)
		strength := float32(.55)
		if !th.R.Dark {
			strength = .3
		}
		look.PaintCardGlow(gtx, s.art, glow, strength*(.7+.6*bass))
	}
	look.PaintCardShadow(gtx, rect, .75)
	corner, cut := spec.Corner.Card, gtx.Dp(th.Cut.Large)
	c.lastSize = rect.Size()
	if s.artIn && s.lyrics {
		c.draw(gtx, e, rect, face, at, moving)
	} else {
		look.FillPart(gtx, th, rect, cut, corner, th.R.Stone3)
		at := op.Offset(middle.Sub(image.Pt(gtx.Dp(16), gtx.Dp(16)))).Push(gtx.Ops)
		kit.Working{Active: true, Size: 32}.Layout(gtx, th.Theme)
		at.Pop()
	}
	target := op.Offset(rect.Min).Push(gtx.Ops)
	hit := clip.Rect(image.Rectangle{Max: rect.Size()}).Push(gtx.Ops)
	event.Op(gtx.Ops, &c.tag)
	pointer.CursorPointer.Add(gtx.Ops)
	semantic.LabelOp(i18n.T("The card. Click for another background")).Add(gtx.Ops)
	hit.Pop()
	target.Pop()

	if job := d.job; job != nil {
		d.layoutProgress(gtx, e, rect, job)
	} else if d.done != nil {
		d.layoutDone(gtx, e, rect)
	}

	left := max(middle.X-room.X/2-rail-side, margin)
	right := size.X - left - side
	top := func(n int) int { return middle.Y - (n*side+(n-1)*gap)/2 }
	for i, format := range look.CardFormats {
		place := op.Offset(image.Pt(left, top(len(look.CardFormats))+i*(side+gap))).Push(gtx.Ops)
		d.shapes[i].layout(gtx, e, side, i18n.Word(format.Name())+": "+i18n.Word(format.Hint()), format == d.format(), func(gtx layout.Context, rect image.Rectangle, on float32) {
			corner := spec.Corner.IconButton
			look.FillPart(gtx, th, rect, gtx.Dp(th.Cut.Token), corner, veil(th, .16+.84*float64(on)))
			ink := palette.Mix(th.R.Fg, th.R.Ground, on)
			d.shapes[i].plane.Ink = ink
			d.shapes[i].plane.Wash(gtx, th.Theme, &d.shapes[i].click, rect, corner, false)
			shape := layout.FPt(format.Size())
			k := float32(gtx.Dp(20)) / max(shape.X, shape.Y)
			w, h := int(shape.X*k+.5), int(shape.Y*k+.5)
			box := image.Rect((side-w)/2, (side-h)/2, (side+w)/2, (side+h)/2)
			line := clip.Stroke{Path: look.PartPath(gtx, th, box, gtx.Dp(2), spec.Corner.Card/4), Width: float32(gtx.Dp(2))}.Op()
			paint.FillShape(gtx.Ops, ink, line)
			d.shapes[i].plane.Ring(gtx, th.Theme, &d.shapes[i].click, rect, corner)
		})
		place.Pop()
	}
	for i, ground := range look.CardGrounds {
		place := op.Offset(image.Pt(right, top(len(look.CardGrounds))+i*(side+gap))).Push(gtx.Ops)
		d.grounds[i].layout(gtx, e, side, i18n.Tf("Background: %s", i18n.Word(ground.Name())), i == d.ground, func(gtx layout.Context, rect image.Rectangle, on float32) {
			round := spec.Corner.SwitchKnob
			inner := rect.Inset(gtx.Dp(3) + int(on*float32(gtx.Dp(3))))
			area := clip.Outline{Path: look.PartPath(gtx, th, inner, inner.Dx()*29/100, round)}.Op().Push(gtx.Ops)
			if s.artIn {
				look.PaintCardGround(gtx, s.art, ground, inner)
			} else {
				paint.Fill(gtx.Ops, th.R.Stone4)
			}
			area.Pop()
			ink := veil(th, .5+.5*float64(on))
			line := clip.Stroke{Path: look.PartPath(gtx, th, rect.Inset(gtx.Dp(2)), rect.Dx()*28/100, round), Width: float32(gtx.Dp(2))}.Op()
			paint.FillShape(gtx.Ops, ink, line)
			d.grounds[i].plane.Ring(gtx, th.Theme, &d.grounds[i].click, rect, round)
		})
		place.Pop()
	}
	return layout.Dimensions{Size: size}
}

// layoutProgress runs a light round the card as it is made, with how far
// along it is on the card.
func (d *ShareStudio) layoutProgress(gtx layout.Context, e *env.Env, rect image.Rectangle, job *shareJob) {
	th := e.Th
	corner, cut := th.Spec().Corner.Card, gtx.Dp(th.Cut.Large)
	d.ran.Damping, d.ran.Stiffness, d.ran.Rest = 1, 60, .001
	d.ran.Set(job.at())
	share := d.ran.Value(gtx)
	edge := rect.Inset(-gtx.Dp(6))
	for _, part := range []struct {
		share float32
		soft  bool
	}{{1, true}, {share, false}} {
		line := clip.Stroke{Path: look.CardEdge(gtx, th, edge, cut+gtx.Dp(3), corner+6, part.share), Width: float32(gtx.Dp(4))}.Op().Push(gtx.Ops)
		if part.soft {
			paint.ColorOp{Color: veil(th, .3)}.Add(gtx.Ops)
		} else {
			paint.LinearGradientOp{Stop1: layout.FPt(edge.Min), Color1: th.Accent.Fill, Stop2: layout.FPt(edge.Max), Color2: look.Warmer(th.Accent.Fill)}.Add(gtx.Ops)
		}
		paint.PaintOp{}.Add(gtx.Ops)
		line.Pop()
	}
	d.badge(gtx, e, rect, strconv.Itoa(int(share*100+.5))+"%")
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(cardFrameEvery)})
}

// badge writes a short word on a plate in the middle of the card.
func (d *ShareStudio) badge(gtx layout.Context, e *env.Env, rect image.Rectangle, value string) {
	th := e.Th
	cell := gtx
	cell.Constraints = layout.Constraints{Max: rect.Size()}
	text := record(cell, func(gtx layout.Context) layout.Dimensions {
		return kit.Label{Style: th.T.Title, Color: th.R.Ground, MaxLines: 1}.Layout(gtx, th.Theme, value)
	})
	pad := image.Pt(gtx.Dp(18), gtx.Dp(9))
	middle := rect.Min.Add(rect.Max).Div(2)
	plate := image.Rectangle{Min: middle.Sub(text.dims.Size.Div(2)).Sub(pad)}
	plate.Max = plate.Min.Add(text.dims.Size).Add(pad.Mul(2))
	look.FillPart(gtx, th, plate, gtx.Dp(th.Cut.Mid), th.Spec().Corner.SwitchKnob, palette.WithAlpha(th.R.Fg, .92))
	at := op.Offset(plate.Min.Add(pad)).Push(gtx.Ops)
	text.call.Add(gtx.Ops)
	at.Pop()
}

// layoutDone shows the card is out: a check that lands on it with a burst,
// gone after a moment, and what to do now, which stays.
func (d *ShareStudio) layoutDone(gtx layout.Context, e *env.Env, rect image.Rectangle) {
	const stay, burst = 1500 * time.Millisecond, 900 * time.Millisecond
	th, spec := e.Th, e.Th.Spec()
	since := gtx.Now.Sub(d.done.at)
	middle := rect.Min.Add(rect.Max).Div(2)
	if since < burst && !anim.Reduced() {
		t := float32(since) / float32(burst)
		out := 1 - (1-t)*(1-t)*(1-t)
		inks := []nrgba{th.Accent.Fill, look.Warmer(th.Accent.Fill), th.R.Gold, th.R.Jade, th.R.Lapis}
		const pieces = 34
		for i := range pieces {
			angle := float64(i)*2.399 + .3
			reach := float32(rect.Dx()+rect.Dy()) * (.22 + .2*float32(i*7%11)/11) * out
			sin, cos := math.Sincos(angle)
			at := layout.FPt(middle).Add(f32.Pt(reach*float32(cos), reach*float32(sin)+float32(gtx.Dp(70))*t*t))
			side := float32(gtx.Dp(unit.Dp(6+i%3*3))) * (1 - t)
			turn := op.Affine(f32.AffineId().Rotate(f32.Point{}, float32(angle)+5*t).Offset(at)).Push(gtx.Ops)
			half := int(side/2 + .5)
			paint.FillShape(gtx.Ops, inks[i%len(inks)], clip.Rect(image.Rect(-half, -half/2-1, half, half/2+1)).Op())
			turn.Pop()
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	if since < stay {
		d.checked.Damping, d.checked.Stiffness, d.checked.Rest = .55, 420, .004
		d.checked.Set(1)
		grow := d.checked.Value(gtx)
		if left := stay - since; left < 160*time.Millisecond && !anim.Reduced() {
			grow *= float32(left) / float32(160*time.Millisecond)
			gtx.Execute(op.InvalidateCmd{})
		}
		side := int(float32(gtx.Dp(84)) * max(grow, 0))
		plate := image.Rectangle{Min: middle, Max: middle}.Inset(-side / 2)
		look.FillPart(gtx, th, plate, side*29/100, spec.Corner.SwitchKnob, th.R.Gold)
		at := op.Offset(middle.Sub(image.Pt(side/4, side/4))).Push(gtx.Ops)
		look.DrawGlyph(gtx, th, look.Icon.Check, th.R.OnGold, side/2, 0, 1)
		at.Pop()
		gtx.Execute(op.InvalidateCmd{At: d.done.at.Add(stay - 160*time.Millisecond)})
		if since > stay-160*time.Millisecond {
			gtx.Execute(op.InvalidateCmd{At: d.done.at.Add(stay)})
		}
	}
}
