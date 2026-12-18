package look

import (
	"image"
	"image/color"
	"math"
	"strconv"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

// The Holo look: the song as a collectible card, sealed in a graded case
// whose label carries the card's number, its rarity and its score. The
// rarity, earned by playing the song, picks the finish: stone, silver, the
// cover's own foil, Ryoku gold, or a full-art obsidian card. The case
// tilts a little once a loop and the light moves over it; the lyric on
// the card is sung with the song.

// holoCard is one card's measured parts, in its own pixels.
type holoCard struct {
	w, h, rim, pad int
	art            image.Rectangle
	title, artist  cardBlock
	// verse is where the sung line stands, two rows of px tall
	verse image.Rectangle
	px    int
	sign  image.Rectangle
	times [2]cardBlock
	// engraved cuts the corners, else they are round; face is the inner
	// face's corner
	engraved bool
	face     int
	fullArt  bool
}

func holoStyle(face font.Font, weight font.Weight, px float32) libtheme.TextStyle {
	face.Weight = weight
	return libtheme.TextStyle{Face: face, Size: unit.Sp(px), Line: unit.Sp(px * 1.16)}
}

// measureHolo lays a card w wide out top to bottom and says how tall it is.
func measureHolo(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, w int) holoCard {
	c := holoCard{w: w, rim: w * 3 / 100, pad: w * 55 / 1000, engraved: th.Engraved(), fullArt: f.look.Rarity == RarityMythic}
	c.face = holoCorner(th, w, c.rim)
	px := float32(w)
	sans, mono := th.T.Name.Face, th.T.Mono.Face
	inner := w - 2*(c.rim+c.pad)
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(inner, 4*w)}
	c.title = record(cell, cardLabel(th, holoStyle(sans, font.Bold, px*.074), cardInk(1), 2, text.Start, song.Title))
	c.artist = record(cell, cardLabel(th, holoStyle(sans, font.Medium, px*.044), cardTint(a, .84), 1, text.Start, song.Artists))

	y := c.rim + c.pad + c.title.size.Y + c.artist.size.Y + c.pad*6/10
	c.art = image.Rect(c.rim+c.pad, y, w-c.rim-c.pad, y+inner)
	y = c.art.Max.Y + c.pad*7/10
	if len(song.Lines) > 0 {
		c.px = w * 40 / 1000
		c.verse = image.Rect(c.art.Min.X, y, c.art.Max.X, y+c.px*2*104/100)
		y = c.verse.Max.Y + c.pad*6/10
	}
	c.times = cardClocks(gtx, th, f, song, holoStyle(mono, font.Normal, px*.028))
	c.sign = image.Rect(c.art.Min.X, y, c.art.Max.X, y+w*6/100)
	c.h = c.sign.Max.Y + c.pad + c.rim
	if c.fullArt {
		c.art = image.Rect(c.rim, c.rim, w-c.rim, c.h-c.rim)
	}
	return c
}

// holoLabel is the case's label, measured.
type holoLabel struct {
	h, pad      int
	brand       cardBlock
	serial      cardBlock
	rarity      cardBlock
	score, caps cardBlock
	pip         int
}

func measureLabel(gtx layout.Context, th *Theme, f cardFrame, song CardSong, fin holoFinish, w int) holoLabel {
	px := float32(w)
	sans, mono := th.T.Name.Face, th.T.Mono.Face
	l := holoLabel{pad: w * 4 / 100, pip: w * 15 / 1000}
	brand := f
	brand.ty = newCardType(th, px/1000*1.1)
	l.brand = record(gtx, cardSignature(th, brand, cardInk(.94)))
	l.serial = record(gtx, cardLabel(th, holoStyle(mono, font.Normal, px*.03), cardInk(.62), 1, text.Start, "No. "+serial(song.Serial)))
	l.rarity = record(gtx, cardLabel(th, holoStyle(sans, font.Bold, px*.034), fin.accent(), 1, text.Start, f.look.Rarity.Name()))
	l.score = record(gtx, cardLabel(th, holoStyle(sans, font.Bold, px*.072), cardInk(.96), 1, text.Start, strconv.Itoa(ScoreOf(song.Plays))))
	l.caps = record(gtx, cardLabel(th, holoStyle(sans, font.Medium, px*.026), cardInk(.62), 1, text.Start, "score"))
	left := l.brand.size.Y + l.serial.size.Y
	right := l.rarity.size.Y + l.score.size.Y
	l.h = 2*l.pad + max(left+l.pad/2, right)
	return l
}

