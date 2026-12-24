package look

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"sync"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

// The graded case round a Holo card, built as a real one is: a clear
// acrylic shell whose cut edge shows as fine bright lines, a black insert
// with a brushed grain, a paper label in its own walled chamber, a
// moulded step, and a clear sleeve the card sits in. The label is
// Ryotunes' own: a holographic sticker, the song, a barcode, the grade.

// holoCase is the case's measure round a card w wide, in its own pixels.
type holoCase struct {
	w, h int
	// shell is the clear rim's width, margin the insert's round the
	// chambers, gap the clear sleeve's round the card, pocket the black
	// gap between the label chamber's wall and the paper
	shell, margin, gap, pocket int
	// corner is the case's own corner, small as a moulded case's
	corner         int
	label          holoLabel
	paper, chamber image.Rectangle
	well           image.Rectangle
	card           holoCard
	micro          cardBlock
}

func measureCase(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, fin holoFinish, w int) holoCase {
	c := holoCase{shell: w * 28 / 1000, margin: w * 40 / 1000, gap: max(2, w*11/1000), pocket: max(2, w*14/1000)}
	c.card = measureHolo(gtx, th, f, song, a, w)
	c.w = w + 2*(c.gap+c.margin+c.shell)
	c.corner = max(4, c.w*24/1000)
	if th.Engraved() {
		c.corner = max(4, c.w*18/1000)
	}
	edge := c.shell + c.margin
	c.label = measureLabel(gtx, th, f, song, a, c.w-2*(edge+c.pocket))
	c.paper = image.Rect(edge+c.pocket, edge+c.pocket, c.w-edge-c.pocket, edge+c.pocket+c.label.h)
	c.chamber = c.paper.Inset(-c.pocket)
	y := c.chamber.Max.Y + w*38/1000
	c.well = image.Rect(edge, y, c.w-edge, y+c.card.h+2*c.gap)
	c.micro = record(gtx, cardLabel(th, holoStyle(th.T.Mono.Face, font.Normal, max(float32(w)*.011, 7)), cardInk(.22), 1, text.Start,
		"Ryotunes holo case  No. "+serial(song.Serial)))
	c.h = c.well.Max.Y + c.margin + c.micro.size.Y + c.shell
	return c
}

// holoLabel is the case's label, measured w wide.
type holoLabel struct {
	h, pad  int
	rarity  CardRarity
	sticker image.Point
	// brand is the mark on the sticker; brandLit is it again in faint
	// light, set a pixel under, so it reads pressed into the foil
	brand, brandLit, header cardBlock
	lines                   [4]cardBlock
	bars                    image.Point
	cert                    cardBlock
	digits                  string
	box                     image.Point
	grade, score            cardBlock
	// scoreShade is the score in shadow, set under it so it reads stamped
	scoreShade             cardBlock
	micro                  cardBlock
	paper, ink, plate, lit color.NRGBA
	// rule is a fine line of the paper's metal inset round the paper
	rule bool
	// coarse is how many pixels one of a foil's covers, more in a preview
	coarse int
}

// labelInks are the label's paper and inks for the card's rarity:
// ivory, cool silver, the bronze's blush, pale gold, and black printed in
// gold for Mythic.
func labelInks(r CardRarity, a *CardArt) (paper, ink, plate, lit color.NRGBA) {
	gold := palette.Signature(true).Gold
	fin := finishOf(r, a)
	ink, plate, lit = toneOf(gold, .2, .015, 0), toneOf(a.Deep, .1, .01, 0), fin.accent()
	// the desktop's gold reads copper this light, so the gold label turns
	// it to a pale yellow gold
	paleGold := hueOf(toneOf(gold, .87, .075, 0), 1.45)
	switch r {
	case RarityCommon:
		paper, lit = toneOf(gold, .9, .008, 0), cardInk(.9)
	case RarityRare:
		paper = toneOf(fin.metal[1], .87, .012, 0)
	case RarityEpic:
		paper = toneOf(fin.metal[1], .9, .03, 0)
	case RarityLegendary:
		paper, lit = paleGold, hueOf(toneOf(gold, .85, .14, 0), 1.45)
	case RarityMythic:
		paper, ink, lit = toneOf(a.Deep, .07, .008, 0), toneOf(paleGold, .8, .08, 0), toneOf(paleGold, .84, .09, 0)
	}
	return paper, ink, plate, lit
}

func labelStyle(face font.Font, weight font.Weight, px, line float32) libtheme.TextStyle {
	face.Weight = weight
	return libtheme.TextStyle{Face: face, Size: unit.Sp(px), Line: unit.Sp(px * line)}
}

