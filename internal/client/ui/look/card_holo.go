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

// The Holo look: the song as a collectible foil card floating in the
// cover's light. The card turns a little in the hand once a loop, and the
// turn moves everything a foil does: the rainbow in its rim slides, the
// glitter in the art flashes, a glare crosses it. Its corners are the
// desktop style's own, cut in Lithic and rounded in the others.

// holoCard is one card's measured parts, in its own pixels.
type holoCard struct {
	w, h, rim, pad int
	art            image.Rectangle
	title, artist  cardBlock
	flavour        cardBlock
	number         cardBlock
	sign           image.Rectangle
	foot           int
	times          [2]cardBlock
	brand          cardBlock
	// engraved cuts the corners, else they are round; face is the inner
	// face's corner
	engraved bool
	face     int
}

func holoStyle(face font.Font, weight font.Weight, px float32) libtheme.TextStyle {
	face.Weight = weight
	return libtheme.TextStyle{Face: face, Size: unit.Sp(px), Line: unit.Sp(px * 1.16)}
}

// measureHolo lays a card w wide out top to bottom and says how tall it is.
func measureHolo(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, w int) holoCard {
	c := holoCard{w: w, rim: w * 3 / 100, pad: w * 55 / 1000, engraved: th.Engraved()}
	c.face = holoCorner(th, w, c.rim)
	px := float32(w)
	sans, mono := th.T.Name.Face, th.T.Mono.Face
	inner := w - 2*(c.rim+c.pad)
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(inner, 4*w)}

	number := "No. " + strconv.Itoa(1000+int(f.seed*8999))
	c.number = record(cell, cardLabel(th, holoStyle(mono, font.Normal, px*.03), cardInk(.55), 1, text.Start, number))
	head := cell
	head.Constraints.Max.X = inner - c.number.size.X - c.pad/2
	c.title = record(head, cardLabel(th, holoStyle(sans, font.Bold, px*.074), cardInk(1), 2, text.Start, song.Title))
	c.artist = record(head, cardLabel(th, holoStyle(sans, font.Medium, px*.044), cardTint(a, .84), 1, text.Start, song.Artists))

	y := c.rim + c.pad + c.title.size.Y + c.artist.size.Y + c.pad*6/10
	c.art = image.Rect(c.rim+c.pad, y, w-c.rim-c.pad, y+inner)
	y = c.art.Max.Y + c.pad*7/10
	if len(song.Lines) > 0 {
		c.flavour = record(cell, cardLabel(th, holoStyle(sans, font.Normal, px*.04), cardTint(a, .8), 2, text.Start, song.Lines[0]))
		y += c.flavour.size.Y + c.pad*6/10
	}
	if song.Duration > 0 {
		times := holoStyle(mono, font.Normal, px*.028)
		c.times[0] = record(cell, cardLabel(th, times, cardInk(.62), 1, text.Start, clock(song.Position+f.at.Seconds())))
		c.times[1] = record(cell, cardLabel(th, times, cardInk(.62), 1, text.Start, clock(song.Duration)))
	}
	c.sign = image.Rect(c.art.Min.X, y, c.art.Max.X, y+w*7/100)
	y = c.sign.Max.Y + c.pad*8/10
	c.foot = y
	brandFrame := f
	brandFrame.ty = newCardType(th, px/1000*1.05)
	c.brand = record(gtx, cardBrand(th, brandFrame, inner))
	c.h = y + c.pad*5/10 + c.brand.size.Y + c.pad + c.rim
	return c
}

