package look

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// The stage dresses the now playing cover with calm depth: the poster sits
// on a soft contact shadow, and the hand reaching for it lifts it a little
// toward the pointer. Nothing pulses with the music and nothing moves at
// rest; the only answer is the hover, which settles back (CONTRACT,
// Micro-interactions). The library draws no such composite, so it is
// app-owned here.
const (
	// stageLift is the share of its size the cover grows by under the
	// pointer, and stageRise the dp it comes up. Both stay small enough to
	// read as depth, not as motion.
	stageLift = .012
	stageRise = 2
	// stageShadow is the contact shadow: three strokes of widening weight
	// and darkening ink under the cover, dropped a little below it, faking
	// a soft blur with layers the way the cut corners fake a chamfer.
	stageShadowDrop = 3
	stageShadowMax  = .12
)

type stageShadowLayer struct {
	side  unit.Dp
	alpha float32
}

var stageShadowLayers = []stageShadowLayer{
	{side: 14, alpha: .035},
	{side: 8, alpha: .055},
	{side: 3, alpha: .075},
}

// Stage retains the now playing cover's hover state.
type Stage struct {
	tag     struct{}
	hovered bool
	hover   anim.Tween
	ready   bool
}

// Layout draws w, the cover at size in shape, lifted over its shadow while
// the pointer rests on it.
func (s *Stage) Layout(gtx layout.Context, th *Theme, size image.Point, shape Shape, w layout.Widget) layout.Dimensions {
	if size.X <= 0 || size.Y <= 0 || anim.Reduced() {
		s.rest()
		return w(gtx)
	}
	s.track(gtx)
	if !s.ready {
		s.ready = true
		s.hover.Set(gtx, boolFloat(s.hovered))
	}
	s.hover.Duration = th.Motion.Move
	if s.hovered {
		s.hover.Duration = th.Motion.Quick
	}
	s.hover.Ease = anim.EaseOutCubic
	s.hover.Set(gtx, boolFloat(s.hovered))
	hover := s.hover.Value(gtx)

	lift := 1 + stageLift*hover
	rise := float32(gtx.Dp(stageRise)) * hover
	centre := f32.Pt(float32(size.X)/2, float32(size.Y)/2)
	matrix := f32.AffineId().Offset(f32.Pt(0, -rise)).Scale(centre, f32.Pt(lift, lift))

	stack := op.Affine(matrix).Push(gtx.Ops)
	s.drawShadow(gtx, th, size, shape, hover)
	child := gtx
	child.Constraints = layout.Exact(size)
	dims := w(child)
	// A pass filter over the cover: clicks and plates stay with PlayArt,
	// the stage only reads where the pointer rests.
	area := clip.Rect(image.Rectangle{Max: dims.Size}).Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, &s.tag)
	pass.Pop()
	area.Pop()
	stack.Pop()
	return dims
}

// rest parks the stage without motion, for a cover too small or a desktop
// that asked motion be reduced.
func (s *Stage) rest() {
	s.hovered = false
	s.hover = anim.Tween{}
	s.ready = false
}

// track reads the pointer. A finger on a cover is a press (PlayArt answers
// it), so touch never lifts.
func (s *Stage) track(gtx layout.Context) {
	for {
		raw, ok := gtx.Event(pointer.Filter{Target: &s.tag, Kinds: pointer.Enter | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := raw.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Enter:
			s.hovered = e.Source == pointer.Mouse
		case pointer.Leave, pointer.Cancel:
			s.hovered = false
		}
	}
}

// drawShadow lays the contact shadow under the art: the art covers its
// middle, so what shows is the fringe below, soft because its three layers
// widen and lighten as they drop.
func (s *Stage) drawShadow(gtx layout.Context, th *Theme, size image.Point, shape Shape, hover float32) {
	path := artPath(gtx, th, size, shape)
	drop := float32(gtx.Dp(stageShadowDrop))
	strengthen := float32(1)
	if !th.R.Dark {
		strengthen = 1.4
	}
	offset := op.Offset(image.Pt(0, int(drop+.5))).Push(gtx.Ops)
	for _, layer := range stageShadowLayers {
		alpha := min(layer.alpha*strengthen*(1+hover*.5), stageShadowMax)
		width := float32(gtx.Dp(layer.side))
		paint.FillShape(gtx.Ops, palette.WithAlpha(color.NRGBA{A: 255}, alpha), clip.Stroke{Path: path, Width: width}.Op())
	}
	offset.Pop()
}