func measureLabel(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, w int) holoLabel {
	px := float32(w)
	sans, mono := th.T.Name.Face, th.T.Mono.Face
	// the grade is the card's own finish, so the label never names a
	// rarity the card it holds does not wear
	l := holoLabel{pad: w * 35 / 1000, rarity: f.look.Rarity}
	l.paper, l.ink, l.plate, l.lit = labelInks(l.rarity, a)
	l.rule = l.rarity >= RarityRare
	quiet := palette.WithAlpha(l.ink, .55)

	l.sticker = image.Pt(w*31/100, w*10/100)
	l.coarse = f.look.fine(1)
	brand := f
	brand.ty = newCardType(th, float32(l.sticker.Y)*.0118)
	l.brand = record(gtx, cardSignature(th, brand, toneOf(a.Deep, .2, .006, 0)))
	l.brandLit = record(gtx, cardSignature(th, brand, cardInk(.3)))
	l.header = record(gtx, cardLabel(th, holoStyle(sans, font.Bold, px*.03), l.ink, 1, text.End, "Graded by plays"))

	l.box = image.Pt(w*28/100, 0)
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(w-2*l.pad-l.box.X-l.pad, w)}
	plays := strconv.Itoa(song.Plays) + " plays in 30 days"
	switch song.Plays {
	case 0:
		plays = "First listen this month"
	case 1:
		plays = "1 play in 30 days"
	}
	for i, line := range [4]string{song.Title, song.Artists, "Holo card No. " + serial(song.Serial), plays} {
		weight := font.Normal
		if i == 0 {
			weight = font.Bold
		}
		l.lines[i] = record(cell, cardLabel(th, labelStyle(sans, weight, px*.035, 1.12), l.ink, 1, text.Start, line))
	}
	score := ScoreOf(song.Plays)
	l.digits = serial(song.Serial) + serial(song.Plays) + serial(score)
	l.bars = image.Pt(cell.Constraints.Max.X, w*45/1000)
	l.cert = record(gtx, cardLabel(th, holoStyle(mono, font.Normal, px*.024), l.ink, 1, text.Start, l.digits[:4]+" "+l.digits[4:8]+" "+l.digits[8:]))

	l.grade = record(gtx, cardLabel(th, holoStyle(sans, font.Bold, px*.03), l.lit, 1, text.Start, strings.ToUpper(l.rarity.Name())))
	// the score stamped in the rarity's metal: a foil whose light runs
	// across it as the case leans, a prism at the light's edge the rarer
	// the card, and its shadow a little under it
	scoreStyle, fs := holoStyle(sans, font.Bold, px*.145), int(px*.145)
	yaw, pitch := f.look.lean(f.t)
	prism := [...]float64{0, .25, .35, .45, .8}[min(int(l.rarity), 4)]
	foil := paint.NewImageOp(gradeFoil(image.Pt(fs*2/l.coarse, fs*13/10/l.coarse), toneOf(l.lit, .45, .12, 0), toneOf(l.lit, .96, .06, 0), yaw, pitch, prism))
	m := op.Record(gtx.Ops)
	op.Offset(image.Pt(0, -fs)).Add(gtx.Ops) // the label paints from the baseline
	op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(float32(l.coarse), float32(l.coarse)))).Add(gtx.Ops)
	foil.Add(gtx.Ops)
	material := m.Stop()
	l.score = record(gtx, func(gtx layout.Context) layout.Dimensions {
		return widget.Label{MaxLines: 1, LineHeight: scoreStyle.Line, LineHeightScale: 1}.Layout(gtx, th.Theme.Shaper, scoreStyle.Face, scoreStyle.Size, strconv.Itoa(score), material)
	})
	l.scoreShade = record(gtx, cardLabel(th, scoreStyle, cardShade(.6), 1, text.Start, strconv.Itoa(score)))
	l.micro = record(gtx, cardLabel(th, holoStyle(mono, font.Normal, max(px*.0105, 7)), quiet, 1, text.Start,
		"Played on Ryotunes  No. "+serial(song.Serial)+"  "+strconv.Itoa(song.Plays)+" plays"))

	block := 0
	for _, b := range l.lines {
		block += b.size.Y
	}
	block += l.pad*6/10 + l.bars.Y + l.cert.size.Y
	l.box.Y = max(block, l.grade.size.Y+l.score.size.Y+l.pad/2)
	l.h = l.pad + l.sticker.Y + l.pad*7/10 + l.box.Y + l.pad*7/10 + l.micro.size.Y + l.pad/2
	return l
}

// hueOf is c turned to the hue h, in radians.
func hueOf(c color.NRGBA, h float64) color.NRGBA {
	o := colorToOKLCH(c)
	o.H = h
	return oklchToColor(o)
}

func toneOf(c color.NRGBA, l, chroma, turn float64) color.NRGBA {
	o := colorToOKLCH(c)
	o.L, o.C, o.H = l, min(o.C, chroma), o.H+turn
	return oklchToColor(o)
}

func cardShade(alpha float32) color.NRGBA { return palette.WithAlpha(color.NRGBA{A: 0xff}, alpha) }

func slabPath(gtx layout.Context, th *Theme, r image.Rectangle, corner int) clip.PathSpec {
	return holoPath(gtx, th, r, max(1, min(corner, r.Dx()/2, r.Dy()/2)))
}

// litStroke strokes a path in ink lit from the top left: full alpha there,
// a third of it at the bottom right.
func litStroke(gtx layout.Context, path clip.PathSpec, size image.Point, width float32, ink color.NRGBA) {
	area := clip.Stroke{Path: path, Width: width}.Op().Push(gtx.Ops)
	paint.LinearGradientOp{
		Stop1: f32.Pt(0, 0), Color1: ink,
		Stop2: f32.Pt(float32(size.X), float32(size.Y)), Color2: palette.WithAlpha(ink, float32(ink.A)/255*.33),
	}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	area.Pop()
}

