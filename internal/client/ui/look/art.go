package look

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryotunes/internal/client/art"
)

// Shape selects cut artwork corners or a regular octagon. In a round design
// the cuts become rounded corners (artRadius) and the octagon, an artist's
// portrait, a circle.
type Shape struct {
	Cut     unit.Dp
	Octagon bool
	Corners [4]bool
}

// artRadiusShare caps a cover's radius at this share of its shorter side, so
// a small cover stays a rounded square: 8 on a 56 dp one, as M3 has it.
const artRadiusShare = 1. / 7

// artPoster is the side from which a cover stands alone, with a dialog's corner.
const artPoster unit.Dp = 220

// artRadius is a cover's corner radius in a round style, in pixels: the
// card's, capped for a small cover.
func artRadius(gtx layout.Context, th *Theme, size image.Point) int {
	least, corner := float32(max(0, min(size.X, size.Y))), th.Spec().Corner.Card
	if least >= float32(gtx.Dp(artPoster)) {
		corner = th.Spec().Corner.Dialog
	}
	return int(min(float32(gtx.Dp(unit.Dp(corner))), least*artRadiusShare) + .5)
}

func keptCut(b image.Rectangle, at [4]int) clip.PathSpec {
	type key struct {
		b  image.Rectangle
		at [4]int
	}
	return Keep(key{b, at}, func(o *op.Ops) clip.PathSpec { return kit.CutPath(o, b, at[0], at[1], at[2], at[3]) })
}

func artPath(gtx layout.Context, th *Theme, size image.Point, shape Shape) clip.PathSpec {
	bounds := image.Rectangle{Max: size}
	round := !th.Engraved()
	if shape.Octagon {
		if round {
			e := clip.Ellipse(squareIn(bounds))
			return Keep(e, e.Path)
		}
		cut := int(math.Round(float64(min(size.X, size.Y)) * .293))
		return keptCut(bounds, [4]int{cut, cut, cut, cut})
	}
	corners := shape.Corners
	if corners == ([4]bool{}) {
		corners = [4]bool{true, true, true, true}
	}
	corner := gtx.Dp(shape.Cut)
	switch part := &th.Spec().Corner; {
	case round && shape.Cut > 0:
		corner = artRadius(gtx, th, size)
	case shape.Cut >= 16:
		corner = gtx.Dp(unit.Dp(part.Pane))
	case shape.Cut >= 7:
		corner = gtx.Dp(unit.Dp(part.Card))
	}
	var at [4]int // northwest, northeast, southeast, southwest
	for index, enabled := range corners {
		if enabled {
			at[index] = corner
		}
	}
	if round {
		rr := clip.RRect{Rect: bounds, NW: at[0], NE: at[1], SE: at[2], SW: at[3]}
		return Keep(rr, rr.Path)
	}
	return keptCut(bounds, at)
}

// squareIn is the largest square centred in bounds.
func squareIn(bounds image.Rectangle) image.Rectangle {
	side := min(bounds.Dx(), bounds.Dy())
	x := bounds.Min.X + (bounds.Dx()-side)/2
	y := bounds.Min.Y + (bounds.Dy()-side)/2
	return image.Rect(x, y, x+side, y+side)
}

func exactArtContext(gtx layout.Context, size image.Point) layout.Context {
	gtx.Constraints = layout.Exact(size)
	return gtx
}

func drawArtPlaceholder(gtx layout.Context, th *Theme, size image.Point, shape Shape) layout.Dimensions {
	bounds := image.Rectangle{Max: size}
	path := artPath(gtx, th, size, shape)
	mask := clip.Outline{Path: path}.Op().Push(gtx.Ops)
	if th.Engraved() {
		paint.FillShape(gtx.Ops, th.R.Stone3, clip.Rect(bounds).Op())
		hatch(gtx.Ops, path, size, max(1, gtx.Dp(8)), max(1, gtx.Dp(1)), palette.WithAlpha(th.R.Fg3, .45))
	} else {
		paint.FillShape(gtx.Ops, th.R.Field, clip.Rect(bounds).Op())
		icon, side := Icon.Album, min(size.X, size.Y)
		if shape.Octagon {
			icon = Icon.Person
		}
		glyph := min(max(side*2/5, 1), gtx.Dp(48))
		at := op.Offset(image.Pt((size.X-glyph)/2, (size.Y-glyph)/2)).Push(gtx.Ops)
		DrawGlyph(gtx, th, icon, th.R.Fg3, glyph, 0, 1)
		at.Pop()
	}
	mask.Pop()
	return layout.Dimensions{Size: size}
}

// hatch is kit.Hatch with every line in one kept path. The kit records each line
// into the frame, so Gio outlined them all again for every uncovered plate.
func hatch(ops *op.Ops, area clip.PathSpec, size image.Point, spacing, width int, ink color.NRGBA) {
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	type key struct {
		size    image.Point
		spacing int
	}
	lines := Keep(key{size, spacing}, func(o *op.Ops) clip.PathSpec {
		var path clip.Path
		path.Begin(o)
		for x := -size.Y; x <= size.X; x += spacing {
			path.MoveTo(f32.Pt(float32(x), float32(size.Y)))
			path.LineTo(f32.Pt(float32(x+size.Y), 0))
		}
		return path.End()
	})
	defer clip.Outline{Path: area}.Op().Push(ops).Pop()
	paint.FillShape(ops, ink, clip.Stroke{Path: lines, Width: float32(width)}.Op())
}

