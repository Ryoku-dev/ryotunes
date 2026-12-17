package look

import (
	"image"
	"image/color"
	"math"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"
)

// The Lyrics look: the words as large as they fit, their letters cut from
// the cover itself, lifted bright, with the art drifting inside them. They
// light in the order sung: ghosts at first, then the cover wipes in glyph
// by glyph, holds, and fades back for the next turn.

// lyricWords is what the card quotes: the lyric from the line playing, as
// many lines as stay a quote, or the title when there is none.
func lyricWords(song CardSong) string {
	var lines []string
	runes := 0
	for _, line := range song.Lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(lines) > 0 && (runes+len([]rune(line)) > 84 || len(lines) == 3) {
			break
		}
		lines = append(lines, line)
		runes += len([]rune(line))
	}
	if len(lines) == 0 {
		return song.Title
	}
	return strings.Join(lines, "\n")
}

func drawCardLyrics(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt) {
	ty := f.ty
	col := f.safe
	// the cover fills the card faintly over its liquid, drifting on a
	// circle once a loop; the letters show the same picture lit, in place
	side := float64(max(f.size.X, f.size.Y)) * 1.1
	turn := 2 * math.Pi * f.t
	cx := float64(f.size.X)/2 + side*.025*math.Cos(turn)
	cy := float64(f.size.Y)/2 + side*.025*math.Sin(turn)
	art := image.Rect(int(cx-side/2), int(cy-side/2), int(cx+side/2), int(cy+side/2))
	if a.hasCover {
		blit(gtx, a.cover, art, .16)
	}
	drawCardMotes(gtx, f, 22, .3)

	brand := record(gtx, cardBrand(th, f, col.Dx()))
	bars := int(44 * ty.scale)
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(col.Dx()-bars*2, f.size.Y)}
	head := ty.artist
	head.Face.Weight = font.Bold
	title := record(cell, cardLabel(th, head, cardInk(1), 2, text.Start, song.Title))
	artist := record(cell, cardLabel(th, ty.artist, cardTint(a, .84), 1, text.Start, song.Artists))
	footTop := col.Max.Y - title.size.Y - artist.size.Y

	cardScrim(gtx, f, a, footTop-int(320*ty.scale), col.Max.Y, .75)
	box := image.Rect(col.Min.X, col.Min.Y+brand.size.Y+int(80*ty.scale), col.Max.X, footTop-int(90*ty.scale))
	drawLitWords(gtx, th, f, a, lyricWords(song), box, art)

	place(gtx, title, image.Pt(col.Min.X, footTop))
	place(gtx, artist, image.Pt(col.Min.X, footTop+title.size.Y))
	cardBars(gtx, f, cardTint(a, .8), image.Pt(col.Max.X-bars*7/5, col.Max.Y-bars-artist.size.Y/4), bars)
	place(gtx, brand, col.Min)
}

// cardGlyphLine is one shaped line: its glyphs, where its pen starts, and
// the right edge of each glyph from there.
type cardGlyphLine struct {
	glyphs []text.Glyph
	at     f32.Point
	ends   []float32
}

// shapeCardLines shapes words at px a line, wrapped to width, and says
// how tall they stand.
func shapeCardLines(sh *text.Shaper, face font.Font, px, width int, words string) ([]cardGlyphLine, int) {
	sh.LayoutString(text.Parameters{
		Font: face, PxPerEm: fixed.I(px), MaxWidth: width,
		LineHeight: fixed.I(px * 102 / 100), LineHeightScale: 1,
	}, words)
	var lines []cardGlyphLine
	var cur []text.Glyph
	bottom := 0
	finish := func() {
		if len(cur) == 0 {
			return
		}
		line := cardGlyphLine{glyphs: cur, at: f32.Pt(float32(cur[0].X)/64, float32(cur[0].Y))}
		for _, g := range cur {
			line.ends = append(line.ends, float32(g.X+g.Advance)/64-line.at.X)
		}
		lines = append(lines, line)
		cur = nil
	}
	for {
		g, ok := sh.NextGlyph()
		if !ok {
			break
		}
		cur = append(cur, g)
		bottom = max(bottom, int(g.Y)+g.Descent.Ceil())
		if g.Flags&text.FlagLineBreak != 0 {
			finish()
		}
	}
	finish()
	return lines, bottom
}