// drawHoloCase draws the case in its own space, 0,0 at its top left, from
// the back: the clear shell, the insert, the label in its chamber, the
// step, the card in its sleeve, then the light on the acrylic and its edge.
func drawHoloCase(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, fin holoFinish, c holoCase, yaw, pitch float64) {
	size := image.Pt(c.w, c.h)
	bounds := image.Rectangle{Max: size}
	// a shape drawn inside another's clip is cut out twice on the GPU, so the
	// shell's clip is laid only on what would spill over it
	shell := clip.Outline{Path: slabPath(gtx, th, bounds, c.corner)}.Op()
	shellClip := shell.Push(gtx.Ops)
	// the clear rim: the ground shows through, smoked a little
	paintAll(gtx, palette.WithAlpha(a.Deep, .12))
	paintAll(gtx, cardInk(.03))
	shellClip.Pop()

	insert := bounds.Inset(c.shell)
	insertCorner := c.corner * 55 / 100
	insertClip := clip.Outline{Path: slabPath(gtx, th, insert, insertCorner)}.Op().Push(gtx.Ops)
	paintAll(gtx, toneOf(a.Deep, .055, .01, 0))
	paper, grain := slabTextures(c)
	blit(gtx, grain, insert, 1)
	insertClip.Pop()

	// the label chamber: black, walled by two bright lines, its lower lip
	// lit, the paper set in it
	chamberCorner := max(4, c.w*8/1000)
	paint.FillShape(gtx.Ops, toneOf(a.Deep, .03, .008, 0), clip.Outline{Path: slabPath(gtx, th, c.chamber, chamberCorner)}.Op())
	drawHoloLabel(gtx, c, paper, yaw, pitch)
	insetShade(gtx, c.paper, c.w*10/1000, .35)
	hair := max(1, float32(c.w)/900)
	litStroke(gtx, slabPath(gtx, th, c.chamber, chamberCorner), size, hair, cardInk(.6))
	litStroke(gtx, slabPath(gtx, th, c.chamber.Inset(3), chamberCorner-3), size, hair, cardInk(.25))
	lip := c.chamber.Max.Y - 3
	paint.FillShape(gtx.Ops, cardInk(.35), clip.Rect(image.Rect(c.chamber.Min.X+chamberCorner, lip, c.chamber.Max.X-chamberCorner, lip+1)).Op())

	// the moulded step down from the chamber
	step := c.chamber.Max.Y + 2
	paint.FillShape(gtx.Ops, cardShade(.6), clip.Rect(image.Rect(c.chamber.Min.X, step, c.chamber.Max.X, step+1)).Op())
	paint.FillShape(gtx.Ops, cardInk(.3), clip.Rect(image.Rect(c.chamber.Min.X, step+1, c.chamber.Max.X, step+2)).Op())

	// the clear sleeve the card sits in, shaped to it; the card floats a
	// little in it as the case leans
	wellCorner := holoCorner(th, c.card.w, 0) + c.gap
	paint.FillShape(gtx.Ops, mixColor(toneOf(a.Deep, .055, .01, 0), cardInk(1), .05), clip.Outline{Path: slabPath(gtx, th, c.well, wellCorner)}.Op())
	insetShade(gtx, c.well, c.gap*2, .4)
	drift := image.Pt(int(yaw/.55*float64(c.gap)*.5), int(pitch/.4*float64(c.gap)*.3))
	cardStack := op.Offset(c.well.Min.Add(image.Pt(c.gap, c.gap)).Add(drift)).Push(gtx.Ops)
	drawHoloFace(gtx, th, f, song, a, fin, c.card, yaw, pitch)
	cardStack.Pop()
	litStroke(gtx, slabPath(gtx, th, c.well, wellCorner), size, hair, cardInk(.5))
	paint.FillShape(gtx.Ops, cardShade(.5), clip.Stroke{Path: slabPath(gtx, th, c.well.Inset(-2), wellCorner+2), Width: hair}.Op())

	y := c.well.Max.Y + (c.h-c.shell-c.well.Max.Y-c.micro.size.Y)/2
	repeatRow(gtx, c.micro, image.Rect(c.chamber.Min.X, y, c.chamber.Max.X, y+c.micro.size.Y))

	shellClip = shell.Push(gtx.Ops)
	drawSlabGloss(gtx, f, c, yaw)
	shellClip.Pop()
	// the chamber's top wall catches the same light
	paint.FillShape(gtx.Ops, cardInk(.3), clip.Rect(image.Rect(c.chamber.Min.X+chamberCorner, c.chamber.Min.Y, c.chamber.Max.X-chamberCorner, c.chamber.Min.Y+1)).Op())
	drawSlabEdge(gtx, th, c, bounds, yaw, pitch)
}

// drawHoloLabel sets the label: the holographic sticker and what the grade
// measures; the song, its number and plays over the barcode and its digits;
// the grade box with the rarity over the score; micro text along the foot.
func drawHoloLabel(gtx layout.Context, c holoCase, texture paint.ImageOp, yaw, pitch float64) {
	l, r := c.label, c.paper
	paint.FillShape(gtx.Ops, l.paper, clip.Rect(r).Op())
	area := clip.Rect(r).Push(gtx.Ops)
	light := float32(colorToOKLCH(l.paper).L)
	paint.LinearGradientOp{Stop1: f32.Pt(0, float32(r.Min.Y)), Color1: cardInk(.12 * light), Stop2: f32.Pt(0, float32(r.Max.Y)), Color2: cardInk(0)}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	blit(gtx, texture, r, 1)
	area.Pop()
	if l.rule {
		inset := max(3, l.pad/4)
		paint.FillShape(gtx.Ops, palette.WithAlpha(l.lit, .75), clip.Stroke{Path: clip.Rect(r.Inset(inset)).Path(), Width: max(1, float32(c.w)/700)}.Op())
	}

	in := r.Inset(l.pad)
	drawSticker(gtx, l, image.Rectangle{Min: in.Min, Max: in.Min.Add(l.sticker)}, yaw, pitch)
	place(gtx, l.header, image.Pt(in.Max.X-l.header.size.X, in.Min.Y+(l.sticker.Y-l.header.size.Y)/2))
	ruleY := in.Min.Y + l.sticker.Y + l.pad*35/100
	paint.FillShape(gtx.Ops, palette.WithAlpha(l.ink, .35), clip.Rect(image.Rect(in.Min.X, ruleY, in.Max.X, ruleY+max(1, c.w/900))).Op())

	y := in.Min.Y + l.sticker.Y + l.pad*7/10
	top := y
	for _, b := range l.lines {
		place(gtx, b, image.Pt(in.Min.X, y))
		y += b.size.Y
	}
	y += l.pad * 6 / 10
	bars := image.Rectangle{Min: image.Pt(in.Min.X, y), Max: image.Pt(in.Min.X, y).Add(l.bars)}
	paperOnly := clip.Rect(r).Push(gtx.Ops)
	end := drawBarcode(gtx, bars, l.digits, l.ink, l.paper)
	paperOnly.Pop()
	place(gtx, l.cert, image.Pt((bars.Min.X+end-l.cert.size.X)/2, bars.Max.Y))

	box := image.Rect(in.Max.X-l.box.X, top, in.Max.X, top+l.box.Y)
	drawGradePlate(gtx, l, box, max(2, l.box.X/16), max(1.5, float32(c.w)/300), yaw, pitch)

	repeatRow(gtx, l.micro, image.Rect(in.Min.X, r.Max.Y-l.pad/2-l.micro.size.Y, in.Max.X, r.Max.Y-l.pad/2))
}