func drawCardHolo(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt) {
	wide := f.size.X > f.size.Y
	// the card may reach past the side margins, which only keep text from
	// an app's own buttons; top and bottom stay safe
	room := image.Rect(f.size.X*7/100, f.safe.Min.Y, f.size.X*93/100, f.safe.Max.Y)
	if wide {
		room = image.Rect(f.safe.Min.X, f.safe.Min.Y, f.size.X/2, f.safe.Max.Y)
	}
	w := room.Dx()
	c := measureHolo(gtx, th, f, song, a, w)
	if most := room.Dy() - int(30*f.ty.scale); c.h > most {
		c = measureHolo(gtx, th, f, song, a, w*most/c.h)
	}
	centre := f32.Pt(float32(room.Min.X+room.Max.X)/2, float32(room.Min.Y+room.Max.Y)/2)

	// the turn: a slow sway left and right once a loop, a nod and a bob,
	// small enough to read as a card held in the hand
	turn := 2 * math.Pi * f.t
	yaw := math.Sin(turn)
	pitch := math.Sin(turn + 1.3)
	bob := float32(7*f.ty.scale) * float32(math.Sin(turn+.6))
	centre.Y += bob

	// the cover's light behind it, leaning away from the turn
	aura := image.Rect(int(centre.X)-c.w, int(centre.Y)-c.h*8/10, int(centre.X)+c.w, int(centre.Y)+c.h*8/10)
	blit(gtx, a.glow, aura.Add(image.Pt(int(-yaw*float64(c.w)*.06), 0)), .95)
	drawCardMotes(gtx, f, 18, .35)
	drawHoloGlints(gtx, f, a, centre, c)

	// a soft shadow on the ground, sliding against the turn
	shadow := image.Rect(-c.w/2, -c.h/2, c.w/2, c.h/2).Add(image.Pt(int(centre.X-float32(yaw)*float32(c.w)*.05), int(centre.Y+float32(c.h)*.05-bob/2)))
	blit(gtx, cardShadow, shadow.Inset(-c.w/5), .85)

	stack := op.Affine(f32.AffineId().
		Offset(centre.Sub(f32.Pt(float32(c.w)/2, float32(c.h)/2))).
		Scale(centre, f32.Pt(1-.035*float32(math.Abs(yaw)), 1)).
		Shear(centre, 0, float32(yaw)*.01).
		Rotate(centre, float32(pitch)*.018)).Push(gtx.Ops)
	drawHoloFace(gtx, th, f, song, a, c, yaw, pitch)
	stack.Pop()

	if wide {
		drawHoloAside(gtx, th, f, song, a, image.Rect(f.size.X/2+int(40*f.ty.scale), f.safe.Min.Y, f.safe.Max.X, f.safe.Max.Y))
	}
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
func drawHoloFace(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, c holoCard, yaw, pitch float64) {
	bounds := image.Rect(0, 0, c.w, c.h)
	outline := clip.Outline{Path: holoPath(gtx, th, bounds, holoCorner(th, c.w, 0))}.Op().Push(gtx.Ops)

	// the rim's base metal, then the inner face over it
	paint.Fill(gtx.Ops, mixColor(a.Deep, cardInk(1), .55))
	face := bounds.Inset(c.rim)
	inner := clip.Outline{Path: holoPath(gtx, th, face, c.face)}.Op().Push(gtx.Ops)
	top := colorToOKLCH(a.swatches[min(1, len(a.swatches)-1)])
	top.L = .22
	paint.LinearGradientOp{
		Stop1: f32.Pt(0, 0), Color1: oklchToColor(top),
		Stop2: f32.Pt(0, float32(c.h)), Color2: a.Deep,
	}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	inner.Pop()

	x := c.rim + c.pad
	place(gtx, c.title, image.Pt(x, c.rim+c.pad))
	place(gtx, c.number, image.Pt(c.w-c.rim-c.pad-c.number.size.X, c.rim+c.pad+c.number.size.Y/3))
	place(gtx, c.artist, image.Pt(x, c.rim+c.pad+c.title.size.Y))

	// the art window, a little inset, with a fine foil line round it
	art := clip.Outline{Path: holoPath(gtx, th, c.art, holoCorner(th, c.w, c.rim+c.pad))}.Op().Push(gtx.Ops)
	if a.hasCover {
		blit(gtx, a.cover, c.art, 1)
	} else {
		paint.Fill(gtx.Ops, mixColor(a.Deep, a.Accent, .35))
	}
	art.Pop()
	paint.FillShape(gtx.Ops, cardInk(.35), clip.Stroke{Path: holoPath(gtx, th, c.art, holoCorner(th, c.w, c.rim+c.pad)), Width: max(1.5, float32(c.w)/420)}.Op())

	y := c.art.Max.Y + c.pad*7/10
	if c.flavour.size.Y > 0 {
		place(gtx, c.flavour, image.Pt(x, y))
	}
	drawHoloSignature(gtx, f, song, a, c)

	rule := image.Rect(x, c.foot, c.w-x, c.foot+max(1, c.w/600))
	paint.FillShape(gtx.Ops, cardInk(.12), clip.Rect(rule).Op())
	place(gtx, c.brand, image.Pt(x, c.foot+c.pad*5/10))

	// the foil over everything: solid in the rim, glitter in the art, a
	// faint shimmer on the face; then the glare
	metal := colorToOKLCH(a.Accent)
	metal.L, metal.C = .74, min(metal.C, .1)
	blit(gtx, paint.NewImageOp(holoFoil(c, yaw, pitch, f.seed, linearOf(oklchToColor(metal)), linearOf(palette.Signature(true).Gold))), bounds, 1)
	gx := float32(c.w) * float32(.5-yaw*.3)
	gy := float32(c.h) * float32(.32-pitch*.12)
	glare := image.Rect(int(gx)-c.w*6/10, int(gy)-c.w*6/10, int(gx)+c.w*6/10, int(gy)+c.w*6/10)
	blit(gtx, cardSpeck, glare, .18)
	streak := op.Affine(f32.AffineId().Rotate(f32.Pt(0, 0), -.5).Offset(f32.Pt(float32(c.w)*float32(.2-yaw*.45), -float32(c.h)*.1))).Push(gtx.Ops)
	blit(gtx, cardStreak, image.Rect(0, 0, c.w/3, c.h*2), .22)
	streak.Pop()
	outline.Pop()
	// the rim's own edge catching the light
	paint.FillShape(gtx.Ops, cardInk(.4), clip.Stroke{Path: holoPath(gtx, th, bounds, holoCorner(th, c.w, 0)), Width: max(1.5, float32(c.w)/360)}.Op())
}

// drawHoloSignature draws the song's signature: bars of a shape only this
// song has, moving with its music, lows in the middle and highs at the
// ends, lit up to where it is playing, with its times.
func drawHoloSignature(gtx layout.Context, f cardFrame, song CardSong, a *CardArt, c holoCard) {
	r := c.sign
	lead := 0
	if song.Duration > 0 {
		place(gtx, c.times[0], image.Pt(r.Min.X, r.Min.Y+(r.Dy()-c.times[0].size.Y)/2))
		place(gtx, c.times[1], image.Pt(r.Max.X-c.times[1].size.X, r.Min.Y+(r.Dy()-c.times[1].size.Y)/2))
		lead = c.times[0].size.X + c.pad/2
		r.Max.X -= c.times[1].size.X + c.pad/2
	}
	r.Min.X += lead
	played := .38
	if song.Duration > 0 {
		played = min(max((song.Position+f.at.Seconds())/song.Duration, 0), 1)
	}
	n := 46
	pitch := float64(r.Dx()) / float64(n)
	bar := max(int(pitch*.55), 2)
	lit := cardTint(a, .9)
	for i := range n {
		fi := float64(i)
		shape := math.Abs(math.Sin(fi*1.7+f.seed*50) * math.Sin(fi*.43+f.seed*13))
		at := fi / float64(n)
		music := cardLevel(f, math.Abs(2*at-1))
		level := .1 + .9*music*(.55+.45*shape)
		ink := palette.WithAlpha(lit, .3)
		if at <= played {
			ink = lit
		}
		h := int(level * float64(r.Dy()))
		x := r.Min.X + int(pitch*fi)
		mid := (r.Min.Y + r.Max.Y) / 2
		rect := image.Rect(x, mid-h/2, x+bar, mid+h/2)
		paint.FillShape(gtx.Ops, ink, clip.UniformRRect(rect, bar/2).Op(gtx.Ops))
	}
	head := r.Min.X + int(played*float64(r.Dx()))
	dot := r.Dy() / 5
	blit(gtx, cardSpeck, image.Rect(head-dot*3, (r.Min.Y+r.Max.Y)/2-dot*3, head+dot*3, (r.Min.Y+r.Max.Y)/2+dot*3), .8)
}

// holoFoil is the card's foil for one moment, worked out at a third of
// its size: a rainbow that slides as the card turns, banded like pressed
// foil, solid in the rim; in the art, glitter that flashes at its own
// angle; on the face, a shimmer.
func holoFoil(c holoCard, yaw, pitch, seed float64, tint, gold [3]float64) *image.RGBA {
	const k = 3
	w, h := c.w/k, c.h/k
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	state := uint32(seed*1e6) | 1
	// the tint-to-gold ramp, mixed in linear light once rather than per
	// pixel: the foil runs for every pixel of every frame
	var ramp [256][3]float64
	for i := range ramp {
		t := float64(i) / 255
		for ch := range 3 {
			ramp[i][ch] = linearToSRGB(tint[ch] + (gold[ch]-tint[ch])*t)
		}
	}
	for y := range h {
		for x := range w {
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			u, v := float64(x)/float64(w), float64(y)/float64(h)
			p := image.Pt(x*k, y*k)
			// the metal shades from the cover's tint to Ryoku gold across
			// the card, the shade sliding a little as it turns
			mix := .5 + .5*math.Sin(2*math.Pi*(u*.5+v*.7+yaw*.18-pitch*.1))
			band := .5 + .5*math.Sin(2*math.Pi*(u*.8-v*.6+yaw*.22)*2)
			tone := ramp[int(mix*255)]
			r, g, b := tone[0], tone[1], tone[2]
			var alpha float64
			switch {
			case !c.inFace(p):
				// brushed metal, a soft catch-light crossing it
				alpha = .9
				lift := .35 * pow6(band)
				shade := .72 + .28*band
				r, g, b = r*shade+(1-r*shade)*lift, g*shade+(1-g*shade)*lift, b*shade+(1-b*shade)*lift
			case p.In(c.art):
				// a faint wash of the metal over the art, sliding with the turn
				streak := pow6(.5 + .5*math.Sin(2*math.Pi*(u*.7+v*.5-yaw*.3)))
				alpha = .09 * streak
				if state%400 == 0 {
					// a fleck of glitter, bright only near its own angle
					angle := float64(state>>8%1000) / 1000
					flash := math.Pow(.5+.5*math.Cos(2*math.Pi*(angle+yaw*.35+pitch*.15)), 10)
					alpha = max(alpha, .8*flash)
					r, g, b = r+(1-r)*.75, g+(1-g)*.75, b+(1-b)*.75
				}
			default:
				// a rosette of fine lines over the face, as on a banknote,
				// only coloured where the light catches it
				dx, dy := float64(p.X-c.w*8/10), float64(p.Y-c.h*7/10)
				ring := math.Hypot(dx, dy)/float64(c.w)*140 + 2.2*math.Sin(math.Atan2(dy, dx)*7)
				line := pow6(.5+.5*math.Cos(ring)) * pow6(.5+.5*math.Cos(ring))
				alpha = line * (.025 + .07*band)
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

// drawHoloGlints sets four-point stars round the card, each flaring once
// a loop at its own moment.
func drawHoloGlints(gtx layout.Context, f cardFrame, a *CardArt, centre f32.Point, c holoCard) {
	for i := range 9 {
		fi := float64(i)
		h := math.Mod(f.seed*31+fi*.381966, 1)
		angle := 2 * math.Pi * math.Mod(h*5.3, 1)
		reach := .58 + .22*math.Mod(h*7.1, 1)
		x := float64(centre.X) + math.Cos(angle)*float64(c.w)*reach*1.05
		y := float64(centre.Y) + math.Sin(angle)*float64(c.h)*reach*.75
		phase := math.Mod(f.t-h+1, 1)
		flare := math.Pow(math.Max(0, math.Sin(math.Pi*phase)), 6)
		if flare < .02 {
			continue
		}
		size := float32(c.w) * float32(.03+.025*math.Mod(h*3.7, 1)) * float32(.4+.6*flare)
		ink := palette.WithAlpha(mixColor(cardTint(a, .92), cardInk(1), .5), float32(flare))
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
		blit(gtx, cardSpeck, image.Rect(int(x-float64(size)), int(y-float64(size)), int(x+float64(size)), int(y+float64(size))), float32(flare)*.6)
	}
}

// drawHoloAside fills a wide card's other half with the words, large.
func drawHoloAside(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, r image.Rectangle) {
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(r.Dx(), r.Dy())}
	title := record(cell, cardLabel(th, f.ty.title, cardInk(1), 3, text.Start, song.Title))
	artist := record(cell, cardLabel(th, f.ty.artist, cardTint(a, .86), 1, text.Start, song.Artists))
	var lyric cardBlock
	if len(song.Lines) > 0 {
		lyric = record(cell, cardLabel(th, holoStyle(th.T.Name.Face, font.Normal, float32(f.ty.artist.Size)*.9), cardInk(.7), 3, text.Start, song.Lines[0]))
	}
	gap := int(28 * f.ty.scale)
	total := title.size.Y + artist.size.Y + gap + lyric.size.Y
	y := r.Min.Y + (r.Dy()-total)/2
	place(gtx, title, image.Pt(r.Min.X, y))
	place(gtx, artist, image.Pt(r.Min.X, y+title.size.Y))
	place(gtx, lyric, image.Pt(r.Min.X, y+title.size.Y+artist.size.Y+gap))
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