func serial(n int) string {
	s := strconv.Itoa(max(n, 0) % 10000)
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

// cardSignature is the Ryoku mark and Ryotunes, in ink.
func cardSignature(th *Theme, f cardFrame, ink color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		ty := f.ty
		markSize := int(float32(ty.brand.Size) * 1.15)
		name := record(gtx, cardLabel(th, ty.brand, ink, 1, text.Start, "Ryotunes"))
		height := max(markSize, name.size.Y)
		mark := op.Offset(image.Pt(0, (height-markSize)/2)).Push(gtx.Ops)
		RyokuMark(unit.Dp(markSize), ink)(gtx)
		mark.Pop()
		place(gtx, name, image.Pt(markSize+int(12*ty.scale), (height-name.size.Y)/2))
		return layout.Dimensions{Size: image.Pt(markSize+int(12*ty.scale)+name.size.X, height)}
	}
}

// holoFinish is a rarity's finish: the metal of the rim from one shade to
// the other across the card, how much light it catches, the sheen and
// glitter over the art, and the fine lines on the face. Every label is the
// same dark stone; only its rarity, pips and score wear the metal.
type holoFinish struct {
	metal        [2]color.NRGBA
	shine, sheen float64
	glitter      uint32
	fleck        color.NRGBA
	rosette      float64
	glints       int
	// line is a thin line of gold round the face, on the obsidian card
	line bool
}

// The metals climb one ramp, graphite to steel to bronze to Ryoku gold,
// then black and gold: no hue that is not already the desktop's.
func finishOf(r CardRarity, a *CardArt) holoFinish {
	gold := palette.Signature(true).Gold
	tone := func(c color.NRGBA, l, chroma, turn float64) color.NRGBA {
		o := colorToOKLCH(c)
		o.L, o.C, o.H = l, min(o.C, chroma), o.H+turn
		return oklchToColor(o)
	}
	metal := func(l0, l1, chroma float64) [2]color.NRGBA {
		return [2]color.NRGBA{tone(gold, l0, chroma, -.15), tone(gold, l1, chroma*.7, .1)}
	}
	switch r {
	case RarityRare:
		return holoFinish{metal: metal(.66, .88, .012), shine: .4, sheen: .06, rosette: .045}
	case RarityEpic:
		return holoFinish{metal: metal(.5, .74, .07), shine: .42, sheen: .09, glitter: 600, fleck: cardInk(1), rosette: .06, glints: 2}
	case RarityLegendary:
		return holoFinish{metal: [2]color.NRGBA{tone(gold, .66, .15, 0), tone(gold, .86, .1, .12)}, shine: .5, sheen: .1, glitter: 260, fleck: tone(gold, .94, .06, 0), rosette: .08, glints: 4}
	case RarityMythic:
		return holoFinish{metal: [2]color.NRGBA{tone(a.Deep, .14, .01, 0), tone(a.Deep, .3, .02, 0)}, shine: .6, sheen: .12, glitter: 220, fleck: tone(gold, .9, .1, 0), glints: 5, line: true}
	}
	return holoFinish{metal: [2]color.NRGBA{tone(a.Deep, .33, .01, 0), tone(a.Deep, .43, .01, 0)}, shine: .12}
}

