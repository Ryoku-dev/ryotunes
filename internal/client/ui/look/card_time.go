package look

import (
	"image"
	"image/color"
	"strings"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"golang.org/x/image/math/fixed"
)

// A card sings its lyric in time with the song: each line lights word by
// word as it is sung, from the lyric's own word times when it has them,
// else spread over the line by length.

// cardTimes gives every line an end: its own when it has one, else when
// the next starts, but never longer than it takes to sing it, so a line
// before a long break does not crawl through the break.
func cardTimes(lines []CardLine) []CardLine {
	out := make([]CardLine, 0, len(lines))
	for i, line := range lines {
		if strings.TrimSpace(line.Text) == "" {
			continue
		}
		most := line.Start + min(max(float64(utf8.RuneCountInString(line.Text))*.07+.6, 1.5), 6)
		if line.End <= line.Start {
			line.End = most
			if i+1 < len(lines) && lines[i+1].Start > line.Start {
				line.End = min(lines[i+1].Start-.05, most)
			}
		}
		// one "word" is the whole line with no length, as some lyrics
		// time only lines; a word with no end runs to the next
		if len(line.Words) < 2 {
			line.Words = nil
		} else {
			line.Words = append([]CardWord(nil), line.Words...)
			for j := range line.Words {
				if line.Words[j].End <= line.Words[j].Start {
					line.Words[j].End = line.End
					if j+1 < len(line.Words) {
						line.Words[j].End = max(line.Words[j+1].Start, line.Words[j].Start)
					}
				}
			}
		}
		out = append(out, line)
	}
	return out
}

// lineAt is the line sung at second s of the song: the last to have
// started, or -1 before the first.
func lineAt(lines []CardLine, s float64) int {
	at := -1
	for i, line := range lines {
		if line.Start > s {
			break
		}
		at = i
	}
	return at
}

// A line moves into place lineLead before it is sung, so it stands still
// when the voice reaches it; a word lights wordLead ahead of its sound.
// A line still arriving or a word lit late reads as out of sync.
const lineLead, wordLead = .5, .08

// shownAt is the line a card holds at second s: the one about to be sung.
func shownAt(lines []CardLine, s float64) int { return lineAt(lines, s+lineLead) }

// sungRunes is how far into the line's text, in runes, the singing is at
// second s: through each word over its own time, the spaces between
// counted with the word before.
func sungRunes(line CardLine, s float64) float64 {
	total := float64(utf8.RuneCountInString(line.Text))
	if s >= line.End {
		return total
	}
	if s <= line.Start {
		return 0
	}
	words := line.Words
	spans := wordSpans(line.Text, words)
	if spans == nil {
		words, spans = spreadWords(line)
	}
	sung := 0.0
	for i, w := range words {
		if s < w.Start {
			break
		}
		from, to := float64(spans[i][0]), float64(spans[i][1])
		k := 1.0
		if w.End > w.Start {
			k = min((s-w.Start)/(w.End-w.Start), 1)
		}
		sung = from + (to-from)*k
	}
	return sung
}

// wordSpans finds each word in text, in order, as rune ranges; nil when a
// word is missing, so the line is spread by length instead.
func wordSpans(text string, words []CardWord) [][2]int {
	if len(words) == 0 {
		return nil
	}
	spans := make([][2]int, len(words))
	cursor := 0
	for i, w := range words {
		word := strings.TrimSpace(w.Text)
		at := strings.Index(text[cursor:], word)
		if word == "" || at < 0 {
			return nil
		}
		from := utf8.RuneCountInString(text[:cursor+at])
		cursor += at + len(word)
		spans[i] = [2]int{from, utf8.RuneCountInString(text[:cursor])}
	}
	return spans
}

// spreadWords times a line's words by their length over the line.
func spreadWords(line CardLine) ([]CardWord, [][2]int) {
	total := float64(max(utf8.RuneCountInString(line.Text), 1))
	span := line.End - line.Start
	var words []CardWord
	var spans [][2]int
	runes := 0
	for _, r := range strings.SplitAfter(line.Text, " ") {
		n := utf8.RuneCountInString(r)
		if n == 0 {
			continue
		}
		words = append(words, CardWord{Text: r, Start: line.Start + span*float64(runes)/total, End: line.Start + span*float64(runes+n)/total})
		spans = append(spans, [2]int{runes, runes + n})
		runes += n
	}
	return words, spans
}

// cardGlyphLine is one shaped row: its glyphs, where its pen starts, the
// right edge of each glyph from there, and the runes of the text each
// glyph ends at.
type cardGlyphLine struct {
	glyphs []text.Glyph
	at     f32.Point
	ends   []float32
	runes  []int
}

