package look

import (
	"image"
	"math"
	"strings"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
)

// The Big words look: the lyric thrown up a few words at a time, each word
// on a row of its own as wide as the card, landing as it is sung.

// cardShout is a few words shown together, and when each is sung.
type cardShout struct {
	words []CardWord
}

// shoutLand is how long a word takes to land, in seconds.
const shoutLand = .2

// shouts splits the song's lines into shouts of up to three words, short
// enough to stand large.
func shouts(lines []CardLine) []cardShout {
	const most, longest = 3, 16
	var out []cardShout
	for _, line := range lines {
		words := line.Words
		if wordSpans(line.Text, words) == nil {
			words, _ = spreadWords(line)
		}
		var now cardShout
		length := 0
		for _, word := range words {
			word.Text = strings.TrimSpace(word.Text)
			n := utf8.RuneCountInString(word.Text)
			if n == 0 {
				continue
			}
			if len(now.words) == most || len(now.words) > 0 && length+n > longest {
				out = append(out, now)
				now, length = cardShout{}, 0
			}
			now.words = append(now.words, word)
			length += n
		}
		if len(now.words) > 0 {
			out = append(out, now)
		}
	}
	return out
}

// shoutAt is the shout heard at second s, or -1 before the first.
func shoutAt(all []cardShout, s float64) int {
	at := -1
	for i, shout := range all {
		if shout.words[0].Start > s {
			break
		}
		at = i
	}
	return at
}

func drawCardWords(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt) {
	ty := f.ty
	col := f.safe
	brand := record(gtx, cardBrand(th, f, col.Dx()))
	foot := measureLyricFoot(gtx, th, f, song, a, col.Dx())
	footTop := col.Max.Y - foot.h
	cardScrim(gtx, f, a, footTop-int(300*ty.scale), f.size.Y, .72)
	box := image.Rect(col.Min.X, col.Min.Y+brand.size.Y+int(56*ty.scale), col.Max.X, footTop-int(56*ty.scale))
	lines := song.Lines
	if len(lines) == 0 {
		// no lyric: the title over and over, once a turn of three seconds
		for i := range int(song.Loop().Seconds()/3) + 1 {
			start := song.Position + float64(i)*3
			lines = append(lines, CardLine{Text: song.Title, Start: start + .1, End: start + 1.4})
		}
	}
	all := shouts(lines)
	now := f.song + wordLead
	if at := shoutAt(all, now); at >= 0 {
		drawShout(gtx, th, f, a, all[at], at, now, box)
	}
	foot.draw(gtx, th, f, song, a, image.Pt(col.Min.X, footTop))
	place(gtx, brand, col.Min)
}

func drawShout(gtx layout.Context, th *Theme, f cardFrame, a *CardArt, shout cardShout, turn int, now float64, box image.Rectangle) {
	face := th.T.Name.Face
	face.Weight = font.Black
	sh := th.Theme.Shaper
	// each word as wide as the box, none taller than a third of it
	const probe = 100
	px := make([]float64, len(shout.words))
	total := 0.0
	for i, word := range shout.words {
		width := float64(max(shapeSung(sh, face, probe, 1<<20, strings.ToUpper(word.Text)).width(), 1))
		px[i] = min(probe*float64(box.Dx())/width, float64(box.Dy())*.4, float64(box.Dx())*.52)
		total += px[i] * .92
	}
	if squeeze := float64(box.Dy()) / total; squeeze < 1 {
		for i := range px {
			px[i] *= squeeze
		}
		total *= squeeze
	}
	beat := 1 + .025*cardLevel(f, 0)
	y := float64(box.Min.Y) + (float64(box.Dy())-total)/2
	for i, word := range shout.words {
		row := px[i] * .92
		middle := f32.Pt(float32(box.Min.X+box.Max.X)/2, float32(y+row/2))
		y += row
		since := (now - word.Start) / shoutLand
		if since <= 0 {
			continue
		}
		land := easeOut(clamp01(float32(since)))
		s := shapeSung(sh, face, int(px[i]), 1<<20, strings.ToUpper(word.Text))
		if len(s.rows) == 0 {
			continue
		}
		grow := float32((1.35 - .35*land) * beat)
		lean := float32(1-land) * .05
		if (turn+i)%2 == 1 {
			lean = -lean
		}
		ink := cardInk(float32(land))
		if (turn+i)%3 == 1 {
			ink = palette.WithAlpha(cardTint(a, .82), float32(land))
		}
		stack := op.Affine(f32.AffineId().Scale(middle, f32.Pt(grow, grow)).Rotate(middle, lean)).Push(gtx.Ops)
		// capitals stand on the baseline and fill about .72 of their size
		origin := f32.Pt(middle.X-float32(s.width())/2, middle.Y+float32(px[i])*.36)
		at := op.Affine(f32.AffineId().Offset(origin)).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, ink, clip.Outline{Path: sh.Shape(s.rows[0].glyphs)}.Op())
		at.Pop()
		stack.Pop()
	}
}