// drawGradePlate is the grade box as an enamelled plate in a metal frame:
// lit from the top, a rosette engraved behind the score as on a banknote,
// the rarity over a strip of the sticker's foil.
func drawGradePlate(gtx layout.Context, l holoLabel, box image.Rectangle, corner int, frame float32, yaw, pitch float64) {
	plate := clip.UniformRRect(box, corner)
	area := plate.Push(gtx.Ops)
	paint.LinearGradientOp{
		Stop1: f32.Pt(0, float32(box.Min.Y)), Color1: toneOf(l.plate, .2, .02, 0),
		Stop2: f32.Pt(0, float32(box.Max.Y)), Color2: toneOf(l.plate, .05, .01, 0),
	}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	mid := (box.Min.X + box.Max.X) / 2
	gy := box.Min.Y + (box.Dy()-l.grade.size.Y-l.score.size.Y)/2
	at := image.Pt(mid-l.score.size.X/2, gy+l.grade.size.Y)
	shed(gtx, cardSpeck, image.Rectangle{Min: at, Max: at.Add(l.score.size)}.Inset(-l.score.size.Y/3), .1)
	drawRosette(gtx, image.Pt(mid, at.Y+l.score.size.Y/2), float64(box.Dx())*.4, palette.WithAlpha(l.lit, .13))
	gloss := clip.Rect(image.Rect(box.Min.X, box.Min.Y, box.Max.X, box.Min.Y+box.Dy()*45/100)).Push(gtx.Ops)
	paint.LinearGradientOp{
		Stop1: f32.Pt(0, float32(box.Min.Y)), Color1: cardInk(.08),
		Stop2: f32.Pt(0, float32(box.Min.Y+box.Dy()*45/100)), Color2: cardInk(0),
	}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	gloss.Pop()
	area.Pop()

	// the frame: bright metal at the top left, its shade at the bottom
	// right, with a dark hairline inside
	ring := clip.Stroke{Path: plate.Path(gtx.Ops), Width: frame}.Op().Push(gtx.Ops)
	paint.LinearGradientOp{
		Stop1: layout.FPt(box.Min), Color1: toneOf(l.lit, .95, .06, 0),
		Stop2: layout.FPt(box.Max), Color2: toneOf(l.lit, .5, .1, 0),
	}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	ring.Pop()
	inset := int(frame + 1)
	paint.FillShape(gtx.Ops, cardShade(.5), clip.Stroke{Path: clip.UniformRRect(box.Inset(inset), max(1, corner-inset)).Path(gtx.Ops), Width: 1}.Op())

	place(gtx, l.grade, image.Pt(mid-l.grade.size.X/2, gy))
	strip := image.Rect(mid-box.Dx()*32/100, at.Y+l.score.size.Y/12, mid+box.Dx()*32/100, at.Y+l.score.size.Y/12+max(2, box.Dy()/55))
	blit(gtx, paint.NewImageOp(stickerFoil(strip.Size().Div(l.coarse).Add(image.Pt(1, 1)), yaw, pitch)), strip, 1)
	place(gtx, l.scoreShade, at.Add(image.Pt(0, max(1, l.score.size.Y/45))))
	place(gtx, l.score, at)
	// one glint on the score's shoulder, bright as the light passes
	glint := max(6, l.score.size.Y/3)
	tip := at.Add(image.Pt(l.score.size.X*82/100, l.score.size.Y*28/100))
	flash := math.Pow(.5+.5*math.Cos(2*math.Pi*(.3+yaw*1.2)), 10)
	shed(gtx, cardSpeck, image.Rect(tip.X-glint/2, tip.Y-glint/2, tip.X+glint/2, tip.Y+glint/2), float32(flash)*.9)
}

// drawRosette engraves a guilloche rosette of ten fine strands round mid,
// each a ring rippled 36 times, shifted a little from the last.
func drawRosette(gtx layout.Context, mid image.Point, radius float64, ink color.NRGBA) {
	side := int(radius*1.1) + 2
	rosetteCache.Lock()
	if rosetteCache.side != side || rosetteCache.ink != ink {
		rosetteCache.side, rosetteCache.ink = side, ink
		rosetteCache.img = paint.NewImageOp(rosette(side, radius, ink))
	}
	img := rosetteCache.img
	rosetteCache.Unlock()
	blit(gtx, img, image.Rect(mid.X-side, mid.Y-side, mid.X+side, mid.Y+side), 1)
}