// Art draws a centre-cropped cached cover, or a quiet plate while it is on its way.
func Art(gtx layout.Context, th *Theme, cache *art.Cache, url string, size image.Point, shape Shape) layout.Dimensions {
	size.X = min(max(size.X, 0), max(gtx.Constraints.Max.X, 0))
	size.Y = min(max(size.Y, 0), max(gtx.Constraints.Max.Y, 0))
	path := artPath(gtx, th, size, shape)
	mask := clip.Outline{Path: path}.Op().Push(gtx.Ops)
	var source paint.ImageOp
	loaded := false
	if cache != nil {
		source, loaded = cache.Get(url, max(size.X, size.Y))
	}
	if loaded {
		widget.Image{Src: source, Fit: widget.Cover, Position: layout.Center}.Layout(exactArtContext(gtx, size))
		mask.Pop()
		return layout.Dimensions{Size: size}
	}
	mask.Pop()
	return drawArtPlaceholder(gtx, th, size, shape)
}

// ArtView reveals artwork changes with a diagonal cut in Lithic, a cross-fade
// elsewhere.
type ArtView struct {
	current       string
	previous      string
	ready         bool
	currentLoaded bool
	transition    anim.Tween
	transitioning bool
	reveal        bool
}

// Layout draws the current cover and retains the outgoing cover only for its reveal.
func (a *ArtView) Layout(gtx layout.Context, th *Theme, cache *art.Cache, url string, size image.Point, shape Shape, duration time.Duration) layout.Dimensions {
	requestSize := max(size.X, size.Y)
	loaded := false
	if cache != nil {
		_, loaded = cache.Get(url, requestSize)
	}
	if !a.ready {
		a.current, a.currentLoaded, a.ready = url, loaded, true
	} else if url != a.current {
		if a.currentLoaded {
			a.previous = a.current
		}
		a.current, a.currentLoaded = url, false
		a.transitioning = false
	}
	if loaded && !a.currentLoaded {
		a.currentLoaded = true
		a.reveal = a.previous != ""
		a.transition = anim.Tween{Duration: duration, Ease: th.EaseTint}
		a.transition.Set(gtx, 0)
		a.transition.Set(gtx, 1)
		a.transitioning = duration > 0 && !anim.Reduced()
		if !a.transitioning {
			a.previous = ""
		}
	}
	if !a.currentLoaded && (cache == nil || cache.Failed(url, requestSize)) {
		a.previous = ""
	}
	if !a.currentLoaded {
		if a.previous != "" {
			return Art(gtx, th, cache, a.previous, size, shape)
		}
		return drawArtPlaceholder(gtx, th, size, shape)
	}
	if !a.transitioning {
		return Art(gtx, th, cache, a.current, size, shape)
	}

	progress := a.transition.Value(gtx)
	var dimensions layout.Dimensions
	if a.reveal && !th.Engraved() {
		Art(gtx, th, cache, a.previous, size, shape)
		incoming := PushOpacity(gtx.Ops, progress)
		dimensions = Art(gtx, th, cache, a.current, size, shape)
		incoming.Pop()
	} else if a.reveal {
		Art(gtx, th, cache, a.previous, size, shape)
		points, count := revealMask(size, progress)
		if count >= 3 {
			var path clip.Path
			path.Begin(gtx.Ops)
			path.MoveTo(points[0])
			for index := 1; index < count; index++ {
				path.LineTo(points[index])
			}
			path.Close()
			mask := clip.Outline{Path: path.End()}.Op().Push(gtx.Ops)
			dimensions = Art(gtx, th, cache, a.current, size, shape)
			mask.Pop()
		} else {
			dimensions = layout.Dimensions{Size: size}
		}
	} else {
		drawArtPlaceholder(gtx, th, size, shape)
		incoming := PushOpacity(gtx.Ops, progress)
		dimensions = Art(gtx, th, cache, a.current, size, shape)
		incoming.Pop()
	}
	if progress >= 1 {
		a.previous = ""
		a.transitioning = false
	}
	return dimensions
}

func revealMask(size image.Point, progress float32) ([5]f32.Point, int) {
	var points [5]f32.Point
	if size.X <= 0 || size.Y <= 0 || progress <= 0 {
		return points, 0
	}
	progress = min(progress, 1)
	width, height := float32(size.X), float32(size.Y)
	edge := progress * (width + height)
	count := 0
	add := func(point f32.Point) {
		if count > 0 && points[count-1] == point {
			return
		}
		points[count] = point
		count++
	}
	add(f32.Pt(0, 0))
	add(f32.Pt(min(width, edge), 0))
	if edge >= width {
		add(f32.Pt(width, min(height, edge-width)))
	}
	if edge >= height {
		add(f32.Pt(min(width, edge-height), height))
	}
	add(f32.Pt(0, min(height, edge)))
	if count > 1 && points[count-1] == points[0] {
		count--
	}
	return points, count
}
