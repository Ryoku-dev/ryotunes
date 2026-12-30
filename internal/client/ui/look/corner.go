package look

import (
	"hash/maphash"
	"image"
	"math"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/spatial"
)

// The kit fills and clips its corner shapes but has nothing for what lies outside one,
// which a pane paints in the window's paper: these are those pieces. docs/DESIGN.md "Panes".

// Corner is one corner of a cut or round box.
type Corner struct {
	// Square holds the corner's turn and its line.
	Square image.Rectangle

	at    f32.Point
	width float32
	// the outline's turn and the one inside the line: a point, then its curve
	outer, inner []spatial.Segment
}

// Corners returns bounds' corners as kit.FillCorners and kit.StrokeCorners turn them
// for a line of width, clockwise from the north-west.
func Corners(gtx layout.Context, th *Theme, bounds image.Rectangle, top, bottom, width int) [4]Corner {
	scale := gtx.Metric.PxPerDp
	if scale <= 0 {
		scale = 1
	}
	round := th.Spec().Round
	var cuts [4]float64
	for i, cut := range [4]int{top, top, bottom, bottom} {
		if cut > 0 {
			px := th.Design.Corner(float32(cut)/scale, float32(bounds.Dx())/scale, float32(bounds.Dy())/scale) * scale
			if !round {
				px = float32(int(px + .5)) // a cut is whole pixels
			}
			cuts[i] = float64(px)
		}
	}
	box := spatial.Box{Left: float64(bounds.Min.X), Top: float64(bounds.Min.Y), Right: float64(bounds.Max.X), Bottom: float64(bounds.Max.Y)}
	outline := spatial.Corners{TL: cuts[0], TR: cuts[1], BR: cuts[2], BL: cuts[3]}
	inside, inset := spatial.Inset(box, outline, float64(width), round)
	if !round {
		inset = spatial.Corners{TL: math.Round(inset.TL), TR: math.Round(inset.TR), BR: math.Round(inset.BR), BL: math.Round(inset.BL)}
	}
	outer, inner := turns(box, outline, round), turns(inside, inset, round)

	at := [4]image.Point{bounds.Min, {bounds.Max.X, bounds.Min.Y}, bounds.Max, {bounds.Min.X, bounds.Max.Y}}
	inward := [4]image.Point{{1, 1}, {-1, 1}, {-1, -1}, {1, -1}}
	var corners [4]Corner
	for i := range corners {
		var reach float64
		for _, segment := range outer[i] {
			for _, p := range segment.Points[:pointsOf(segment.Op)] {
				reach = max(reach, math.Abs(p.X-float64(at[i].X)), math.Abs(p.Y-float64(at[i].Y)))
			}
		}
		// the line's inner turn ends a little past the outline's
		side := int(math.Ceil(reach)) + width
		corners[i] = Corner{
			Square: image.Rectangle{Min: at[i], Max: at[i].Add(inward[i].Mul(side))}.Canon(),
			at:     f32.Pt(float32(at[i].X), float32(at[i].Y)),
			width:  float32(width),
			outer:  outer[i],
			inner:  inner[i],
		}
	}
	return corners
}

// Turned reports whether the corner is cut or round, so something lies outside it.
func (c Corner) Turned() bool { return len(c.outer) > 1 }

var cornerSeed = maphash.MakeSeed()

// key names one of the corner's two shapes by all it is drawn from, the turns as
// a hash: it is asked every frame, so it must not allocate its way there.
func (c Corner) key(line bool) any {
	type key struct {
		line   bool
		square image.Rectangle
		at     f32.Point
		width  float32
		turns  uint64
	}
	var h maphash.Hash
	h.SetSeed(cornerSeed)
	// the lengths keep an outer segment from reading as an inner one
	maphash.WriteComparable(&h, [2]int{len(c.outer), len(c.inner)})
	for _, turn := range [2][]spatial.Segment{c.outer, c.inner} {
		for _, segment := range turn {
			maphash.WriteComparable(&h, segment)
		}
	}
	return key{line, c.Square, c.at, c.width, h.Sum64()}
}

// Outside is the part of Square outside the outline.
func (c Corner) Outside() clip.PathSpec { return Keep(c.key(false), c.outside) }