// rosetteCache keeps the last rosette: ten strands of 720 strokes each
// cost more to outline every frame than the rest of the case.
var rosetteCache struct {
	sync.Mutex
	side int
	ink  color.NRGBA
	img  paint.ImageOp
}

func rosette(side int, radius float64, ink color.NRGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 2*side, 2*side))
	cardRows(2*side, func(y int) {
		for x := range 2 * side {
			dx, dy := float64(x-side)+.5, float64(y-side)+.5
			reach, angle := math.Hypot(dx, dy), math.Atan2(dy, dx)
			clear := 1.0
			for i := range 10 {
				ring := radius * (.5 + .05*float64(i))
				phase := 36*angle + float64(i)*.6
				r := ring * (1 + .06*math.Cos(phase))
				// the strand's slope brings its edge nearer than along the ray
				slope := ring * .06 * 36 * math.Sin(phase) / max(reach, 1)
				far := math.Abs(reach-r) / math.Sqrt(1+slope*slope)
				clear *= 1 - min(max(.9-far, 0), .8)*float64(ink.A)/255
			}
			a := 1 - clear
			at := y*img.Stride + x*4
			img.Pix[at], img.Pix[at+1], img.Pix[at+2], img.Pix[at+3] = uint8(float64(ink.R)*a+.5), uint8(float64(ink.G)*a+.5), uint8(float64(ink.B)*a+.5), uint8(255*a+.5)
		}
	})
	return img
}

// gradeFoil is brushed metal from hi at the top to lo at the foot, with a
// bright band of light across it where the lean puts it and, by prism, a
// little spectrum either side of the band.
func gradeFoil(size image.Point, lo, hi color.NRGBA, yaw, pitch, prism float64) *image.RGBA {
	img := image.NewRGBA(image.Rectangle{Max: size})
	w, h := float64(max(size.X, 1)), float64(max(size.Y, 1))
	top, foot := linearOf(hi), linearOf(lo)
	band := .5 + 1.1*yaw - .4*pitch
	cardRows(size.Y, func(y int) {
		state := rowNoise(uint32(size.X*31+size.Y), y)
		grain := 1 + (float64(state%1000)/1000-.5)*.12
		v := smoothstep(.15, .95, float64(y)/h)
		for x := range size.X {
			d := float64(x)/w*.7 + float64(y)/h*.3 - band
			shine := 1.4*falloff(d*d/.004) + .3*falloff(d*d/.08)
			fringe := spectral(560 + d/.12*200)
			spread := prism * falloff(d*d/.025)
			var lin [3]float64
			for ch := range 3 {
				lin[ch] = (top[ch]+(foot[ch]-top[ch])*v)*grain + shine + spread*fringe[ch]
			}
			most := max(lin[0], lin[1], lin[2], 1e-6)
			k := min(1, (1-falloff(1.6*most))/most*1.25)
			at := y*img.Stride + x*4
			for ch := range 3 {
				img.Pix[at+ch] = srgbOf[min(4095, int(lin[ch]*k*4095))]
			}
			img.Pix[at+3] = 255
		}
	})
	return img
}

// drawSticker is the label's hologram sticker: diffraction foil worked out
// for this lean, a bevelled edge, a few sparks, and the mark engraved. It
// stands a little off the paper.
func drawSticker(gtx layout.Context, l holoLabel, r image.Rectangle, yaw, pitch float64) {
	corner := max(2, r.Dy()/7)
	drop := max(1, r.Dy()/30)
	shed(gtx, cardShadow, r.Add(image.Pt(0, drop*2)).Inset(-r.Dy()/5), .45)
	area := clip.UniformRRect(r, corner).Push(gtx.Ops)
	blit(gtx, paint.NewImageOp(stickerFoil(r.Size().Div(l.coarse), yaw, pitch)), r, 1)
	bevel := max(2, r.Dy()/18)
	paint.FillShape(gtx.Ops, cardInk(.4), clip.Rect(image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+bevel)).Op())
	paint.FillShape(gtx.Ops, cardInk(.25), clip.Rect(image.Rect(r.Min.X, r.Min.Y, r.Min.X+bevel, r.Max.Y)).Op())
	paint.FillShape(gtx.Ops, cardShade(.25), clip.Rect(image.Rect(r.Min.X, r.Max.Y-bevel, r.Max.X, r.Max.Y)).Op())
	paint.FillShape(gtx.Ops, cardShade(.2), clip.Rect(image.Rect(r.Max.X-bevel, r.Min.Y, r.Max.X, r.Max.Y)).Op())
	// sparks: fixed points, each bright near its own lean
	state := uint32(r.Dx()*7919+r.Dy()) | 1
	spark := max(4, r.Dy()/5)
	// centres a spark and a corner in, so none is cut by the outline
	in := r.Inset(spark/2 + corner/2)
	for range 9 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		if in.Empty() {
			break
		}
		x, y := in.Min.X+int(state%uint32(in.Dx())), in.Min.Y+int(state>>12%uint32(in.Dy()))
		flash := math.Pow(.5+.5*math.Cos(2*math.Pi*(float64(state>>20%1000)/1000+yaw*1.5)), 16)
		shed(gtx, cardSpeck, image.Rect(x-spark/2, y-spark/2, x+spark/2, y+spark/2), float32(flash))
	}
	at := image.Pt(r.Min.X+(r.Dx()-l.brand.size.X)/2, r.Min.Y+(r.Dy()-l.brand.size.Y)/2)
	place(gtx, l.brandLit, at.Add(image.Pt(0, 1)))
	place(gtx, l.brand, at)
	area.Pop()
	paint.FillShape(gtx.Ops, cardShade(.35), clip.Stroke{Path: clip.UniformRRect(r, corner).Path(gtx.Ops), Width: 1}.Op())
}

