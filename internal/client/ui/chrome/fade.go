package chrome

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

const (
	fadeDepth unit.Dp = 32
	fadeSteps         = 3 // each step draws the list again
)

// fadeEdges lays out a scrolled list so its rows dim away at an edge there is
// more beyond, rather than stopping hard. An edge at the list's own end stays
// whole. The backdrop is a picture, so there is no colour to lay over the
// rows: the rows are drawn again in thin bands, each a step more solid. The
// bands do not overlap, so a press still reaches one row once.
func fadeEdges(gtx layout.Context, scroll *look.Scroller, list layout.Widget) layout.Dimensions {
	record := op.Record(gtx.Ops)
	dims := list(gtx)
	call := record.Stop()

	position := scroll.Position
	width, height := dims.Size.X, dims.Size.Y
	depth := min(gtx.Dp(fadeDepth), height/4)
	above := position.First > 0 || position.Offset > 0
	below := position.BeforeEnd

	// rows may draw a focus ring just outside the list
	spill := gtx.Dp(8)
	band := func(top, bottom int, alpha float32) {
		if bottom <= top {
			return
		}
		area := clip.Rect(image.Rect(-spill, top, width+spill, bottom)).Push(gtx.Ops)
		if alpha < 1 {
			opacity := paint.PushOpacity(gtx.Ops, alpha)
			call.Add(gtx.Ops)
			opacity.Pop()
		} else {
			call.Add(gtx.Ops)
		}
		area.Pop()
	}

	from, to := -spill, height+spill
	for step := range fadeSteps {
		low, high := depth*step/fadeSteps, depth*(step+1)/fadeSteps
		alpha := (float32(step) + .5) / fadeSteps
		if above {
			band(low, high, alpha)
		}
		if below {
			band(height-high, height-low, alpha)
		}
	}
	if above {
		from = depth
	}
	if below {
		to = height - depth
	}
	band(from, to, 1)
	return dims
}