// accent is the metal the label's rarity is set in: the rim's bright
// shade, gold on the obsidian card, plain ink on stone.
func (fin holoFinish) accent() color.NRGBA {
	switch {
	case fin.line:
		return fin.fleck
	case fin.shine < .3:
		return cardInk(.82)
	}
	return fin.metal[1]
}

// holoCase is the case's measure round a card w wide.
type holoCase struct {
	w, h, border int
	label        holoLabel
	card         holoCard
}

func measureCase(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, fin holoFinish, w int) holoCase {
	c := holoCase{border: w * 45 / 1000}
	c.card = measureHolo(gtx, th, f, song, a, w)
	c.label = measureLabel(gtx, th, f, song, fin, w)
	c.w = w + 2*c.border
	c.h = c.border + c.label.h + c.border*8/10 + c.card.h + c.border
	return c
}

func drawCardHolo(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt) {
	wide := f.size.X > f.size.Y
	// the case fills the card, past the apps' safe margins: those keep
	// small text from their buttons, and the case's edges are no text
	room := image.Rect(f.size.X*5/100, f.size.Y*5/100, f.size.X*95/100, f.size.Y*95/100)
	if wide {
		room = image.Rect(f.safe.Min.X, f.size.Y*6/100, f.size.X/2, f.size.Y*94/100)
	}
	fin := finishOf(f.look.Rarity, a)
	w := room.Dx() * 1000 / 1090
	c := measureCase(gtx, th, f, song, a, fin, w)
	for range 2 {
		if c.h <= room.Dy() {
			break
		}
		c = measureCase(gtx, th, f, song, a, fin, w*room.Dy()/c.h)
		w = c.card.w
	}
	centre := f32.Pt(float32(room.Min.X+room.Max.X)/2, float32(room.Min.Y+room.Max.Y)/2)

	// the tilt: one slow lean left and back and a small nod once a loop,
	// as a case held still in the hand
	turn := 2 * math.Pi * f.t
	yaw := .55 * math.Sin(turn)
	pitch := .4 * math.Sin(turn+1.3)

	aura := image.Rect(int(centre.X)-c.w, int(centre.Y)-c.h*7/10, int(centre.X)+c.w, int(centre.Y)+c.h*7/10)
	blit(gtx, a.glow, aura, .7)
	drawCardMotes(gtx, f, 8, .2)
	drawHoloGlints(gtx, f, a, centre, c.w, c.h, fin.glints)
	shadow := image.Rect(-c.w/2, -c.h/2, c.w/2, c.h/2).Add(image.Pt(int(centre.X-float32(yaw)*float32(c.w)*.03), int(centre.Y+float32(c.h)*.03)))
	blit(gtx, cardShadow, shadow.Inset(-c.w/6), .8)

	stack := op.Affine(f32.AffineId().
		Offset(centre.Sub(f32.Pt(float32(c.w)/2, float32(c.h)/2))).
		Scale(centre, f32.Pt(1-.015*float32(math.Abs(yaw)), 1)).
		Rotate(centre, float32(pitch)*.006)).Push(gtx.Ops)
	drawHoloCase(gtx, th, f, song, a, fin, c, yaw, pitch)
	stack.Pop()

	if wide {
		drawHoloAside(gtx, th, f, song, a, image.Rect(f.size.X/2+int(40*f.ty.scale), f.safe.Min.Y, f.safe.Max.X, f.safe.Max.Y))
	}
}

