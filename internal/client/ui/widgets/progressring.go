package widgets

import (
	"image"
	"math"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

// ProgressRing draws a job's progress as a ring just inside a round icon button
// of this size. The round styles use it where Lithic draws a rule at the foot.
func ProgressRing(gtx layout.Context, th *look.Theme, size image.Point, fraction float32) {
	fraction = min(max(fraction, 0), 1)
	width := float32(max(2, gtx.Dp(3)))
	radius := float32(min(size.X, size.Y))/2 - width/2
	if radius <= width {
		return
	}
	centre := f32.Pt(float32(size.X)/2, float32(size.Y)/2)
	arc := func(share float32) clip.Op {
		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(centre.Sub(f32.Pt(0, radius)))
		path.ArcTo(centre, centre, share*2*math.Pi)
		return clip.Stroke{Path: path.End(), Width: width}.Op()
	}
	inks := th.Spec().Paint
	paint.FillShape(gtx.Ops, th.Paint(inks.ProgressRest, th.R.Ground), arc(1))
	if fraction > 0 {
		paint.FillShape(gtx.Ops, th.Paint(inks.Progress, th.R.Ground), arc(fraction))
	}
}