// The sticker's foil is a diffraction grating, as real hologram foil is:
// grooves a micron apart, here in rings round the sticker's middle as on a
// CD. Each pixel's colour is the wavelength the grating sends from the
// light to the eye, d(sin in + sin out) = m λ, so the rainbow streak moves
// as the case leans. The idea follows holo.spot (MIT); the code is ours.
const (
	gratingPitch = 1100.0 // nm between grooves
	// lightSpread is how far, along the grooves, a light still sends
	// colour: small gives one sharp saturated blade, large pastels
	lightSpread = .025
)

// spectrum is the colour of each wavelength from 300 to 899 nm in linear
// light, softened by the width of the studio light so bands blend.
var spectrum = func() [600][3]float64 {
	var sharp, out [600][3]float64
	for i := range sharp {
		l := float64(300 + i)
		var r, g, b float64
		switch {
		case l < 380 || l >= 700:
			continue
		case l < 440:
			r, b = (440-l)/60, 1
		case l < 490:
			g, b = (l-440)/50, 1
		case l < 510:
			g, b = 1, (510-l)/20
		case l < 580:
			r, g = (l-510)/70, 1
		case l < 645:
			r, g = 1, (645-l)/65
		default:
			r = 1
		}
		fall := 1.0
		if l < 420 {
			fall = .3 + .7*(l-380)/40
		} else if l > 660 {
			fall = .3 + .7*(700-l)/40
		}
		sharp[i] = [3]float64{r * r * fall, g * g * fall, b * b * fall}
	}
	const sigma = 18.0
	for i := range out {
		var sum [3]float64
		weight := 0.0
		for k := -54; k <= 54; k++ {
			if i+k < 0 || i+k >= len(sharp) {
				continue
			}
			w := math.Exp(-float64(k*k) / (2 * sigma * sigma))
			weight += w
			for ch := range 3 {
				sum[ch] += sharp[i+k][ch] * w
			}
		}
		for ch := range 3 {
			out[i][ch] = sum[ch] / weight
		}
	}
	// balanced so all the colours together make white, as metal under a
	// white light does, not a warm beige
	var total [3]float64
	for _, c := range out {
		for ch := range 3 {
			total[ch] += c[ch]
		}
	}
	most := max(total[0], total[1], total[2])
	for i := range out {
		for ch := range 3 {
			out[i][ch] *= most / total[ch]
		}
	}
	return out
}()

// srgbOf is linearToSRGB for 0..1 in 4096 steps, as 8 bit; the foil
// needs three a pixel every frame.
var srgbOf = func() (out [4096]uint8) {
	for i := range out {
		out[i] = uint8(255*linearToSRGB(float64(i)/4095) + .5)
	}
	return out
}()

func spectral(nm float64) [3]float64 {
	i := int(nm) - 300
	if i < 0 || i >= len(spectrum) {
		return [3]float64{}
	}
	return spectrum[i]
}

// stickerFoil is the hologram at one lean. A key light hangs above the
// top left and a weaker one to the right, both swinging with the case; the
// eye looks from in front. The mirror is polished aluminium showing a
// bright sky over a dark horizon, which slides as the case leans.
func stickerFoil(size image.Point, yaw, pitch float64) *image.RGBA {
	img := image.NewRGBA(image.Rectangle{Max: size})
	w, h := float64(max(size.X, 1)), float64(max(size.Y, 1))
	type light struct{ x, y, power float64 }
	lights := [2]light{{-.42 + .85*yaw/.55, -.5 + .35*pitch/.4, 1.6}, {.55 + .6*yaw/.55, -.2 + .3*pitch/.4, .5}}
	for i, l := range lights {
		n := math.Sqrt(l.x*l.x + l.y*l.y + 1)
		lights[i].x, lights[i].y = l.x/n, l.y/n
		// the narrow fan keeps the wide one's energy, so the blade is bright
		lights[i].power *= math.Sqrt(.14 / lightSpread)
	}
	eye := 2.5 * w
	cx, cy := w*.5, h*.5
	cardRows(size.Y, func(y int) {
		state := rowNoise(uint32(size.X*131+size.Y), y)
		grain := (float64(state%1000)/1000 - .5) * .04
		for x := range size.X {
			px, py := float64(x)+.5, float64(y)+.5
			v := py/h - 1.4*pitch + .5*yaw*(px/w-.5)
			mirror := .5 + .3*(1-v) - .16*smoothstep(.42, .58, v) + .1*smoothstep(.58, 1, v) + grain
			vx, vy := (cx-px)/eye, (cy-py)/eye
			gx, gy := px-cx, py-cy
			gl := math.Hypot(gx, gy)
			if gl < 1e-3 {
				gx, gy, gl = 1, 0, 1
			}
			// the grooves themselves, a faint ring every few pixels
			mirror += .025 * wave(gl*2.1/(2*math.Pi)+.25)
			gx, gy = gx/gl, gy/gl
			var lin [3]float64
			for _, l := range lights {
				// along the grooves the light and the eye must mirror,
				// or nothing reaches the eye in colour
				along := (l.x+vx)*-gy + (l.y+vy)*gx
				reach := l.power * falloff(along*along/lightSpread)
				across := math.Abs((l.x+vx)*gx + (l.y+vy)*gy)
				first, second := spectral(gratingPitch*across), spectral(gratingPitch*across/2)
				for ch := range 3 {
					lin[ch] += reach * (first[ch] + .35*second[ch])
				}
			}
			for ch := range 3 {
				lin[ch] += mirror * mirror * .9
			}
			// toned on the brightest channel, so a bright blade keeps
			// its hue instead of washing to white
			most := max(lin[0], lin[1], lin[2], 1e-6)
			k := (1 - falloff(1.25*most)) / most
			at := y*img.Stride + x*4
			for ch := range 3 {
				img.Pix[at+ch] = srgbOf[min(4095, int(lin[ch]*k*4095))]
			}
			img.Pix[at+3] = 255
		}
	})
	return img
}

