package look

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

// What the share screen draws around a live card: its theme, the light and
// shadow it stands in, and small pictures of its choices.

// CardTheme is the theme a card is drawn with: the house type and colours on
// any desktop, only its corners following style. shaper is the window's own,
// so no face loads twice.
func CardTheme(shaper *text.Shaper, style design.Style) *Theme {
	roles := palette.Signature(true)
	th := newTheme(libtheme.New(roles, libtheme.WithShaper(shaper)), palette.Desktop{
		Mode: palette.Dark, Gloss: true, Roles: roles,
		Palette: palette.Palette{Dark: true, Source: roles.Source},
	}, libtheme.Comfortable, nil)
	th.Design = style
	return th
}

// PaintCardCover draws the card's cover, or its colour when it has none.
func PaintCardCover(gtx layout.Context, a *CardArt, rect image.Rectangle) {
	if !a.hasCover {
		paint.FillShape(gtx.Ops, a.Accent, clip.Rect(rect).Op())
		return
	}
	blit(gtx, a.cover, rect, 1)
}

// PaintCardGround draws a small still of ground.
func PaintCardGround(gtx layout.Context, a *CardArt, ground CardGround, rect image.Rectangle) {
	switch {
	case ground == GroundDark:
		paint.FillShape(gtx.Ops, a.Deep, clip.Rect(rect).Op())
	case ground == GroundCover && a.hasCover:
		blit(gtx, a.cover, rect.Inset(-rect.Dx()/6), 1)
		paint.FillShape(gtx.Ops, palette.WithAlpha(a.Deep, .35), clip.Rect(rect).Op())
	default:
		first, last := colorToOKLCH(a.swatches[0]), colorToOKLCH(a.swatches[len(a.swatches)-1])
		first.L, last.L = max(first.L, .34), max(last.L, .62)
		slope(gtx, rect, oklchToColor(first), oklchToColor(last))
	}
}

// PaintCardShadow lays a card's soft shadow under rect.
func PaintCardShadow(gtx layout.Context, rect image.Rectangle, opacity float32) {
	// the sprite's square is 64 of its 96 px, so it overhangs by a quarter
	dx, dy := rect.Dx()/4, rect.Dy()/4
	shed(gtx, cardShadow, image.Rect(rect.Min.X-dx, rect.Min.Y-dy, rect.Max.X+dx, rect.Max.Y+dy).Add(image.Pt(0, rect.Dy()/30)), opacity)
}

// PaintCardGlow spills the cover's own light around rect.
func PaintCardGlow(gtx layout.Context, a *CardArt, rect image.Rectangle, opacity float32) {
	shed(gtx, a.glow, rect, opacity)
}

// slope fills rect with a gradient from its top left to its bottom right.
func slope(gtx layout.Context, rect image.Rectangle, from, to color.NRGBA) {
	area := clip.Rect(rect).Push(gtx.Ops)
	paint.LinearGradientOp{Stop1: layout.FPt(rect.Min), Color1: from, Stop2: layout.FPt(rect.Max), Color2: to}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	area.Pop()
}

// Warmer is ink turned a little round the colour wheel, for the far end of a
// gradient that starts at ink.
func Warmer(ink color.NRGBA) color.NRGBA {
	c := colorToOKLCH(ink)
	c.H -= .9
	c.C = max(c.C, .1)
	return oklchToColor(c)
}

// CardFinish is a rarity's metal as a small disc of foil: its two shades
// swept round the middle, as light runs round a coin, with a rim of gold on
// the obsidian one.
func CardFinish(a *CardArt, r CardRarity) paint.ImageOp {
	const side = 128
	fin := finishOf(r, a)
	from, to, rim := fin.metal[0], fin.metal[1], fin.accent()
	if r == RarityLegendary {
		to = fin.fleck
	}
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			u, v := float64(x)-side/2+.5, float64(y)-side/2+.5
			angle := math.Atan2(v, u)
			shine := .5 + .5*math.Sin(3*angle+1.2)*math.Sin(2*angle-.4)
			c := palette.Mix(from, to, float32(shine))
			if reach := math.Hypot(u, v) / (side / 2); fin.line && reach > .76 {
				c = palette.Mix(rim, c, float32(.45*(1-shine)))
			}
			i := y*img.Stride + x*4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
		}
	}
	return paint.NewImageOp(img)
}

// PaintImage draws an image stretched over rect.
func PaintImage(gtx layout.Context, img paint.ImageOp, rect image.Rectangle) { blit(gtx, img, rect, 1) }

// CardEdge is the line round a card from its top middle, clockwise, up to
// share of the way, for a light that runs round it; cut is its corner,
// round or cut as the style draws one.
func CardEdge(gtx layout.Context, th *Theme, rect image.Rectangle, cut int, corner, share float32) clip.PathSpec {
	r := float32(cut)
	if !th.Engraved() {
		r = design.Part(corner*max(gtx.Metric.PxPerDp, 1), float32(rect.Dx()), float32(rect.Dy()))
	}
	x0, y0, x1, y1 := float32(rect.Min.X), float32(rect.Min.Y), float32(rect.Max.X), float32(rect.Max.Y)
	points := []f32.Point{f32.Pt((x0+x1)/2, y0)}
	bend := func(cx, cy float32, from float64) {
		steps := 10
		if th.Engraved() {
			steps = 1
		}
		for i := range steps + 1 {
			sin, cos := math.Sincos(from + math.Pi/2*float64(i)/float64(steps))
			points = append(points, f32.Pt(cx+r*float32(cos), cy+r*float32(sin)))
		}
	}
	bend(x1-r, y0+r, -math.Pi/2)
	bend(x1-r, y1-r, 0)
	bend(x0+r, y1-r, math.Pi/2)
	bend(x0+r, y0+r, math.Pi)
	points = append(points, points[0])
	length := func(a, b f32.Point) float32 {
		return float32(math.Hypot(float64(b.X-a.X), float64(b.Y-a.Y)))
	}
	total := float32(0)
	for i := 1; i < len(points); i++ {
		total += length(points[i-1], points[i])
	}
	left := total * min(max(share, 0), 1)
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(points[0])
	for i := 1; i < len(points) && left > 0; i++ {
		step := length(points[i-1], points[i])
		to := points[i]
		if step > left && step > 0 {
			k := left / step
			to = f32.Pt(points[i-1].X+(to.X-points[i-1].X)*k, points[i-1].Y+(to.Y-points[i-1].Y)*k)
		}
		p.LineTo(to)
		left -= step
	}
	return p.End()
}
