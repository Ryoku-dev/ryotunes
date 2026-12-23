package look

import (
	"image"
	"image/color"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// Row motion, from the Hub's tree and lists (TreeRow.qml, IconButton.qml).
const (
	// rowLean is how far a hovered row leans right.
	rowLean unit.Dp = 2
	// glyphPressed is a row glyph's scale while pressed.
	glyphPressed = .86
	// glyphPressedButton is an icon button glyph's scale while pressed.
	glyphPressedButton = .85
)

// RowWash is an app-owned row's hover and press as the Hub draws them: a wash
// of fg (Roles.Hover, .06 dark / .07 light) that comes in under the pointer
// and leaves slower, with the row leaning 2 dp to the right while hovered, and
// a stronger press wash (Roles.Press, .10 / .12) under the pointer with the
// glyph at .86. Material 3 makes this feedback spring-based: both amounts ride
// standard springs (hover soft, press stiff) instead of fixed tweens. Plaques
// keep the library's own hover. A settled wash asks for no frame; under
// reduced motion every change is immediate.
type RowWash struct {
	hover, press anim.Spring
	// a segmented row's selection and keyboard focus, which round its corners; the selection
	// also turns its plane
	chosen, focus anim.Spring
	ready         bool
	hovered       float32
	pressed       float32
	// under is the plane the row lies on, which Lithic's washes are solved for
	under color.NRGBA
	// still: the style neither leans a row nor shrinks its glyph
	still bool
	lit   bool
	plane kit.PressPlane
}

// Update moves the wash toward hovered and pressed and returns how far each
// stands, 0..1. Call it once a frame, before Paint, Lean and GlyphScale.
func (w *RowWash) Update(gtx layout.Context, th *Theme, hovered, pressed bool) (hover, press float32) {
	if !w.ready {
		w.ready = true
		w.hover.Omega, w.press.Omega = hoverSpring, pressSpring
		w.chosen.Omega, w.focus.Omega = hoverSpring, hoverSpring
		w.hover.Snap(0)
		w.press.Snap(0)
	}
	w.still, w.lit, w.under = !th.Engraved(), hovered, th.R.Ground
	if th.Engraved() {
		w.under = kit.Under(gtx, th.Theme)
	}
	w.hover.Set(boolValue(hovered))
	w.press.Set(boolValue(pressed))
	w.hovered, w.pressed = w.hover.Value(gtx), w.press.Value(gtx)
	return w.hovered, w.pressed
}

// Ink is the wash at its current amounts: the hover wash, turning into the
// press wash as the row is pressed.
func (w *RowWash) Ink(th *Theme) color.NRGBA {
	roles := th.R
	roles.Ground = w.under
	return WashInk(roles, w.hovered, w.pressed)
}

// Paint fills bounds with the wash in the theme's design, cut being the row's
// cut in pixels (the Hub's rows use 6). A row at rest paints nothing.
func (w *RowWash) Paint(gtx layout.Context, th *Theme, bounds image.Rectangle, cut int) {
	if w.hovered <= 0 && w.pressed <= 0 {
		return
	}
	kit.Fill(gtx, th.Theme, bounds, cut, w.Ink(th))
}

// PaintOn is Paint for a row that is one button: a style with a ripple or a state layer of
// its own answers click with that.
func (w *RowWash) PaintOn(gtx layout.Context, th *Theme, click *kit.Click, bounds image.Rectangle, cut int) {
	if th.Engraved() {
		w.Paint(gtx, th, bounds, cut)
		return
	}
	scale := max(gtx.Metric.PxPerDp, 1)
	corner := th.Design.Corner(float32(cut)/scale, float32(bounds.Dx())/scale, float32(bounds.Dy())/scale)
	w.plane.Wash(gtx, th.Theme, click, bounds, corner, w.lit)
}

// PaintRow is PaintOn for one row of a list, first and last marking the ends of its run. Where
// the style's rows are segmented (Material, as Android's Settings) each row is a plane of its
// own, the style's row gap from the next: the run's ends take the outer corner and the joins the
// inner one, which opens to the hover corner under the pointer and fully round while held,
// focused or selected, on the wash's springs, which never pass their mark. A selected row stands
// on RowOn. The style's state layer, ripple and ring follow the row's live shape.
func (w *RowWash) PaintRow(gtx layout.Context, th *Theme, click *kit.Click, bounds image.Rectangle, cut int, first, last, selected bool) {
	if !th.Segmented() {
		w.PaintOn(gtx, th, click, bounds, cut)
		return
	}
	spec := th.Spec()
	gap := th.RowGap(gtx)
	plane := image.Rect(bounds.Min.X, bounds.Min.Y+gap/2, bounds.Max.X, bounds.Max.Y-(gap-gap/2))
	if plane.Empty() {
		return
	}
	focused := gtx.Focused(&click.Clickable)
	w.chosen.Set(boolValue(selected))
	w.focus.Set(boolValue(focused))
	chosen := w.chosen.Value(gtx)
	top, bottom := segmentCorners(spec, max(gtx.Metric.PxPerDp, 1), plane, first, last, w.hovered, max(w.pressed, chosen, w.focus.Value(gtx)))
	shape := clip.RRect{Rect: plane, NW: top, NE: top, SE: bottom, SW: bottom}
	base := palette.Mix(th.Paint(spec.Paint.RowPlane, th.R.Ground), th.Paint(spec.Paint.RowOn, th.R.Ground), chosen)
	paint.FillShape(gtx.Ops, base, shape.Op(gtx.Ops))
	area := shape.Push(gtx.Ops)
	// a chosen row's layer and ripple take the ink of the container it stands on
	w.plane.Ink = color.NRGBA{}
	if selected {
		w.plane.Ink = th.Paint(spec.Paint.RowOnInk, th.R.Ground)
	}
	w.plane.Wash(gtx, th.Theme, click, plane, 0, w.lit)
	area.Pop()
	if focused {
		// the ring stays inside the row, where the next one cannot cover it
		width := max(1, gtx.Dp(unit.Dp(spec.Size.FocusRingWidth)))
		half := width / 2
		ring := clip.RRect{Rect: plane.Inset(half), NW: max(0, top-half), NE: max(0, top-half), SE: max(0, bottom-half), SW: max(0, bottom-half)}
		paint.FillShape(gtx.Ops, th.Paint(spec.Paint.Focus, base), clip.Stroke{Path: ring.Path(gtx.Ops), Width: float32(width)}.Op())
	}
}

// segmentCorners is a segmented row's top and bottom radius in pixels: the outer corner at the
// ends of its run, the inner one at its joins, opened by hover toward the hover corner and by wide
// toward the outer, each held to half the row.
func segmentCorners(spec *design.Spec, scale float32, plane image.Rectangle, first, last bool, hover, wide float32) (top, bottom int) {
	w, h := float32(plane.Dx()), float32(plane.Dy())
	outer := design.Part(spec.Corner.Row*scale, w, h)
	inner := design.Part(spec.Corner.RowInner*scale, w, h)
	inner += (design.Part(spec.Corner.RowHover*scale, w, h) - inner) * clamp01(hover)
	inner += (outer - inner) * clamp01(wide)
	top, bottom = int(inner+.5), int(inner+.5)
	if first {
		top = int(outer + .5)
	}
	if last {
		bottom = int(outer + .5)
	}
	return top, bottom
}

// Lean is the row's rightward lean, in pixels, at the current hover.
func (w *RowWash) Lean(gtx layout.Context) int {
	if w.still {
		return 0
	}
	return int(float32(gtx.Dp(rowLean))*w.hovered + .5)
}

// GlyphScale is the row glyph's scale at the current press: 1 at rest, .86
// held.
func (w *RowWash) GlyphScale() float32 {
	if w.still {
		return 1
	}
	return 1 - (1-glyphPressed)*w.pressed
}

// WashInk is the Hub's row wash for a hover and a press amount, 0..1 each:
// Roles.Hover faded by hover, moving to Roles.Press as press grows.
func WashInk(roles palette.Roles, hover, press float32) color.NRGBA {
	hover, press = clamp01(hover), clamp01(press)
	rest := palette.WithAlpha(roles.Hover(), max(hover, press))
	if press <= 0 {
		return rest
	}
	return palette.Mix(rest, roles.Press(), press)
}

func boolValue(on bool) float32 {
	if on {
		return 1
	}
	return 0
}

func clamp01(v float32) float32 {
	return min(max(v, 0), 1)
}