// itf are the Interleaved 2 of 5 patterns of the digits 0 to 9, a 1 for
// each wide element.
var itf = [10][5]byte{
	{0, 0, 1, 1, 0}, {1, 0, 0, 0, 1}, {0, 1, 0, 0, 1}, {1, 1, 0, 0, 0}, {0, 0, 1, 0, 1},
	{1, 0, 1, 0, 0}, {0, 1, 1, 0, 0}, {0, 0, 0, 1, 1}, {1, 0, 0, 1, 0}, {0, 1, 0, 1, 0},
}

// itfWidths are the element widths, bar first, of digits (an even count)
// as Interleaved 2 of 5, in narrow modules: a start, each pair of digits
// with the first in the bars and the second in the spaces, a stop.
func itfWidths(digits string) []int {
	out := []int{1, 1, 1, 1}
	for i := 0; i+1 < len(digits); i += 2 {
		bars, spaces := itf[digits[i]-'0'], itf[digits[i+1]-'0']
		for k := range 5 {
			out = append(out, 1+2*int(bars[k]), 1+2*int(spaces[k]))
		}
	}
	return append(out, 3, 1, 1)
}

// drawBarcode prints digits as a barcode from r's left, its modules as
// wide as r allows up to 3 px, on plain paper with the 10 module quiet
// zone each side (the left one in the label's margin), and says where the
// bars end.
func drawBarcode(gtx layout.Context, r image.Rectangle, digits string, ink, paper color.NRGBA) int {
	widths := itfWidths(digits)
	modules := 0
	for _, w := range widths {
		modules += w
	}
	unit := min(3, max(1, r.Dx()/(modules+10)))
	paint.FillShape(gtx.Ops, paper, clip.Rect(image.Rect(r.Min.X-10*unit, r.Min.Y, r.Min.X+(modules+10)*unit, r.Max.Y)).Op())
	x := r.Min.X
	for i, w := range widths {
		if i%2 == 0 {
			paint.FillShape(gtx.Ops, ink, clip.Rect(image.Rect(x, r.Min.Y, x+w*unit, r.Max.Y)).Op())
		}
		x += w * unit
	}
	return x
}

// repeatRow sets as many whole lines of micro text as fit across r, spaced
// evenly, so no copy is cut.
func repeatRow(gtx layout.Context, b cardBlock, r image.Rectangle) {
	if b.size.X <= 0 || r.Dx() < b.size.X {
		return
	}
	n := r.Dx() / b.size.X
	step := float32(r.Dx()) / float32(n)
	for i := range n {
		place(gtx, b, image.Pt(r.Min.X+int(float32(i)*step+(step-float32(b.size.X))/2), r.Min.Y))
	}
}

// insetShade is the shadow cast inside a recess by its top and left walls.
func insetShade(gtx layout.Context, r image.Rectangle, depth int, alpha float32) {
	if depth <= 0 {
		return
	}
	for _, side := range []struct {
		rect     image.Rectangle
		from, to f32.Point
	}{
		{image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+depth), f32.Pt(0, float32(r.Min.Y)), f32.Pt(0, float32(r.Min.Y+depth))},
		{image.Rect(r.Min.X, r.Min.Y, r.Min.X+depth*2/3, r.Max.Y), f32.Pt(float32(r.Min.X), 0), f32.Pt(float32(r.Min.X+depth*2/3), 0)},
	} {
		area := clip.Rect(side.rect).Push(gtx.Ops)
		paint.LinearGradientOp{Stop1: side.from, Color1: cardShade(alpha), Stop2: side.to, Color2: cardShade(0)}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		area.Pop()
	}
}

// drawSlabGloss is the light on the acrylic's face: one reflected plane
// with a hard edge across the top left, sliding with the lean, a soft
// light that follows it, and one sweep across the case each loop.
func drawSlabGloss(gtx layout.Context, f cardFrame, c holoCase, yaw float64) {
	shift := float32(c.w) * .04 * float32(yaw)
	a, b := f32.Pt(float32(c.w)*.58+shift, 0), f32.Pt(0, float32(c.h)*.34+shift*1.7)
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(0, 0))
	p.LineTo(a)
	p.LineTo(b)
	p.Close()
	paint.FillShape(gtx.Ops, cardInk(.045), clip.Outline{Path: p.End()}.Op())
	p.Begin(gtx.Ops)
	p.MoveTo(a)
	p.LineTo(b)
	paint.FillShape(gtx.Ops, cardInk(.06), clip.Stroke{Path: p.End(), Width: 2}.Op())

	gx := float32(c.w) * float32(.35-yaw*.25)
	shed(gtx, cardSpeck, image.Rect(int(gx)-c.w*7/10, c.h/4-c.w*7/10, int(gx)+c.w*7/10, c.h/4+c.w*7/10), .05)
	sweep := smoothstep(.12, .5, f.t)
	if sweep > 0 && sweep < 1 {
		x := float32(c.w) * float32(-.6+1.9*sweep)
		streak := op.Affine(f32.AffineId().Rotate(f32.Pt(0, 0), -.45).Offset(f32.Pt(x, -float32(c.h)*.15))).Push(gtx.Ops)
		shed(gtx, cardStreak, image.Rect(0, 0, c.w/4, c.h*2), float32(.3*math.Sin(math.Pi*sweep)))
		streak.Pop()
	}
}