// shapeCardLines shapes words at px a line, wrapped to width, and says
// how tall they stand.
func shapeCardLines(sh *text.Shaper, face font.Font, px, width int, words string) ([]cardGlyphLine, int) {
	sh.LayoutString(text.Parameters{
		Font: face, PxPerEm: fixed.I(px), MaxWidth: width,
		LineHeight: fixed.I(px * 104 / 100), LineHeightScale: 1,
	}, words)
	var lines []cardGlyphLine
	var cur []text.Glyph
	bottom, runes := 0, 0
	var marks []int
	finish := func() {
		if len(cur) == 0 {
			return
		}
		line := cardGlyphLine{glyphs: cur, at: f32.Pt(float32(cur[0].X)/64, float32(cur[0].Y)), runes: marks}
		for _, g := range cur {
			line.ends = append(line.ends, float32(g.X+g.Advance)/64-line.at.X)
		}
		lines = append(lines, line)
		cur, marks = nil, nil
	}
	for {
		g, ok := sh.NextGlyph()
		if !ok {
			break
		}
		if g.Flags&text.FlagClusterBreak != 0 {
			runes += int(g.Runes)
		}
		cur = append(cur, g)
		marks = append(marks, runes)
		bottom = max(bottom, int(g.Y)+g.Descent.Ceil())
		if g.Flags&text.FlagLineBreak != 0 {
			finish()
		}
	}
	finish()
	return lines, bottom
}

// sungText is one lyric line shaped for a card.
type sungText struct {
	rows   []cardGlyphLine
	height int
}

func shapeSung(sh *text.Shaper, face font.Font, px, width int, words string) sungText {
	rows, height := shapeCardLines(sh, face, px, width, words)
	return sungText{rows: rows, height: height}
}

// edge is how far along row the singing has reached at sung runes.
func (row cardGlyphLine) edge(sung float64) float32 {
	start := 0
	if len(row.runes) > 0 {
		start = row.runes[0] - int(row.glyphs[0].Runes)
	}
	for i, end := range row.runes {
		if float64(end) <= sung {
			start = end
			continue
		}
		from := float32(0)
		if i > 0 {
			from = row.ends[i-1]
		}
		k := float32(0)
		if end > start {
			k = float32((sung - float64(start)) / float64(end-start))
		}
		return from + (row.ends[i]-from)*min(max(k, 0), 1)
	}
	return row.ends[len(row.ends)-1]
}

// draw sets the line at origin: every letter in ghost ink, then the sung
// part filled by lit, which paints whatever stands for a lit letter in
// card space; shine runs a soft head of light along the singing's front.
func (s sungText) draw(gtx layout.Context, sh *text.Shaper, origin f32.Point, ghost color.NRGBA, sung float64, lit func(gtx layout.Context), shine float32, px int) {
	for _, row := range s.rows {
		at := origin.Add(row.at)
		stack := op.Affine(f32.AffineId().Offset(at)).Push(gtx.Ops)
		outline := clip.Outline{Path: sh.Shape(row.glyphs)}.Op().Push(gtx.Ops)
		paint.ColorOp{Color: ghost}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		first := 0
		if len(row.runes) > 0 && len(row.glyphs) > 0 {
			first = row.runes[0] - int(row.glyphs[0].Runes)
		}
		if sung > float64(first) {
			edge := row.edge(sung)
			wipe := clip.Rect(image.Rect(-px, -px*2, int(edge), px*2)).Push(gtx.Ops)
			back := op.Affine(f32.AffineId().Offset(at.Mul(-1))).Push(gtx.Ops)
			lit(gtx)
			back.Pop()
			wipe.Pop()
			if total := row.runes[len(row.runes)-1]; shine > 0 && sung < float64(total) {
				head := float32(px) * 1.2
				for i, side := range [2]float32{-head, head * .3} {
					from, to := cardInk(0), cardInk(shine)
					if i == 1 {
						from, to = to, from
					}
					x0, x1 := edge+min(side, 0), edge+max(side, 0)
					band := clip.Rect(image.Rect(int(x0), -px*2, int(x1)+1, px*2)).Push(gtx.Ops)
					paint.LinearGradientOp{Stop1: f32.Pt(x0, 0), Color1: from, Stop2: f32.Pt(x1, 0), Color2: to}.Add(gtx.Ops)
					paint.PaintOp{}.Add(gtx.Ops)
					band.Pop()
				}
			}
		}
		outline.Pop()
		stack.Pop()
	}
}
