package look

import (
	"image"
	"math"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/text"
)

// The Lyrics look: the lyric sung in time with the song, as large as it
// fits, each word lit from the cover as it is sung. The line before stays
// faintly lit above, the next waits below, and the column glides up a line
// as the song moves on. A player row under it names the song by its cover,
// its time running and its sound moving.

func drawCardLyrics(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt) {
	ty := f.ty
	col := f.safe
	brand := record(gtx, cardBrand(th, f, col.Dx()))
	foot := measureLyricFoot(gtx, th, f, song, a, col.Dx())
	footTop := col.Max.Y - foot.h
	cardScrim(gtx, f, a, footTop-int(300*ty.scale), f.size.Y, .72)
	drawCardMotes(gtx, f, 8, .2)
	box := image.Rect(col.Min.X, col.Min.Y+brand.size.Y+int(56*ty.scale), col.Max.X, footTop-int(64*ty.scale))
	drawLyricColumn(gtx, th, f, song, a, box)
	foot.draw(gtx, th, f, song, a, image.Pt(col.Min.X, footTop))
	place(gtx, brand, col.Min)
}

// cardArtRect is where the cover lies for letters lit from it: one still
// picture over the whole card, so every lit word shows its own part.
func cardArtRect(f cardFrame) image.Rectangle {
	side := int(float64(max(f.size.X, f.size.Y)) * 1.1)
	c := image.Pt(f.size.X/2, f.size.Y/2)
	return image.Rect(c.X-side/2, c.Y-side/2, c.X+side/2, c.Y+side/2)
}

// lyricLit paints a lit letter: the cover lifted bright, or white with no
// cover.
func lyricLit(f cardFrame, a *CardArt, alpha float32) func(gtx layout.Context) {
	return func(gtx layout.Context) {
		if a.hasCover {
			blit(gtx, a.lit, cardArtRect(f), alpha)
			return
		}
		paintAll(gtx, cardInk(alpha))
	}
}

