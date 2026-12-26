package shell

import (
	"image"
	"image/color"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

// Gio masks everything inside a clip.Outline with a mask of the outline's size, each frame. So
// a pane on the opaque window paper clips its body to the rectangle and paints the paper back
// over what lies outside its corners; no mask of the pane's size is left. docs/DESIGN.md "Panes".

// drawPane draws the pane of bounds standing on paper, with body on it, cut top at the top
// corners and bottom at the foot in the theme's design.
func drawPane(gtx layout.Context, th *look.Theme, bounds image.Rectangle, top, bottom int, paper color.NRGBA, body layout.Widget) layout.Dimensions {
	planes := th.Planes()
	top, bottom = paneCuts(bounds, top, bottom)
	width := max(1, gtx.Dp(1))
	corners := look.Corners(gtx, th, bounds, top, bottom, width)
	// paper that shows through, or a pane its corners fill, keeps the clip of its shape
	side := 0
	for _, corner := range corners {
		side = max(side, corner.Square.Dx())
	}
	if paper.A != 255 || bounds.Dx() < 2*side || bounds.Dy() < 2*side {
		paintPlane(gtx, th, bounds, top, bottom, planes.Pane, planes.PaneStroke)
		return clipped(gtx, th, bounds, top, bottom, body)
	}

	paint.FillShape(gtx.Ops, planes.Pane, clip.Rect(bounds).Op())
	strokePane(gtx.Ops, bounds, corners, width, planes.PaneStroke)
	area := clip.Rect(bounds).Push(gtx.Ops)
	dimensions := body(gtx)
	area.Pop()
	// the paper alone draws the outline's curve, so it anti-aliases the line and the body once
	for _, corner := range corners {
		if corner.Turned() {
			paint.FillShape(gtx.Ops, paper, clip.Outline{Path: corner.Outside(gtx.Ops)}.Op())
		}
	}
	return dimensions
}

// strokePane draws the pane's line: a rectangle along each edge between the corner squares, and
// in each square all that lies outside the line's inner turn, for the paper to trim.
func strokePane(ops *op.Ops, bounds image.Rectangle, corners [4]look.Corner, width int, ink color.NRGBA) {
	if ink.A == 0 {
		return
	}
	northwest, northeast := corners[0].Square, corners[1].Square
	southeast, southwest := corners[2].Square, corners[3].Square
	for _, edge := range [4]image.Rectangle{
		{Min: image.Pt(northwest.Max.X, bounds.Min.Y), Max: image.Pt(northeast.Min.X, bounds.Min.Y+width)},
		{Min: image.Pt(southwest.Max.X, bounds.Max.Y-width), Max: image.Pt(southeast.Min.X, bounds.Max.Y)},
		{Min: image.Pt(bounds.Min.X, northwest.Max.Y), Max: image.Pt(bounds.Min.X+width, southwest.Min.Y)},
		{Min: image.Pt(bounds.Max.X-width, northeast.Max.Y), Max: image.Pt(bounds.Max.X, southeast.Min.Y)},
	} {
		if edge.Min.X < edge.Max.X && edge.Min.Y < edge.Max.Y {
			paint.FillShape(ops, ink, clip.Rect(edge).Op())
		}
	}
	for _, corner := range corners {
		paint.FillShape(ops, ink, clip.Outline{Path: corner.Line(ops)}.Op())
	}
}