// drawHoloCase draws the case in its own space, 0,0 at its top left: the
// acrylic, the label, the card sealed under it, and the light on top.
func drawHoloCase(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, fin holoFinish, c holoCase, yaw, pitch float64) {
	bounds := image.Rect(0, 0, c.w, c.h)
	corner := holoCorner(th, c.w, 0)
	body := clip.Outline{Path: holoPath(gtx, th, bounds, corner)}.Op().Push(gtx.Ops)
	paintAll(gtx, palette.WithAlpha(mixColor(a.Deep, cardInk(1), .2), .55))
	// the label sits in its own recess at the top
	plate := image.Rect(c.border, c.border, c.w-c.border, c.border+c.label.h)
	plateCorner := holoCorner(th, c.w, c.border)
	recess := clip.Outline{Path: holoPath(gtx, th, plate, plateCorner)}.Op().Push(gtx.Ops)
	paintAll(gtx, mixColor(a.Deep, cardInk(1), .06))
	recess.Pop()
	paint.FillShape(gtx.Ops, palette.WithAlpha(fin.accent(), .35), clip.Stroke{Path: holoPath(gtx, th, plate, plateCorner), Width: max(1, float32(c.w)/500)}.Op())
	drawHoloLabel(gtx, c.label, plate, f, fin)

	at := image.Pt(c.border, c.border+c.label.h+c.border*8/10)
	cardStack := op.Offset(at).Push(gtx.Ops)
	drawHoloFace(gtx, th, f, song, a, fin, c.card, yaw, pitch)
	cardStack.Pop()

	// acrylic: a broad soft light leaning with the tilt, and one bright
	// sweep crossing the case once a loop
	gx := float32(c.w) * float32(.35-yaw*.25)
	gy := float32(c.h) * float32(.25-pitch*.1)
	blit(gtx, cardSpeck, image.Rect(int(gx)-c.w*7/10, int(gy)-c.w*7/10, int(gx)+c.w*7/10, int(gy)+c.w*7/10), .1)
	sweep := smoothstep(.12, .5, f.t)
	if sweep > 0 && sweep < 1 {
		x := float32(c.w) * float32(-.6+1.9*sweep)
		streak := op.Affine(f32.AffineId().Rotate(f32.Pt(0, 0), -.45).Offset(f32.Pt(x, -float32(c.h)*.15))).Push(gtx.Ops)
		blit(gtx, cardStreak, image.Rect(0, 0, c.w/4, c.h*2), float32(.35*math.Sin(math.Pi*sweep)))
		streak.Pop()
	}
	body.Pop()
	// the acrylic's edges: a bright outer rim and a fainter bevel inside
	edge := max(1.5, float32(c.w)/320)
	paint.FillShape(gtx.Ops, cardInk(.38), clip.Stroke{Path: holoPath(gtx, th, bounds, corner), Width: edge}.Op())
	paint.FillShape(gtx.Ops, cardInk(.12), clip.Stroke{Path: holoPath(gtx, th, bounds.Inset(c.border/3), holoCorner(th, c.w, c.border/3)), Width: edge * .7}.Op())
}

// drawHoloLabel sets the label: the brand and the card's number on the
// left; the rarity, its pips and the score on the right.
func drawHoloLabel(gtx layout.Context, l holoLabel, plate image.Rectangle, f cardFrame, fin holoFinish) {
	in := plate.Inset(l.pad)
	place(gtx, l.brand, in.Min)
	place(gtx, l.serial, image.Pt(in.Min.X, in.Max.Y-l.serial.size.Y))
	x := in.Max.X - l.rarity.size.X
	place(gtx, l.rarity, image.Pt(x, in.Min.Y))
	// five pips, lit as far as the rarity reaches
	y := in.Min.Y + l.rarity.size.Y/2
	for i := range 5 {
		cx := x - l.pip*2 - (4-i)*l.pip*2
		ink := cardInk(.18)
		if i <= int(f.look.Rarity) {
			ink = fin.accent()
		}
		var p clip.Path
		p.Begin(gtx.Ops)
		r := float32(l.pip) * .62
		c := f32.Pt(float32(cx), float32(y))
		p.MoveTo(c.Add(f32.Pt(0, -r)))
		p.LineTo(c.Add(f32.Pt(r, 0)))
		p.LineTo(c.Add(f32.Pt(0, r)))
		p.LineTo(c.Add(f32.Pt(-r, 0)))
		p.Close()
		paint.FillShape(gtx.Ops, ink, clip.Outline{Path: p.End()}.Op())
	}
	sx := in.Max.X - l.score.size.X
	place(gtx, l.score, image.Pt(sx, in.Max.Y-l.score.size.Y+l.score.size.Y/8))
	place(gtx, l.caps, image.Pt(sx-l.caps.size.X-l.pad/3, in.Max.Y-l.caps.size.Y-l.score.size.Y/12))
}