// lyricSize is the one size every line the card sings over its loop fits
// at: none taller than two fifths of box, none over three rows.
func lyricSize(th *Theme, face font.Font, f cardFrame, lines []CardLine, box image.Rectangle) int {
	lo, hi := int(56*f.ty.scale), int(136*f.ty.scale)
	fits := func(px int) bool {
		for _, line := range lines {
			s := shapeSung(th.Theme.Shaper, face, px, box.Dx(), line.Text)
			if len(s.rows) > 3 || s.height > box.Dy()*9/20 {
				return false
			}
		}
		return true
	}
	for hi-lo > 2 {
		mid := (lo + hi) / 2
		if fits(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

func drawLyricColumn(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, box image.Rectangle) {
	face := th.T.Name.Face
	face.Weight = font.Bold
	sh := th.Theme.Shaper
	lines := song.Lines
	if len(lines) == 0 {
		// no lyric: the title, sung whole
		lines = []CardLine{{Text: song.Title, Start: -2, End: -1}}
	}
	first := max(lineAt(lines, song.Position), 0)
	last := max(lineAt(lines, song.Position+song.Loop().Seconds()), first)
	px := lyricSize(th, face, f, lines[first:min(last+2, len(lines))], box)
	gap := px * 42 / 100

	cur := shownAt(lines, f.song)
	shown := max(cur, 0)
	shaped := map[int]sungText{}
	shape := func(i int) sungText {
		if s, ok := shaped[i]; ok {
			return s
		}
		s := shapeSung(sh, face, px, box.Dx(), lines[i].Text)
		shaped[i] = s
		return s
	}
	// the column glides up a line just before each new one is sung
	glide := 1.0
	if cur > 0 {
		glide = easeOut(clamp01(float32((f.song + lineLead - lines[cur].Start) / lineLead)))
	}
	y := float64(box.Min.Y) + float64(box.Dy())*.34
	if cur > 0 {
		y += (1 - glide) * float64(shape(cur-1).height+gap)
	}
	fade := func(top, bottom float64) float32 {
		edge := float64(box.Dy()) * .16
		in := smoothstep(float64(box.Min.Y)-edge*.2, float64(box.Min.Y)+edge, top)
		out := 1 - smoothstep(float64(box.Max.Y)-edge, float64(box.Max.Y)+edge*.2, bottom)
		return float32(in * out)
	}
	draw := func(i int, top float64) {
		s := shape(i)
		alpha := fade(top, top+float64(s.height))
		if alpha <= .01 {
			return
		}
		origin := f32.Pt(float32(box.Min.X), float32(top))
		switch {
		case i < shown:
			// sung: lit, dimmed back as the next takes over
			dim := float32(.3)
			if i == cur-1 {
				dim = float32(.3 + .7*(1-glide))
			}
			s.draw(gtx, sh, origin, cardInk(.1*alpha), float64(len([]rune(lines[i].Text))), lyricLit(f, a, dim*alpha), 0, px)
		case i == shown:
			sung := sungRunes(lines[i], f.song+wordLead)
			drawLyricHalo(gtx, s, origin, sung, a, px, alpha)
			s.draw(gtx, sh, origin, cardInk(.3*alpha), sung, lyricLit(f, a, alpha), .25*alpha, px)
		default:
			s.draw(gtx, sh, origin, cardInk(.24*alpha), 0, nil, 0, px)
		}
	}
	draw(shown, y)
	above := y
	for i := shown - 1; i >= 0 && above > float64(box.Min.Y); i-- {
		above -= float64(shape(i).height + gap)
		draw(i, above)
	}
	below := y + float64(shape(shown).height+gap)
	for i := shown + 1; i < len(lines) && below < float64(box.Max.Y); i++ {
		draw(i, below)
		below += float64(shape(i).height + gap)
	}
}

// drawLyricHalo sets a soft glow of the cover's colour behind the word
// being sung, so the eye finds the singing.
func drawLyricHalo(gtx layout.Context, s sungText, origin f32.Point, sung float64, a *CardArt, px int, alpha float32) {
	for _, row := range s.rows {
		if len(row.runes) == 0 {
			continue
		}
		from, to := row.runes[0]-int(row.glyphs[0].Runes), row.runes[len(row.runes)-1]
		if sung <= float64(from) || sung >= float64(to) {
			continue
		}
		at := origin.Add(row.at)
		x := int(at.X + row.edge(sung))
		y := int(at.Y) - px*35/100
		r := px * 8 / 10
		shed(gtx, a.halo, image.Rect(x-r, y-r, x+r, y+r), .28*alpha)
	}
}

// lyricFoot is the player row under the lyric: the cover, the title and
// artists beside it, and the signature under both with its times.
type lyricFoot struct {
	tile          int
	gap           int
	title, artist cardBlock
	times         [2]cardBlock
	sign          int
	h             int
}

func measureLyricFoot(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, width int) lyricFoot {
	ty := f.ty
	ft := lyricFoot{tile: int(128 * ty.scale), gap: int(30 * ty.scale), sign: int(52 * ty.scale)}
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(width-ft.tile-ft.gap, f.size.Y)}
	head := ty.artist
	head.Face.Weight = font.Bold
	ft.title = record(cell, cardLabel(th, head, cardInk(1), 1, text.Start, song.Title))
	ft.artist = record(cell, cardLabel(th, ty.artist, cardTint(a, .84), 1, text.Start, song.Artists))
	ft.times = cardClocks(gtx, th, f, song, ty.site)
	ft.h = max(ft.tile, ft.title.size.Y+ft.artist.size.Y) + ft.gap + ft.sign
	return ft
}

func (ft lyricFoot) draw(gtx layout.Context, th *Theme, f cardFrame, song CardSong, a *CardArt, at image.Point) {
	tile := image.Rectangle{Min: at, Max: at.Add(image.Pt(ft.tile, ft.tile))}
	corner := holoCorner(th, ft.tile*4, 0) / 3
	shape := clip.Outline{Path: holoPath(gtx, th, tile, corner)}.Op().Push(gtx.Ops)
	if a.hasCover {
		blit(gtx, a.cover, tile, 1)
	} else {
		paintAll(gtx, mixColor(a.Deep, a.Accent, .35))
	}
	shape.Pop()
	text := ft.title.size.Y + ft.artist.size.Y
	x := tile.Max.X + ft.gap
	y := at.Y + (ft.tile-text)/2
	place(gtx, ft.title, image.Pt(x, y))
	place(gtx, ft.artist, image.Pt(x, y+ft.title.size.Y))
	row := at.Y + max(ft.tile, text) + ft.gap
	width := f.safe.Dx()
	drawCardSignature(gtx, f, song, cardTint(a, .9), image.Rect(at.X, row, at.X+width, row+ft.sign), ft.times, ft.gap*2/3, 56)
}

func easeOut(t float32) float64 {
	return 1 - math.Pow(1-float64(t), 3)
}
