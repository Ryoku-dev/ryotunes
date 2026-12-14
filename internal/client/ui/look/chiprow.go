package look

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
)

// chipRowReach is the room around the chips for their focus ring, which the
// scrolling strip would cut off.
const chipRowReach unit.Dp = 6

// ChipRow is kit.Filters in a strip that scrolls sideways, so a narrow window
// keeps every chip whole.
type ChipRow struct {
	kit.Filters
	strip layout.List
}

// Layout draws and operates the chips.
func (row *ChipRow) Layout(gtx layout.Context, th *Theme) layout.Dimensions {
	reach := gtx.Dp(chipRowReach)
	strip := gtx
	strip.Constraints = layout.Constraints{Max: gtx.Constraints.Max.Add(image.Pt(2*reach, 2*reach))}
	offset := op.Offset(image.Pt(-reach, -reach)).Push(gtx.Ops)
	dimensions := row.strip.Layout(strip, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		return layout.UniformInset(chipRowReach).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return row.Filters.Layout(gtx, th.Theme)
		})
	})
	offset.Pop()
	return layout.Dimensions{Size: dimensions.Size.Sub(image.Pt(2*reach, 2*reach))}
}