// holoCorner is the corner of a shape inset into a card w wide, in the
// desktop style: Lithic cuts it, the others round it as their dialogs, so
// the rim, the face and the art keep one even border all round.
func holoCorner(th *Theme, w, inset int) int {
	if th.Engraved() {
		return max(w*6/100-inset*41/100, w/60)
	}
	return max(int(th.Spec().Corner.Dialog*float32(w)/420)-inset, w/60)
}

func holoPath(gtx layout.Context, th *Theme, r image.Rectangle, corner int) clip.PathSpec {
	if th.Engraved() {
		return kit.CutPath(gtx.Ops, r, corner, corner, corner, corner)
	}
	return clip.UniformRRect(r, corner).Path(gtx.Ops)
}

// inFace reports whether p lies on the card's inner face, inside its rim.
func (c holoCard) inFace(p image.Point) bool {
	dx, dy := min(p.X-c.rim, c.w-c.rim-p.X), min(p.Y-c.rim, c.h-c.rim-p.Y)
	if dx < 0 || dy < 0 {
		return false
	}
	if c.engraved {
		return dx+dy >= c.face
	}
	if dx >= c.face || dy >= c.face {
		return true
	}
	return math.Hypot(float64(c.face-dx), float64(c.face-dy)) <= float64(c.face)
}