// drawSlabEdge is the acrylic's cut edge, as fine lines at set depths into
// the rim: a bright outer line, the clear face, a bright and a dark line
// where the edge bends, a lift, and the dark step down to the insert. The
// light comes from the top left; one bright run on the left rim follows
// the lean.
func drawSlabEdge(gtx layout.Context, th *Theme, c holoCase, bounds image.Rectangle, yaw, pitch float64) {
	size := bounds.Size()
	s := float64(c.shell)
	line := func(t, width float64, ink color.NRGBA) {
		inset := int(s * t)
		litStroke(gtx, slabPath(gtx, th, bounds.Inset(inset), c.corner-inset*45/100), size, float32(width), ink)
	}
	line(0, 3, cardInk(.85))
	line(.24, s*.22, cardInk(.1))
	line(.38, 1, cardInk(.55))
	line(.42, 1, cardShade(.5))
	line(.82, 1, cardInk(.45))
	line(.94, s*.12, cardShade(.55))
	run := float32(c.h) * .18
	mid := float32(c.h) * float32(.3-pitch*.15)
	x := float32(max(1, c.shell/12))
	alpha := float32(.95 * (.6 + .4*yaw/.55))
	for half, from := range [2]float32{mid - run/2, mid} {
		area := clip.Rect(image.Rect(int(x), int(from), int(x+2), int(from+run/2))).Push(gtx.Ops)
		c1, c2 := cardInk(0), cardInk(alpha)
		if half == 1 {
			c1, c2 = c2, c1
		}
		paint.LinearGradientOp{Stop1: f32.Pt(0, from), Color1: c1, Stop2: f32.Pt(0, from+run/2), Color2: c2}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		area.Pop()
	}
}

// slabTextures are the label paper's guilloche and the insert's brushed
// grain. They are the same for every frame of a case, so they are drawn
// once and kept.
func slabTextures(c holoCase) (paper, grain paint.ImageOp) {
	key := slabKey{c.paper.Size(), image.Pt(c.w, c.h), c.label.ink}
	slabCache.Lock()
	defer slabCache.Unlock()
	if slabCache.ok && slabCache.key == key {
		return slabCache.paper, slabCache.grain
	}
	fade := 1.0
	if c.label.rarity == RarityMythic {
		// light ink on black turns to haze at the paper's strength
		fade = .5
	}
	slabCache.key, slabCache.ok = key, true
	slabCache.paper = paint.NewImageOp(guilloche(c.paper.Size(), c.label.ink, fade))
	slabCache.grain = paint.NewImageOp(brushed(image.Pt(c.w-2*c.shell, c.h-2*c.shell)))
	return slabCache.paper, slabCache.grain
}

type slabKey struct {
	paper, insert image.Point
	ink           color.NRGBA
}

// ponytail: one case kept, enough for the preview or a save; key it by
// card if several cards ever draw at once.
var slabCache struct {
	sync.Mutex
	key          slabKey
	ok           bool
	paper, grain paint.ImageOp
}

// guilloche is fine security print: three strands of hairline waves that
// cross and interlace across the paper.
func guilloche(size image.Point, ink color.NRGBA, fade float64) *image.RGBA {
	img := image.NewRGBA(image.Rectangle{Max: size})
	w, h := float64(max(size.X, 1)), float64(max(size.Y, 1))
	strand := func(v, phase float64) float64 {
		c := pow6(.5 + .5*math.Cos(2*math.Pi*(v*h/7+phase)))
		return c * c
	}
	for y := range size.Y {
		for x := range size.X {
			u, v := float64(x)/w, float64(y)/h
			wave := .5 * math.Sin(2*math.Pi*(u*5+v*.8))
			s := strand(v, wave*1.3) + strand(v, -wave*1.3) + strand(v, .65*math.Sin(2*math.Pi*(u*2-v*.5))+.5)
			a := min(1, s) * .07 * fade
			at := y*img.Stride + x*4
			img.Pix[at] = uint8(float64(ink.R) * a)
			img.Pix[at+1] = uint8(float64(ink.G) * a)
			img.Pix[at+2] = uint8(float64(ink.B) * a)
			img.Pix[at+3] = uint8(255 * a)
		}
	}
	return img
}

// brushed is the insert's grain: fine vertical streaks of light, each
// column its own and drifting slowly down it, and a darker one now and then.
func brushed(size image.Point) *image.RGBA {
	img := image.NewRGBA(image.Rectangle{Max: size})
	state := uint32(2463534242)
	for x := range size.X {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		base := .018 + .022*float64(state%1000)/1000
		for y := range size.Y {
			at := y*img.Stride + x*4
			if x%7 == 0 {
				img.Pix[at+3] = 8
				continue
			}
			v := uint8(255 * (base + .006*math.Sin(float64(y)/40+float64(x))))
			img.Pix[at], img.Pix[at+1], img.Pix[at+2], img.Pix[at+3] = v, v, v, v
		}
	}
	return img
}
