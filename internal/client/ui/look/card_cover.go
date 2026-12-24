package look

import (
	"image"
	"math"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// cardMelt fades the cover out over its lower part, or its right one, so it
// lies edge to edge on a card and melts into whatever is behind it.
func cardMelt(src *image.NRGBA, right bool) *image.NRGBA {
	out := image.NewNRGBA(src.Rect)
	copy(out.Pix, src.Pix)
	w, h := src.Rect.Dx(), src.Rect.Dy()
	for y := range h {
		for x := range w {
			at := float64(y) / float64(h)
			if right {
				at = float64(x) / float64(w)
			}
			out.Pix[y*out.Stride+x*4+3] = uint8(255 * (1 - smoothstep(.5, .99, at)))
		}
	}
	return out
}

// The Cover look: the cover as large as the card is wide, breathing with
// the music, the song's name set over where it melts away.
func drawCardCover(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt) {
	ty := f.ty
	wide := f.size.X > f.size.Y
	side := min(f.size.X, f.size.Y)
	swell := 1.03 - .03*math.Cos(2*math.Pi*f.t) + .012*cardLevel(f, 0)
	reach := int(float64(side) * swell)
	art := image.Rect((side-reach)/2, (side-reach)/2, (side+reach)/2, (side+reach)/2)
	if a.hasCover {
		blit(gtx, a.melt[btoi(wide)], art, 1)
	}
	words := f.safe
	if wide {
		words.Min.X = side*88/100 + int(20*ty.scale)
	}
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(words.Dx(), f.size.Y)}
	title := record(cell, cardLabel(th, ty.title, cardInk(1), 2, text.Start, song.Title))
	artist := record(cell, cardLabel(th, ty.artist, cardTint(a, .86), 1, text.Start, song.Artists))
	times := cardClocks(gtx, th, f, song, ty.site)
	gap, sign := int(30*ty.scale), int(56*ty.scale)
	verse, px := 0, int(float32(ty.artist.Size)*1.05)
	if len(song.Lines) > 0 {
		verse = px*2*104/100 + gap
	}
	brand := record(gtx, cardBrand(th, f, words.Dx()))
	total := title.size.Y + artist.size.Y + gap + verse + sign + gap + brand.size.Y
	y := words.Max.Y - total
	if wide {
		y = words.Min.Y + (words.Dy()-total)/2
	} else {
		cardScrim(gtx, f, a, y-int(260*ty.scale), y+title.size.Y+artist.size.Y, .62)
	}
	place(gtx, title, image.Pt(words.Min.X, y))
	y += title.size.Y
	place(gtx, artist, image.Pt(words.Min.X, y))
	y += artist.size.Y + gap
	if verse > 0 {
		c := holoCard{verse: image.Rect(words.Min.X, y, words.Max.X, y+verse-gap), px: px, pad: gap}
		drawHoloVerse(gtx, th, f, song, a, c)
		y += verse
	}
	drawCardSignature(gtx, f, song, cardTint(a, .9), image.Rect(words.Min.X, y, words.Max.X, y+sign), times, gap*2/3, 56)
	place(gtx, brand, image.Pt(words.Min.X, y+sign+gap))
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// The Sticker look: a small frosted label with the cover, the song and its
// sound, floating over the ground, and the line sung under it.
func drawCardSticker(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt) {
	ty := f.ty
	col := f.safe
	middle := f32.Pt(float32(f.size.X)/2, float32(col.Min.Y+col.Max.Y)/2)
	// the cover itself, large and soft behind the label, so the ground is
	// this song's and not only its colours
	shed(gtx, a.glow, image.Rect(int(middle.X)-f.size.X*7/10, int(middle.Y)-f.size.X*7/10, int(middle.X)+f.size.X*7/10, int(middle.Y)+f.size.X*7/10), .85)
	drawCardMotes(gtx, f, 10, .25)

	tile, pad := int(210*ty.scale), int(26*ty.scale)
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(col.Dx()-tile-4*pad, f.size.Y)}
	name, by := ty.title, ty.artist
	name.Size, name.Line = name.Size*.58, name.Line*.62
	title := record(cell, cardLabel(th, name, cardInk(1), 2, text.Start, song.Title))
	artist := record(cell, cardLabel(th, by, cardInk(.74), 1, text.Start, song.Artists))
	words := image.Pt(max(title.size.X, artist.size.X), title.size.Y+artist.size.Y)
	size := image.Pt(tile+words.X+4*pad, max(tile, words.Y)+2*pad)

	turn := 2 * math.Pi * f.t
	at := middle.Add(f32.Pt(0, float32(12*float64(ty.scale)*math.Sin(turn))))
	lean := float32(-.035 + .012*math.Sin(turn+1))
	grow := float32(1 + .012*cardLevel(f, 0))
	stack := op.Affine(f32.AffineId().Offset(at.Sub(layout.FPt(size).Mul(.5))).Scale(at, f32.Pt(grow, grow)).Rotate(at, lean)).Push(gtx.Ops)
	label := image.Rectangle{Max: size}
	corner := holoCorner(th, size.Y*3, 0)
	shed(gtx, cardShadow, label.Add(image.Pt(0, pad)).Inset(-size.Y/4), .55)
	glass := holoPath(gtx, th, label, corner)
	paint.FillShape(gtx.Ops, mixColor(a.Deep, cardInk(1), .3), clip.Outline{Path: glass}.Op())
	litStroke(gtx, holoPath(gtx, th, label, corner), size, max(2, 3*ty.scale), cardInk(.7))
	cover := image.Rect(pad, (size.Y-tile)/2, pad+tile, (size.Y+tile)/2)
	shape := clip.Outline{Path: holoPath(gtx, th, cover, max(corner-pad, corner/3))}.Op().Push(gtx.Ops)
	if a.hasCover {
		blit(gtx, a.cover, cover, 1)
	} else {
		paintAll(gtx, mixColor(a.Deep, a.Accent, .5))
	}
	bars := int(58 * ty.scale)
	shade := image.Rect(cover.Max.X-bars*2, cover.Max.Y-bars*2, cover.Max.X+bars, cover.Max.Y+bars)
	shed(gtx, cardShadow, shade, .7)
	cardBars(gtx, f, cardInk(1), image.Pt(cover.Max.X-bars*14/10-pad/2, cover.Max.Y-bars-pad*6/10), bars)
	shape.Pop()
	x, y := cover.Max.X+pad, (size.Y-words.Y)/2
	place(gtx, title, image.Pt(x, y))
	place(gtx, artist, image.Pt(x, y+title.size.Y))
	stack.Pop()

	brand := record(gtx, cardBrand(th, f, col.Dx()))
	place(gtx, brand, image.Pt(col.Min.X, col.Max.Y-brand.size.Y))
	if len(song.Lines) == 0 {
		return
	}
	drawCentredVerse(gtx, th, f, song, a, image.Rect(col.Min.X, int(middle.Y)+size.Y/2+int(70*ty.scale), col.Max.X, col.Max.Y-brand.size.Y-pad))
}