// drawHoloFace draws the card in its own space, 0,0 at its top left.
func drawHoloFace(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, fin holoFinish, c holoCard, yaw, pitch float64) {
	bounds := image.Rect(0, 0, c.w, c.h)
	outline := clip.Outline{Path: holoPath(gtx, th, bounds, holoCorner(th, c.w, 0))}.Op().Push(gtx.Ops)

	// the rim's base metal, then the inner face over it
	paintAll(gtx, fin.metal[0])
	face := bounds.Inset(c.rim)
	inner := clip.Outline{Path: holoPath(gtx, th, face, c.face)}.Op().Push(gtx.Ops)
	if c.fullArt {
		if a.hasCover {
			// cropped to its middle, so stickers and writing at the cover's
			// edges fall outside
			side := max(face.Dx(), face.Dy()) * 6 / 5
			mid := face.Min.Add(face.Size().Div(2))
			blit(gtx, a.cover, image.Rect(mid.X-side/2, mid.Y-side/2, mid.X+side/2, mid.Y+side/2), 1)
		} else {
			paintAll(gtx, mixColor(a.Deep, a.Accent, .35))
		}
		// the words read over the art through shade at its top and foot
		foot := c.sign.Min.Y
		if !c.verse.Empty() {
			foot = c.verse.Min.Y
		}
		head := c.rim + c.pad + c.title.size.Y + c.artist.size.Y
		shade := func(solid, fade image.Rectangle, toward int) {
			paint.FillShape(gtx.Ops, palette.WithAlpha(a.Deep, .93), clip.Rect(solid).Op())
			area := clip.Rect(fade).Push(gtx.Ops)
			paint.LinearGradientOp{Stop1: f32.Pt(0, float32(toward)), Color1: palette.WithAlpha(a.Deep, .93), Stop2: f32.Pt(0, float32(fade.Min.Y+fade.Max.Y-toward)), Color2: palette.WithAlpha(a.Deep, 0)}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			area.Pop()
		}
		shade(image.Rect(face.Min.X, face.Min.Y, face.Max.X, head), image.Rect(face.Min.X, head, face.Max.X, head+c.pad*3), head)
		shade(image.Rect(face.Min.X, foot-c.pad, face.Max.X, face.Max.Y), image.Rect(face.Min.X, foot-c.pad*4, face.Max.X, foot-c.pad), foot-c.pad)
	} else {
		top := colorToOKLCH(a.swatches[min(1, len(a.swatches)-1)])
		top.L = .22
		paint.LinearGradientOp{
			Stop1: f32.Pt(0, 0), Color1: oklchToColor(top),
			Stop2: f32.Pt(0, float32(c.h)), Color2: a.Deep,
		}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
	}
	inner.Pop()

	x := c.rim + c.pad
	place(gtx, c.title, image.Pt(x, c.rim+c.pad))
	place(gtx, c.artist, image.Pt(x, c.rim+c.pad+c.title.size.Y))

	if !c.fullArt {
		// the art window, with a fine foil line round it
		artCorner := holoCorner(th, c.w, c.rim+c.pad)
		art := clip.Outline{Path: holoPath(gtx, th, c.art, artCorner)}.Op().Push(gtx.Ops)
		if a.hasCover {
			blit(gtx, a.cover, c.art, 1)
		} else {
			paintAll(gtx, mixColor(a.Deep, a.Accent, .35))
		}
		art.Pop()
		paint.FillShape(gtx.Ops, palette.WithAlpha(fin.metal[1], .5), clip.Stroke{Path: holoPath(gtx, th, c.art, artCorner), Width: max(1.5, float32(c.w)/420)}.Op())
	}
	drawHoloVerse(gtx, th, f, song, a, c)
	drawCardSignature(gtx, f, song, cardTint(a, .9), c.sign, c.times, c.pad/2, 46)

	// the foil over everything: the metal in the rim, its sheen and
	// glitter in the art, its fine lines on the face; then the glare
	blit(gtx, paint.NewImageOp(holoFoil(c, fin, yaw, pitch, f.seed)), bounds, 1)
	gx := float32(c.w) * float32(.5-yaw*.3)
	gy := float32(c.h) * float32(.32-pitch*.12)
	blit(gtx, cardSpeck, image.Rect(int(gx)-c.w*6/10, int(gy)-c.w*6/10, int(gx)+c.w*6/10, int(gy)+c.w*6/10), float32(.03+.1*fin.shine))
	outline.Pop()
	if fin.line {
		paint.FillShape(gtx.Ops, palette.WithAlpha(fin.fleck, .8), clip.Stroke{Path: holoPath(gtx, th, face, c.face), Width: max(1.5, float32(c.w)/400)}.Op())
	}
	// the rim's own edge catching the light
	paint.FillShape(gtx.Ops, cardInk(float32(.15+.35*fin.shine)), clip.Stroke{Path: holoPath(gtx, th, bounds, holoCorner(th, c.w, 0)), Width: max(1.5, float32(c.w)/360)}.Op())
}

// drawHoloVerse sings the lyric on the card: the line of this moment,
// lit word by word, rising in over the one before just ahead of it.
func drawHoloVerse(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, c holoCard) {
	if c.verse.Empty() || len(song.Lines) == 0 {
		return
	}
	face := th.T.Name.Face
	face.Weight = font.Medium
	sh := th.Theme.Shaper
	cur := shownAt(song.Lines, f.song)
	shown := max(cur, 0)
	area := clip.Rect(c.verse.Inset(-c.pad / 3)).Push(gtx.Ops)
	defer area.Pop()
	in := float32(1)
	if cur >= 0 {
		in = clamp01(float32((f.song + lineLead - song.Lines[cur].Start) / lineLead))
	}
	rise := float32(c.px) * .5
	line := func(i int, alpha float32, dy float32) {
		px := c.px
		s := shapeSung(sh, face, px, c.verse.Dx(), song.Lines[i].Text)
		if len(s.rows) > 2 {
			px = px * 4 / 5
			s = shapeSung(sh, face, px, c.verse.Dx(), song.Lines[i].Text)
		}
		if len(s.rows) > 2 {
			s.rows = s.rows[:2]
		}
		sung := sungRunes(song.Lines[i], f.song+wordLead)
		lit := func(gtx layout.Context) { paintAll(gtx, palette.WithAlpha(cardTint(a, .94), alpha)) }
		origin := f32.Pt(float32(c.verse.Min.X), float32(c.verse.Min.Y)+dy)
		s.draw(gtx, sh, origin, cardInk(.34*alpha), sung, lit, 0, px)
	}
	// the old line leaves before the new one rises in, so the two never
	// stand over each other
	if in < .4 && cur > 0 {
		out := in / .4
		line(cur-1, 1-out, -rise*out)
	}
	if k := clamp01((in - .3) / .7); k > 0 {
		line(shown, k, rise*(1-k))
	}
}