// drawLitWords sets words as large as box allows and lights them: ghost
// letters, then the lit cover wiping through them in the order sung.
func drawLitWords(gtx layout.Context, th *Theme, f cardFrame, a *CardArt, words string, box, art image.Rectangle) {
	face := th.T.Name.Face
	face.Weight = font.Bold
	sh := th.Theme.Shaper
	var lines []cardGlyphLine
	height := 0
	for px := int(156 * f.ty.scale); ; px -= 4 {
		lines, height = shapeCardLines(sh, face, px, box.Dx(), words)
		if height <= box.Dy() || px <= int(48*f.ty.scale) {
			break
		}
	}
	origin := f32.Pt(float32(box.Min.X), float32(box.Min.Y+(box.Dy()-height)*2/5))
	// a pool of shade behind the words, so the lit letters stand off the
	// faint picture around them; round and soft, as a square one drew a
	// box on bright covers
	shade := image.Rect(box.Min.X, int(origin.Y), box.Max.X, int(origin.Y)+height)
	blit(gtx, cardPool, image.Rect(shade.Min.X-shade.Dx()*6/10, shade.Min.Y-shade.Dy()*8/10, shade.Max.X+shade.Dx()*6/10, shade.Max.Y+shade.Dy()*8/10), .8)
	glyphs := 0
	for _, line := range lines {
		glyphs += len(line.glyphs)
	}

	seconds := f.t * CardLoop.Seconds()
	sung := float32(clamp01(float32((seconds-.35)/3.75))) * float32(glyphs)
	litAlpha := 1 - clamp01(float32((seconds-5.2)/.7))
	done := 0
	for _, line := range lines {
		stack := op.Affine(f32.AffineId().Offset(origin.Add(line.at))).Push(gtx.Ops)
		outline := clip.Outline{Path: sh.Shape(line.glyphs)}.Op().Push(gtx.Ops)
		paint.ColorOp{Color: cardInk(.11)}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		if lit := sung - float32(done); lit > 0 && litAlpha > 0 {
			edge := line.ends[len(line.ends)-1]
			if whole := int(lit); whole < len(line.ends) {
				from := float32(0)
				if whole > 0 {
					from = line.ends[whole-1]
				}
				edge = from + (line.ends[whole]-from)*(lit-float32(whole))
			}
			wipe := clip.Rect(image.Rect(-int(f.ty.title.Size), -int(f.size.Y), int(edge), int(f.size.Y))).Push(gtx.Ops)
			back := op.Offset(image.Pt(-int(origin.X+line.at.X), -int(origin.Y+line.at.Y))).Push(gtx.Ops)
			if a.hasCover {
				blit(gtx, a.lit, art, litAlpha)
			} else {
				paint.Fill(gtx.Ops, cardInk(litAlpha))
			}
			back.Pop()
			wipe.Pop()
			// the wipe's front is a head of light running through the letters
			if lit < float32(len(line.glyphs)) {
				head := float32(f.ty.title.Size) * 1.6
				for i, side := range [2]float32{-head, head * .3} {
					from, to := cardInk(0), cardInk(.6*litAlpha)
					if i == 1 {
						from, to = to, from
					}
					x0, x1 := edge+min(side, 0), edge+max(side, 0)
					band := clip.Rect(image.Rect(int(x0), -int(f.size.Y), int(x1)+1, int(f.size.Y))).Push(gtx.Ops)
					paint.LinearGradientOp{Stop1: f32.Pt(x0, 0), Color1: from, Stop2: f32.Pt(x1, 0), Color2: to}.Add(gtx.Ops)
					paint.PaintOp{}.Add(gtx.Ops)
					band.Pop()
				}
			}
		}
		outline.Pop()
		stack.Pop()
		done += len(line.glyphs)
	}
}

// cardPool is a round soft shade.
var cardPool = paint.NewImageOp(softDot(color.NRGBA{A: 0xff}, 64))