// Line is Square less what the line's inner turn encloses: the corner's line once
// Outside is painted over it.
func (c Corner) Line() clip.PathSpec { return Keep(c.key(true), c.line) }

func (c Corner) outside(ops *op.Ops) clip.PathSpec {
	var path clip.Path
	path.Begin(ops)
	path.MoveTo(c.at)
	path.LineTo(turnPoint(c.outer[0].Points[0]))
	appendTurn(&path, c.outer)
	path.Close()
	return path.End()
}

func (c Corner) line(ops *op.Ops) clip.PathSpec {
	square, at := c.Square, c.at
	farX, farY := float32(square.Min.X+square.Max.X)-at.X, float32(square.Min.Y+square.Max.Y)-at.Y
	// the inner corner, one line's width in from both edges
	inX, inY := at.X+c.width, at.Y+c.width
	if farX < at.X {
		inX = at.X - c.width
	}
	if farY < at.Y {
		inY = at.Y - c.width
	}
	start := turnPoint(c.inner[0].Points[0])
	// a turn starts on the upright edge or on the level one; the outline follows it round
	first, last := [2]f32.Point{{X: at.X, Y: farY}, {X: inX, Y: farY}}, [2]f32.Point{{X: farX, Y: inY}, {X: farX, Y: at.Y}}
	if start.X != inX {
		first, last = [2]f32.Point{{X: farX, Y: at.Y}, {X: farX, Y: inY}}, [2]f32.Point{{X: inX, Y: farY}, {X: at.X, Y: farY}}
	}
	var path clip.Path
	path.Begin(ops)
	path.MoveTo(at)
	for _, p := range first {
		path.LineTo(p)
	}
	path.LineTo(start)
	appendTurn(&path, c.inner)
	for _, p := range last {
		path.LineTo(p)
	}
	path.Close()
	return path.End()
}

// turns is each corner's turn out of the library's outline of box.
func turns(box spatial.Box, cuts spatial.Corners, round bool) [4][]spatial.Segment {
	var corners [4][]spatial.Segment
	if !round {
		// spatial.Cut: the point each turn starts at, then, for a cut corner only, its curves
		outline := spatial.Cut(box, cuts)
		next := 0
		for i := range corners {
			size := 1
			if outline[next+1].Op == spatial.OpQuad {
				size = 4
			}
			corners[i] = outline[next : next+size]
			next += size
		}
		return corners
	}
	for i, p := range [4]spatial.Point{{X: box.Left, Y: box.Top}, {X: box.Right, Y: box.Top}, {X: box.Right, Y: box.Bottom}, {X: box.Left, Y: box.Bottom}} {
		corners[i] = []spatial.Segment{{Op: spatial.OpMove, Points: [3]spatial.Point{p}}}
	}
	var from spatial.Point
	for _, segment := range spatial.Outline(box, cuts, spatial.Edges{}, 0, true) {
		if segment.Op == spatial.OpClose {
			break
		}
		to := segment.Points[pointsOf(segment.Op)-1]
		// a corner's curve leaves both edges, the others run along one
		if segment.Op == spatial.OpCubic && to.X != from.X && to.Y != from.Y {
			left, top := from.X+to.X < box.Left+box.Right, from.Y+to.Y < box.Top+box.Bottom
			i := 0
			switch {
			case top && !left:
				i = 1
			case !top && !left:
				i = 2
			case !top:
				i = 3
			}
			corners[i] = []spatial.Segment{{Op: spatial.OpMove, Points: [3]spatial.Point{from}}, segment}
		}
		from = to
	}
	return corners
}

func turnPoint(p spatial.Point) f32.Point { return f32.Pt(float32(p.X), float32(p.Y)) }

func appendTurn(path *clip.Path, turn []spatial.Segment) {
	for _, segment := range turn[1:] {
		p := segment.Points
		switch segment.Op {
		case spatial.OpQuad:
			path.QuadTo(turnPoint(p[0]), turnPoint(p[1]))
		case spatial.OpCubic:
			path.CubeTo(turnPoint(p[0]), turnPoint(p[1]), turnPoint(p[2]))
		default:
			path.LineTo(turnPoint(p[0]))
		}
	}
}

func pointsOf(operation spatial.Op) int {
	switch operation {
	case spatial.OpQuad:
		return 2
	case spatial.OpCubic:
		return 3
	}
	return 1
}