// holoFoil is the card's foil for one moment, worked out at a third of
// its size: the rim's metal shading across the card and banded like
// pressed foil, sliding a little as the card tilts; over the art a sheen
// and glitter that flashes at its own angle; on the face, fine lines.
func holoFoil(c holoCard, fin holoFinish, yaw, pitch, seed float64) *image.RGBA {
	const k = 3
	w, h := c.w/k, c.h/k
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	state := uint32(seed*1e6) | 1
	// the shade-to-shade ramp, mixed in linear light once rather than per
	// pixel: the foil runs for every pixel of every frame
	from, to := linearOf(fin.metal[0]), linearOf(fin.metal[1])
	fleck := linearOf(fin.fleck)
	var ramp [256][3]float64
	for i := range ramp {
		t := float64(i) / 255
		for ch := range 3 {
			ramp[i][ch] = linearToSRGB(from[ch] + (to[ch]-from[ch])*t)
		}
	}
	for ch := range 3 {
		fleck[ch] = linearToSRGB(fleck[ch])
	}
	for y := range h {
		for x := range w {
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			u, v := float64(x)/float64(w), float64(y)/float64(h)
			p := image.Pt(x*k, y*k)
			mix := .5 + .5*math.Sin(2*math.Pi*(u*.5+v*.7+yaw*.12-pitch*.08))
			band := .5 + .5*math.Sin(2*math.Pi*(u*.8-v*.6+yaw*.15)*2)
			tone := ramp[int(mix*255)]
			r, g, b := tone[0], tone[1], tone[2]
			var alpha float64
			switch {
			case !c.inFace(p):
				// brushed metal, a soft catch-light crossing it
				alpha = .92
				lift := fin.shine * pow6(band)
				shade := .78 + .22*band
				r, g, b = r*shade+(1-r*shade)*lift, g*shade+(1-g*shade)*lift, b*shade+(1-b*shade)*lift
			case p.In(c.art):
				streak := pow6(.5 + .5*math.Sin(2*math.Pi*(u*.7+v*.5-yaw*.25)))
				alpha = fin.sheen * streak
				if fin.glitter > 0 && state%fin.glitter == 0 {
					// a fleck, bright only near its own angle
					angle := float64(state>>8%1000) / 1000
					flash := math.Pow(.5+.5*math.Cos(2*math.Pi*(angle+yaw*.5+pitch*.2)), 10)
					alpha = max(alpha, .85*flash)
					r, g, b = fleck[0], fleck[1], fleck[2]
				}
			default:
				if fin.rosette == 0 {
					continue
				}
				// a rosette of fine lines, as on a banknote, coloured only
				// where the light catches it
				dx, dy := float64(p.X-c.w*8/10), float64(p.Y-c.h*7/10)
				ring := math.Hypot(dx, dy)/float64(c.w)*140 + 2.2*math.Sin(math.Atan2(dy, dx)*7)
				line := pow6(.5+.5*math.Cos(ring)) * pow6(.5+.5*math.Cos(ring))
				alpha = line * fin.rosette * (.4 + band)
			}
			at := y*img.Stride + x*4
			img.Pix[at] = uint8(255 * r * alpha)
			img.Pix[at+1] = uint8(255 * g * alpha)
			img.Pix[at+2] = uint8(255 * b * alpha)
			img.Pix[at+3] = uint8(255 * alpha)
		}
	}
	return img
}