// width is how wide the text's widest row is.
func (s sungText) width() int {
	widest := float32(0)
	for _, row := range s.rows {
		widest = max(widest, row.ends[len(row.ends)-1])
	}
	return int(math.Ceil(float64(widest)))
}

// The Typed look: the lyric typed out letter by letter as it is sung, a
// caret at its end, the lines before standing above.

func drawCardTyped(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt) {
	ty := f.ty
	col := f.safe
	brand := record(gtx, cardBrand(th, f, col.Dx()))
	foot := measureLyricFoot(gtx, th, f, song, a, col.Dx())
	footTop := col.Max.Y - foot.h
	cardScrim(gtx, f, a, footTop-int(300*ty.scale), f.size.Y, .72)
	box := image.Rect(col.Min.X, col.Min.Y+brand.size.Y+int(64*ty.scale), col.Max.X, footTop-int(64*ty.scale))
	face := th.T.Mono.Face
	face.Weight = font.Medium
	px := int(70 * ty.scale)
	lines := song.Lines
	if len(lines) == 0 {
		lines = []CardLine{{Text: song.Title, Start: song.Position + .6, End: song.Position + 2.6}, {Text: song.Artists, Start: song.Position + 3, End: song.Position + 5}}
	}
	sh := th.Theme.Shaper
	now := f.song + wordLead
	cur := lineAt(lines, now)
	first := max(lineAt(lines, song.Position), 0)
	gap := px / 2
	// the newest line stands at the foot of the text; the ones before it
	// climb as it is typed
	bottom := float64(box.Min.Y) + float64(box.Dy())*.72
	area := clip.Rect(box.Inset(-px / 4)).Push(gtx.Ops)
	caret := f32.Pt(float32(box.Min.X), float32(bottom))
	y := bottom
	for i := cur; i >= first && y > float64(box.Min.Y); i-- {
		s := shapeSung(sh, face, px, box.Dx(), lines[i].Text)
		if i == cur {
			// a new line pushes the others up as it starts
			y += float64(s.height+gap) * (1 - easeOut(clamp01(float32((now-lines[i].Start)/.18))))
		}
		y -= float64(s.height)
		typed := math.Floor(sungRunes(lines[i], now))
		alpha := float32(1)
		if i < cur {
			alpha = float32(max(.62-.16*float64(cur-i), .12))
		}
		origin := f32.Pt(float32(box.Min.X), float32(y))
		s.draw(gtx, sh, origin, cardInk(0), typed, func(gtx layout.Context) { paintAll(gtx, cardInk(alpha)) }, 0, px)
		if i == cur {
			caret = s.end(typed).Add(origin)
		}
		y -= float64(gap)
	}
	area.Pop()
	if typing := cur >= 0 && now < lines[cur].End; typing || math.Mod(f.at.Seconds(), 1) < .55 {
		x := int(caret.X) + px/8
		paint.FillShape(gtx.Ops, cardTint(a, .82), clip.Rect(image.Rect(x, int(caret.Y)-px*80/100, x+px/2, int(caret.Y)+px*16/100)).Op())
	}
	foot.draw(gtx, th, f, song, a, image.Pt(col.Min.X, footTop))
	place(gtx, brand, col.Min)
}

// end is the baseline point the text has reached at sung runes.
func (s sungText) end(sung float64) f32.Point {
	var at f32.Point
	for i, row := range s.rows {
		if len(row.runes) == 0 {
			continue
		}
		from := float64(row.runes[0] - int(row.glyphs[0].Runes))
		if i > 0 && sung <= from {
			break
		}
		at = row.at
		if sung > from {
			at.X += row.edge(sung)
		}
	}
	return at
}