// drawCentredVerse sings the line of this moment, centred at the top of box.
func drawCentredVerse(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, box image.Rectangle) {
	cur := shownAt(song.Lines, f.song)
	if cur < 0 || box.Dy() <= 0 {
		return
	}
	face := th.T.Name.Face
	face.Weight = font.Bold
	sh := th.Theme.Shaper
	line := song.Lines[cur]
	px := int(58 * f.ty.scale)
	s := shapeSung(sh, face, px, box.Dx(), line.Text)
	for (s.height > box.Dy() || len(s.rows) > 3) && px > 16 {
		px = px * 9 / 10
		s = shapeSung(sh, face, px, box.Dx(), line.Text)
	}
	for i := range s.rows {
		s.rows[i].at.X += (float32(box.Dx()) - s.rows[i].ends[len(s.rows[i].ends)-1]) / 2
	}
	in := clamp01(float32((f.song + lineLead - line.Start) / lineLead))
	origin := f32.Pt(float32(box.Min.X), float32(box.Min.Y)+float32(px)*.5*(1-in))
	s.draw(gtx, sh, origin, cardInk(.34*in), sungRunes(line, f.song+wordLead), func(gtx layout.Context) { paintAll(gtx, palette.WithAlpha(cardTint(a, .95), in)) }, 0, px)
}