func pow6(x float64) float64 {
	x2 := x * x
	return x2 * x2 * x2
}

func mixColor(a, b color.NRGBA, t float32) color.NRGBA { return palette.Mix(a, b, t) }

// drawHoloGlints sets count four-point stars round the case, each flaring
// once a loop at its own moment.
func drawHoloGlints(gtx layout.Context, f cardFrame, a *CardArt, centre f32.Point, w, h, count int) {
	for i := range count {
		fi := float64(i)
		k := math.Mod(f.seed*31+fi*.381966, 1)
		angle := 2 * math.Pi * math.Mod(k*5.3, 1)
		reach := .56 + .1*math.Mod(k*7.1, 1)
		x := float64(centre.X) + math.Cos(angle)*float64(w)*reach
		y := float64(centre.Y) + math.Sin(angle)*float64(h)*reach
		phase := math.Mod(f.t-k+1, 1)
		flare := math.Pow(math.Max(0, math.Sin(math.Pi*phase)), 8)
		if flare < .02 {
			continue
		}
		size := float32(w) * float32(.022+.018*math.Mod(k*3.7, 1)) * float32(.4+.6*flare)
		ink := palette.WithAlpha(mixColor(cardTint(a, .92), cardInk(1), .5), float32(flare)*.85)
		at := f32.Pt(float32(x), float32(y))
		for _, long := range []f32.Point{{X: size, Y: size * .12}, {X: size * .12, Y: size}} {
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(at.Add(f32.Pt(-long.X, 0)))
			p.LineTo(at.Add(f32.Pt(0, -long.Y)))
			p.LineTo(at.Add(f32.Pt(long.X, 0)))
			p.LineTo(at.Add(f32.Pt(0, long.Y)))
			p.Close()
			paint.FillShape(gtx.Ops, ink, clip.Outline{Path: p.End()}.Op())
		}
		blit(gtx, cardSpeck, image.Rect(int(x-float64(size)), int(y-float64(size)), int(x+float64(size)), int(y+float64(size))), float32(flare)*.5)
	}
}

// drawHoloAside fills a wide card's other half with the words, large,
// the lyric sung under them.
func drawHoloAside(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, r image.Rectangle) {
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(r.Dx(), r.Dy())}
	title := record(cell, cardLabel(th, f.ty.title, cardInk(1), 3, text.Start, song.Title))
	artist := record(cell, cardLabel(th, f.ty.artist, cardTint(a, .86), 1, text.Start, song.Artists))
	gap := int(28 * f.ty.scale)
	verse := 0
	px := int(float32(f.ty.artist.Size) * .9)
	if len(song.Lines) > 0 {
		verse = px * 2 * 104 / 100
	}
	total := title.size.Y + artist.size.Y + gap + verse
	y := r.Min.Y + (r.Dy()-total)/2
	place(gtx, title, image.Pt(r.Min.X, y))
	place(gtx, artist, image.Pt(r.Min.X, y+title.size.Y))
	if verse > 0 {
		c := holoCard{verse: image.Rect(r.Min.X, y+title.size.Y+artist.size.Y+gap, r.Max.X, y+total), px: px, pad: gap}
		drawHoloVerse(gtx, th, f, song, a, c)
	}
}

// clock is seconds as m:ss.
func clock(seconds float64) string {
	s := max(int(seconds), 0)
	sec := s % 60
	pad := ""
	if sec < 10 {
		pad = "0"
	}
	return strconv.Itoa(s/60) + ":" + pad + strconv.Itoa(sec)
}
