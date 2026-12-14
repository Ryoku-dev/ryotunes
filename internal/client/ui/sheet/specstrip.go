package sheet

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

// Spec strip geometry (PageHeader.qml:115-139), in dp. The page head puts
// SpecStripAbove between its words and the strip.
const (
	SpecStripAbove unit.Dp = 16
	specGap        unit.Dp = 18
	specLabelGap   unit.Dp = 6
	specTracking           = 1.2
)

// Spec is one figure of a page's spec strip: its label in sentence case (set
// in spaced capitals), its value as it reads ("1204", Pad2 for counts under
// a hundred), and Lit for a value worth the accent.
type Spec struct {
	Label string
	Value string
	Lit   bool
}

// SpecStrip lays a page's figures out on one line, or more in a narrow page, as the Hub's page head
// does: each label in the smallest mono, spaced capitals, fg3, then 6 on its
// value in the smallest mono, fg (sel when lit), the figures 18 apart:
// "PLAYLISTS 24   SONGS 1204   ALBUMS 88". It allocates nothing for figures
// already shown.
func SpecStrip(gtx layout.Context, th *look.Theme, specs []Spec) layout.Dimensions {
	if len(specs) == 0 {
		return layout.Dimensions{}
	}
	gtx.Constraints.Min = image.Point{}
	labelGap, gap := gtx.Dp(specLabelGap), gtx.Dp(specGap)
	x, y, width, height, baseline := 0, 0, 0, 0, 0
	for index, spec := range specs {
		record := op.Record(gtx.Ops)
		label := look.Caps(gtx, th, th.NumSm(), th.R.Fg3, specTracking, spec.Label)
		ink := th.R.Fg
		if spec.Lit {
			ink = th.R.Sel
		}
		offset := op.Offset(image.Pt(label.Size.X+labelGap, 0)).Push(gtx.Ops)
		value := look.Caps(gtx, th, th.NumSm(), ink, 0, spec.Value)
		offset.Pop()
		call := record.Stop()
		pair := label.Size.X + labelGap + value.Size.X
		if index > 0 {
			if x += gap; x+pair > gtx.Constraints.Max.X {
				x, y = 0, height+gtx.Dp(specLabelGap)
			}
		} else {
			baseline = label.Baseline
		}
		offset = op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		offset.Pop()
		x += pair
		width = max(width, x)
		height = max(height, y+label.Size.Y, y+value.Size.Y)
	}
	return layout.Dimensions{Size: gtx.Constraints.Constrain(image.Pt(width, height)), Baseline: baseline}
}
