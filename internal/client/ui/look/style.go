package look

import (
	"image"
	"image/color"
	"strconv"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

// What a style changes in the app's own drawing. Only Lithic engraves: its
// numbers, spaced capitals, rulers and glosses are gone in the other styles,
// with the room they took.

// Engraved reports whether the style asks for Lithic's ornaments.
func (theme *Theme) Engraved() bool { return theme.Spec().Look.Engraved }

// Segmented reports whether the style lays a list out as a group of rows on planes of their
// own (Material), which RowWash.PaintRow draws.
func (theme *Theme) Segmented() bool { return theme.Spec().Look.Rows == "segmented" }

// RowGap is the room between two rows of a segmented list (Material's 2), which
// RowWash.PaintRow keeps inside the bounds it is given; 0 in the other styles. A row adds it
// to its slot so its plane keeps the row's own height.
func (theme *Theme) RowGap(gtx layout.Context) int {
	if !theme.Segmented() {
		return 0
	}
	return gtx.Dp(unit.Dp(theme.Spec().Size.SettingsRowGap))
}

// RowOnInk is the ink on a segmented row that is chosen (onSecondaryContainer in Material).
func (theme *Theme) RowOnInk() color.NRGBA {
	return theme.Paint(theme.Spec().Paint.RowOnInk, theme.R.Ground)
}

// Waves reports whether the style draws a running line as a wave; a track
// under a round knob stays straight.
func (theme *Theme) Waves() bool { return theme.Spec().Look.Slider != "knob" }

// fit takes the style's times and curves for the app's own motion, and drops
// the gloss where nothing is engraved.
func (theme *Theme) fit() {
	motion := &theme.Spec().Motion
	curve := func(c [4]float32) func(float32) float32 {
		return func(t float32) float32 { return anim.Bezier(c, t) }
	}
	theme.EaseMove, theme.EaseBack = curve(motion.CurveMove), curve(motion.CurveMark)
	theme.EaseOpen, theme.EaseClose = curve(motion.CurveOpen), curve(motion.CurveClose)
	theme.Motion.Move, theme.Motion.HubUnfold = motion.Spatial, motion.Unfold
	if theme.Engraved() {
		theme.Ease, theme.EaseTint = anim.EaseOutCubic, anim.EaseChisel
		theme.Cut.Large = unit.Dp(theme.Spec().Corner.Pane)
		return
	}
	theme.Desktop.Gloss = false
	theme.Ease, theme.EaseTint = curve(motion.CurveTint), curve(motion.CurveTint)
	theme.Motion.Quick = motion.EffectsFast
}

// PlateCut is the cut of a small button's plate: Lithic's icon button, and the
// small cut elsewhere, which the kit turns into the style's own corner.
func (theme *Theme) PlateCut() unit.Dp {
	if theme.Engraved() {
		return unit.Dp(theme.Spec().Corner.IconButton)
	}
	return theme.Cut.Small
}

// On is kit.On in Lithic, whose planes are a ladder of tones: what is laid out
// with it solves its washes for plane. The other styles' planes are a step apart.
func On(gtx layout.Context, th *Theme, plane color.NRGBA) layout.Context {
	if !th.Engraved() {
		return gtx
	}
	return kit.On(gtx, th.Theme, plane)
}

// Num is the type of a figure in a row (a length, a count): Lithic's mono, the
// style's own text elsewhere. Codes, paths and keys stay T.Mono.
func (theme *Theme) Num() libtheme.TextStyle {
	if theme.Engraved() {
		return theme.T.Mono
	}
	return theme.T.Detail
}

// NumSm is Num for the smallest figures.
func (theme *Theme) NumSm() libtheme.TextStyle {
	if theme.Engraved() {
		return theme.T.MonoSm
	}
	return theme.T.Caption
}

// Caps lays out a short label: spaced capitals in Lithic, the words as they are
// written elsewhere.
func Caps(gtx layout.Context, th *Theme, style libtheme.TextStyle, ink color.NRGBA, tracking float32, value string) layout.Dimensions {
	if th.Engraved() {
		return kit.LayoutSpacedCaps(gtx, th.Theme, style, ink, tracking, value)
	}
	gtx.Constraints.Min = image.Point{}
	return kit.Label{Style: style, Color: ink, MaxLines: 1}.Layout(gtx, th.Theme, value)
}

// CapsLabel is Caps as a widget.
func CapsLabel(th *Theme, style libtheme.TextStyle, ink color.NRGBA, tracking float32, value string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions { return Caps(gtx, th, style, ink, tracking, value) }
}

// Count is n as a head shows it: "04" in Lithic, "4" elsewhere.
func Count(th *Theme, n int) string {
	if th.Engraved() {
		return kit.Pad2(n)
	}
	return strconv.Itoa(n)
}

// Ordinal is a part's place among its siblings, which only Lithic prints.
func Ordinal(th *Theme, n, of int) string {
	if th.Engraved() {
		return kit.Ordinal(n, of)
	}
	return ""
}

// PartPath outlines bounds with one of the style's named corners (Spec().Corner,
// in dp); Lithic cuts the corners by cut pixels.
func PartPath(gtx layout.Context, th *Theme, bounds image.Rectangle, cut int, corner float32) clip.PathSpec {
	if th.Engraved() {
		type key struct {
			b   image.Rectangle
			cut int
		}
		return Keep(key{bounds, cut}, func(o *op.Ops) clip.PathSpec { return kit.CutPath(o, bounds, cut, cut, cut, cut) })
	}
	scale := max(gtx.Metric.PxPerDp, 1)
	radius := design.Part(corner*scale, float32(bounds.Dx()), float32(bounds.Dy()))
	rr := clip.UniformRRect(bounds, int(radius+.5))
	return Keep(rr, rr.Path)
}

// FillPart is kit.FillPart, with Lithic's cut given in pixels.
func FillPart(gtx layout.Context, th *Theme, bounds image.Rectangle, cut int, corner float32, ink color.NRGBA) {
	if !th.Engraved() {
		kit.FillPart(gtx, th.Theme, bounds, corner, ink)
		return
	}
	paint.FillShape(gtx.Ops, ink, clip.Outline{Path: PartPath(gtx, th, bounds, cut, corner)}.Op())
}

// IconWidget is DrawIcon as a widget.
func IconWidget(th *Theme, icon *widget.Icon, ink color.NRGBA, size unit.Dp) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions { return DrawIcon(gtx, th, icon, ink, size) }
}

// DrawIcon draws icon at size in the style's own drawing.
func DrawIcon(gtx layout.Context, th *Theme, icon *widget.Icon, ink color.NRGBA, size unit.Dp) layout.Dimensions {
	return DrawGlyph(gtx, th, icon, ink, gtx.Dp(size), 0, 1)
}
