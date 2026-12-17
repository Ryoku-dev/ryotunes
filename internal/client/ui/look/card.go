package look

import (
	"hash/fnv"
	"image"
	"image/color"
	"image/draw"
	"math"
	"sort"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/art"
)

// A share card is the playing song drawn as a poster for social apps, in
// its own pixels (Metric 1:1) by an off-window renderer, one frame per
// moment of a seamless CardLoop. Both looks stand on the same ground: a
// slow liquid of the cover's own colours, with grain over it like a print.

// CardLoop is one turn of a moving card; CardStill the moment a picture
// shows, with the lyric fully lit.
const (
	CardLoop  = 6 * time.Second
	CardStill = 4500 * time.Millisecond
)

// CardStyle is the card's look.
type CardStyle uint8

const (
	// CardHolo sets the song on a foil collectible card that turns in the
	// light.
	CardHolo CardStyle = iota
	// CardLyrics sets the lyric huge, its letters cut from the cover.
	CardLyrics
)

// CardStyles lists every look in picker order.
var CardStyles = []CardStyle{CardHolo, CardLyrics}

// Name is the look's name.
func (s CardStyle) Name() string { return [...]string{"Holo card", "Lyrics"}[s] }

// CardFormat is the shape a card is drawn in.
type CardFormat uint8

const (
	CardStory CardFormat = iota
	CardPost
	CardSquare
	CardWide
)

// CardFormats lists every shape in picker order.
var CardFormats = []CardFormat{CardStory, CardPost, CardSquare, CardWide}

var cardFormatSpecs = [...]struct {
	name, hint string
	size       image.Point
	// safe is how far in from each edge (left, top, right, bottom) the
	// apps' own buttons and captions stay clear of: a story's profile row
	// and reply bar, TikTok's action rail and caption.
	safe [4]int
	// scale sizes the type against the story's.
	scale float32
}{
	CardStory:  {"Story", "Reels, TikTok, Shorts, Stories", image.Pt(1080, 1920), [4]int{150, 230, 150, 330}, 1},
	CardPost:   {"Post", "X, Instagram, Threads, Bluesky", image.Pt(1080, 1350), [4]int{110, 96, 110, 96}, .86},
	CardSquare: {"Square", "Discord, Telegram, WhatsApp", image.Pt(1080, 1080), [4]int{96, 80, 96, 80}, .76},
	CardWide:   {"Wide", "X, Mastodon, YouTube posts", image.Pt(1600, 900), [4]int{110, 96, 110, 96}, .8},
}

// Name is the format's short name.
func (f CardFormat) Name() string { return cardFormatSpecs[f].name }

// Hint names the apps the format fits.
func (f CardFormat) Hint() string { return cardFormatSpecs[f].hint }

// Size is the card's size in pixels.
func (f CardFormat) Size() image.Point { return cardFormatSpecs[f].size }

// CardSong is what a card says.
type CardSong struct {
	Title, Artists string
	// Lines are the lyric from the line playing on; empty sets the title
	// in their place.
	Lines []string
	// Position and Duration are where the song was when it was shared, in
	// seconds; a zero Duration leaves the times out.
	Position, Duration float64
	// Spectrum gives the song's band levels, low to high, 0 to 1, at a
	// moment of the card; nil draws a steady beat instead, for a card
	// with no sound.
	Spectrum func(at time.Duration) []float32
}

// seed picks the song's own spectrum and drift, so two songs never move
// alike and one song always moves the same.
func (s CardSong) seed() float64 {
	h := fnv.New32a()
	h.Write([]byte(s.Title + "\x00" + s.Artists))
	return float64(h.Sum32()%10000) / 10000
}

// CardArt is everything a card draws from its cover, prepared once off the
// UI thread.
type CardArt struct {
	cover    paint.ImageOp
	hasCover bool
	// lit is the cover lifted bright, for letters cut from it to read on
	// the dark ground whatever the cover's own light.
	lit  paint.ImageOp
	glow paint.ImageOp
	// swatches are the cover's main colours, most of the cover first, deep
	// enough for the ground.
	swatches []color.NRGBA
	Accent   color.NRGBA
	Deep     color.NRGBA
}

// NewCardArt prepares a card's art from its cover; nil draws the house
// colours with no cover.
func NewCardArt(cover image.Image) *CardArt {
	roles := palette.Signature(true)
	a := &CardArt{Accent: AccentFromDesktop(roles).Fill}
	if cover != nil {
		square := art.Square(cover, 1024)
		pal, blur := art.Study(square)
		a.cover, a.hasCover = paint.NewImageOp(square), true
		if pal.Vibrant.A != 0 {
			a.Accent = AccentFromSample(pal.Vibrant, roles).Fill
		}
		if blur != nil {
			a.glow = paint.NewImageOp(cardGlow(blur))
		}
		a.lit = paint.NewImageOp(cardLit(nrgba(square)))
		a.swatches = cardSwatches(nrgba(art.Square(square, 48)))
	}
	if len(a.swatches) == 0 {
		accent := colorToOKLCH(a.Accent)
		for i, turn := range []float64{0, .5, -.4} {
			c := accent
			c.H += turn
			c.L, c.C = .3-.05*float64(i), min(c.C, .12)
			a.swatches = append(a.swatches, oklchToColor(c))
		}
	}
	deep := colorToOKLCH(a.swatches[0])
	deep.L, deep.C = .11, min(deep.C, .04)
	a.Deep = oklchToColor(deep)
	return a
}

func nrgba(source image.Image) *image.NRGBA {
	if img, ok := source.(*image.NRGBA); ok {
		return img
	}
	out := image.NewNRGBA(source.Bounds())
	draw.Draw(out, out.Rect, source, source.Bounds().Min, draw.Src)
	return out
}

// cardLit lifts the cover's darks so letters cut from it read on a dark
// card, keeping enough of its contrast that the picture still shows.
func cardLit(src *image.NRGBA) *image.NRGBA {
	out := image.NewNRGBA(src.Rect)
	for i := 0; i < len(src.Pix); i += 4 {
		c := colorToOKLCH(color.NRGBA{R: src.Pix[i], G: src.Pix[i+1], B: src.Pix[i+2], A: 255})
		c.L = .62 + .38*c.L
		c.C = min(c.C*1.3, .22)
		lit := oklchToColor(c)
		out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = lit.R, lit.G, lit.B, 255
	}
	return out
}

// cardSwatches finds the cover's main colours by k-means over a thumbnail,
// biggest first, toned down to sit under the cover as its ground.
func cardSwatches(src *image.NRGBA) (ground []color.NRGBA) {
	type point struct{ L, a, b float64 }
	var points []point
	for i := 0; i < len(src.Pix); i += 4 {
		c := colorToOKLCH(color.NRGBA{R: src.Pix[i], G: src.Pix[i+1], B: src.Pix[i+2], A: 255})
		points = append(points, point{c.L, c.C * math.Cos(c.H), c.C * math.Sin(c.H)})
	}
	const k = 5
	sort.Slice(points, func(i, j int) bool { return points[i].L < points[j].L })
	centres := make([]point, k)
	for i := range centres {
		centres[i] = points[(2*i+1)*len(points)/(2*k)]
	}
	owner := make([]int, len(points))
	counts := make([]int, k)
	for range 12 {
		for i, p := range points {
			best, far := 0, math.Inf(1)
			for j, c := range centres {
				// chroma counts double, so a small vivid patch keeps its own swatch
				d := (p.L-c.L)*(p.L-c.L) + 2*((p.a-c.a)*(p.a-c.a)+(p.b-c.b)*(p.b-c.b))
				if d < far {
					best, far = j, d
				}
			}
			owner[i] = best
		}
		sums := make([]point, k)
		clear(counts)
		for i, p := range points {
			o := owner[i]
			sums[o].L, sums[o].a, sums[o].b = sums[o].L+p.L, sums[o].a+p.a, sums[o].b+p.b
			counts[o]++
		}
		for j := range centres {
			if n := float64(counts[j]); n > 0 {
				centres[j] = point{sums[j].L / n, sums[j].a / n, sums[j].b / n}
			}
		}
	}
	order := []int{0, 1, 2, 3, 4}
	sort.Slice(order, func(i, j int) bool { return counts[order[i]] > counts[order[j]] })
	for rank, j := range order {
		if counts[j] < len(points)/40 {
			continue
		}
		c := centres[j]
		chroma := math.Hypot(c.a, c.b)
		tone := oklch{L: min(max(c.L, .22), .4), C: min(chroma*1.25, .15), H: math.Atan2(c.b, c.a), A: 255}
		if rank == 0 {
			tone.L = min(tone.L, .26)
		}
		ground = append(ground, oklchToColor(tone))
	}
	return ground
}

// cardGlow lifts the blurred cover into light and fades it to nothing in a
// circle, so drawn large behind the cover it reads as the cover's own
// light spilling on the ground.
func cardGlow(blur *image.RGBA) *image.RGBA {
	size := blur.Rect.Dx()
	out := image.NewRGBA(blur.Rect)
	centre := float64(size-1) / 2
	for y := range size {
		for x := range size {
			at := y*blur.Stride + x*4
			reach := math.Hypot(float64(x)-centre, float64(y)-centre) / centre
			alpha := 1 - smoothstep(.3, 1, reach)
			if alpha <= 0 {
				continue
			}
			pixel := colorToOKLCH(color.NRGBA{R: blur.Pix[at], G: blur.Pix[at+1], B: blur.Pix[at+2], A: 255})
			pixel.L = max(pixel.L, .5)
			pixel.C = min(pixel.C*1.4, .2)
			c := oklchToColor(pixel)
			a := alpha * alpha
			out.Pix[at] = uint8(float64(c.R) * a)
			out.Pix[at+1] = uint8(float64(c.G) * a)
			out.Pix[at+2] = uint8(float64(c.B) * a)
			out.Pix[at+3] = uint8(255 * a)
		}
	}
	return out
}

// cardShadow is a square's soft shadow: a 64 px square in a 96 px field,
// blurred by three box passes, stretched under the cover.
var cardShadow = func() paint.ImageOp {
	const size, inset, radius = 96, 16, 7
	alpha := make([]float64, size*size)
	for y := inset; y < size-inset; y++ {
		for x := inset; x < size-inset; x++ {
			alpha[y*size+x] = 1
		}
	}
	scratch := make([]float64, len(alpha))
	for range 3 {
		for pass := range 2 {
			for line := range size {
				for i := range size {
					sum := 0.0
					for o := i - radius; o <= i+radius; o++ {
						at := min(max(o, 0), size-1)
						if pass == 0 {
							sum += alpha[line*size+at]
						} else {
							sum += scratch[at*size+line]
						}
					}
					if pass == 0 {
						scratch[line*size+i] = sum / (2*radius + 1)
					} else {
						alpha[i*size+line] = sum / (2*radius + 1)
					}
				}
			}
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for i, a := range alpha {
		out.Pix[i*4+3] = uint8(255 * a)
	}
	return paint.NewImageOp(out)
}()

// cardGrain is film grain: light and dark specks, tiled over the whole
// card, so the gradients read as a print and never band.
var cardGrain = func() paint.ImageOp {
	const size = 256
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	state := uint32(2463534242)
	for i := 0; i < len(out.Pix); i += 4 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		v := uint8(state >> 24)
		if v&1 == 0 {
			a := v / 20
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = a, a, a, a
		} else {
			out.Pix[i+3] = v / 14
		}
	}
	return paint.NewImageOp(out)
}()

var cardSpeck = paint.NewImageOp(softDot(color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, 32))

// cardFrame is one card's canvas: its size, where the apps leave it
// clear, its type, and when in the loop it is.
type cardFrame struct {
	size image.Point
	safe image.Rectangle
	ty   cardType
	// t is the moment as a turn of the loop, 0 to 1.
	t    float64
	at   time.Duration
	seed float64
	// bands are the music's levels at this moment, low to high
	bands []float32
}

// cardType is the card's type, scaled to its format.
type cardType struct {
	title, artist, brand, site libtheme.TextStyle
	scale                      float32
}

func newCardType(th *Theme, scale float32) cardType {
	sans := th.T.Name.Face
	bold, medium := sans, sans
	bold.Weight, medium.Weight = font.Bold, font.Medium
	mono := th.T.Mono.Face
	style := func(face font.Font, size, line float32) libtheme.TextStyle {
		return libtheme.TextStyle{Face: face, Size: unit.Sp(size * scale), Line: unit.Sp(line * scale)}
	}
	return cardType{
		title:  style(bold, 104, 104),
		artist: style(medium, 46, 56),
		brand:  style(bold, 34, 40),
		site:   style(mono, 24, 30),
		scale:  scale,
	}
}

// DrawCard draws the card at moment at of its loop. gtx must be the card's
// size at Metric 1:1.
func DrawCard(gtx layout.Context, th *Theme, style CardStyle, format CardFormat, song CardSong, a *CardArt, at time.Duration) {
	spec := cardFormatSpecs[format]
	size := spec.size
	// parts measure themselves, so nothing is stretched to the card
	gtx.Constraints = layout.Constraints{Max: size}
	defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	f := cardFrame{
		size: size,
		safe: image.Rect(spec.safe[0], spec.safe[1], size.X-spec.safe[2], size.Y-spec.safe[3]),
		ty:   newCardType(th, spec.scale),
		t:    float64(at%CardLoop) / float64(CardLoop),
		at:   at, seed: song.seed(),
	}
	if song.Spectrum != nil {
		f.bands = song.Spectrum(at)
	}
	if len(f.bands) == 0 {
		f.bands = cardBeat(f)
	}
	drawCardGround(gtx, f, a)
	if style == CardLyrics {
		drawCardLyrics(gtx, th, f, song, a)
	} else {
		drawCardHolo(gtx, th, f, song, a)
	}
	drawCardGrain(gtx, f)
}

// drawCardGround floods the card with a slow liquid of the cover's
// colours: each swatch a light drifting on its own closed path, mixed
// into the deep tone and darkened toward the rim. It is worked out small
// and stretched, which a field this soft never shows.
func drawCardGround(gtx layout.Context, f cardFrame, a *CardArt) {
	const cell = 12
	w, h := f.size.X/cell, f.size.Y/cell
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	type light struct{ x, y, r float64 }
	lights := make([]light, len(a.swatches))
	aspect := float64(h) / float64(w)
	turn := 2 * math.Pi * f.t
	for i := range lights {
		p := f.seed*6.283 + float64(i)*2.399
		fx, fy := float64(1+i%2), float64(1+(i+1)%2)
		lights[i] = light{
			x: .5 + .42*math.Sin(fx*turn+p),
			y: aspect * (.5 + .4*math.Cos(fy*turn+p*1.7)),
			r: .34 + .08*float64(i%3),
		}
	}
	deep := linearOf(a.Deep)
	swatches := make([][3]float64, len(a.swatches))
	for i, c := range a.swatches {
		swatches[i] = linearOf(c)
	}
	for y := range h {
		for x := range w {
			u, v := (float64(x)+.5)/float64(w), (float64(y)+.5)/float64(w)
			// a gentle warp, so the lights melt rather than sit as discs
			u += .035 * math.Sin(v*7+turn)
			v += .035 * math.Cos(u*6-turn)
			sum, weight := [3]float64{deep[0] * .5, deep[1] * .5, deep[2] * .5}, .5
			for i, l := range lights {
				d := ((u-l.x)*(u-l.x) + (v-l.y)*(v-l.y)) / (l.r * l.r)
				k := math.Exp(-d * 1.6)
				sum[0], sum[1], sum[2] = sum[0]+swatches[i][0]*k, sum[1]+swatches[i][1]*k, sum[2]+swatches[i][2]*k
				weight += k
			}
			rim := math.Hypot((u-.5)*1.6, (float64(y)/float64(h)-.5)*1.25)
			dim := 1 - .7*smoothstep(.35, 1, rim)
			at := y*img.Stride + x*4
			for c := range 3 {
				img.Pix[at+c] = srgbByte(sum[c] / weight * dim)
			}
			img.Pix[at+3] = 255
		}
	}
	blit(gtx, paint.NewImageOp(img), image.Rectangle{Max: f.size}, 1)
}

func linearOf(c color.NRGBA) [3]float64 {
	return [3]float64{srgbToLinear(float64(c.R) / 255), srgbToLinear(float64(c.G) / 255), srgbToLinear(float64(c.B) / 255)}
}

func srgbByte(linear float64) uint8 {
	linear = min(max(linear, 0), 1)
	if linear <= .0031308 {
		return uint8(linear*12.92*255 + .5)
	}
	return uint8((1.055*math.Pow(linear, 1/2.4)-.055)*255 + .5)
}

func drawCardGrain(gtx layout.Context, f cardFrame) {
	tile := cardGrain.Size()
	for y := 0; y < f.size.Y; y += tile.Y {
		for x := 0; x < f.size.X; x += tile.X {
			blit(gtx, cardGrain, image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x, y).Add(tile)}, 1)
		}
	}
}

// drawCardMotes rises a few specks of dust through the light, each a
// whole number of times a loop.
func drawCardMotes(gtx layout.Context, f cardFrame, count int, alpha float32) {
	for i := range count {
		fi := float64(i)
		h := math.Mod(f.seed*97+fi*.6180339, 1)
		speed := float64(1 + i%2)
		y := 1 - math.Mod(h*3.1+f.t*speed, 1)
		x := math.Mod(h*7.3+.13*math.Sin(2*math.Pi*(f.t+h))+1, 1)
		r := (3 + 5*math.Mod(h*13.7, 1)) * float64(f.ty.scale)
		fade := float32(math.Sin(math.Pi * y))
		at := image.Pt(int(x*float64(f.size.X)), int(y*float64(f.size.Y)))
		blit(gtx, cardSpeck, image.Rectangle{Min: at, Max: at}.Inset(-int(r*2.2)), alpha*fade)
	}
}

// cardStreak is a band of light, brightest down its middle.
var cardStreak = func() paint.ImageOp {
	const w = 64
	out := image.NewRGBA(image.Rect(0, 0, w, 1))
	for x := range w {
		d := (float64(x) + .5 - w/2) / (w / 2)
		a := uint8(255 * .4 * math.Exp(-d*d*5))
		out.Pix[x*4], out.Pix[x*4+1], out.Pix[x*4+2], out.Pix[x*4+3] = a, a, a, a
	}
	return paint.NewImageOp(out)
}()

// cardBrand is the signature: the Ryoku mark and Ryotunes on the left,
// where to find it on the right, across width.
func cardBrand(th *Theme, f cardFrame, width int) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		ty := f.ty
		markSize := int(float32(ty.brand.Size) * 1.15)
		name := record(gtx, cardLabel(th, ty.brand, cardInk(1), 1, text.Start, "Ryotunes"))
		site := record(gtx, cardLabel(th, ty.site, cardInk(.62), 1, text.Start, "ryoku.dev"))
		height := max(markSize, name.size.Y)
		mark := op.Offset(image.Pt(0, (height-markSize)/2)).Push(gtx.Ops)
		RyokuMark(unit.Dp(markSize), cardInk(1))(gtx)
		mark.Pop()
		stack := op.Offset(image.Pt(markSize+int(14*ty.scale), (height-name.size.Y)/2)).Push(gtx.Ops)
		name.call.Add(gtx.Ops)
		stack.Pop()
		stack = op.Offset(image.Pt(width-site.size.X, (height-site.size.Y)/2)).Push(gtx.Ops)
		site.call.Add(gtx.Ops)
		stack.Pop()
		return layout.Dimensions{Size: image.Pt(width, height)}
	}
}

// cardBars is a small live meter: four bars bouncing a whole number of
// times a loop.
func cardBars(gtx layout.Context, f cardFrame, ink color.NRGBA, at image.Point, height int) {
	bar := max(height/5, 3)
	for i := range 4 {
		fi := float64(i)
		level := .2 + .8*cardLevel(f, (fi+.5)/4)
		h := int(float64(height) * level)
		x := at.X + i*bar*2
		rect := image.Rect(x, at.Y+height-h, x+bar, at.Y+height)
		paint.FillShape(gtx.Ops, ink, clip.UniformRRect(rect, bar/2).Op(gtx.Ops))
	}
}

type cardBlock struct {
	call op.CallOp
	size image.Point
}

func record(gtx layout.Context, w layout.Widget) cardBlock {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	return cardBlock{call: macro.Stop(), size: dims.Size}
}

func place(gtx layout.Context, b cardBlock, at image.Point) {
	stack := op.Offset(at).Push(gtx.Ops)
	b.call.Add(gtx.Ops)
	stack.Pop()
}

func cardInk(alpha float32) color.NRGBA {
	return palette.WithAlpha(color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, alpha)
}

func cardLabel(th *Theme, style libtheme.TextStyle, ink color.NRGBA, lines int, align text.Alignment, value string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return kit.Label{Style: style, Color: ink, MaxLines: lines, Align: align}.Layout(gtx, th.Theme, value)
	}
}

// cardTint is the accent lifted pale, for words that should carry the
// cover's colour and still read.
func cardTint(a *CardArt, lightness float64) color.NRGBA {
	c := colorToOKLCH(a.Accent)
	c.L, c.C = lightness, min(c.C, .09)
	return oklchToColor(c)
}

// cardScrim darkens the card from y down to its bottom, so words there
// read over whatever pours behind them.
func cardScrim(gtx layout.Context, f cardFrame, a *CardArt, from, to int, alpha float32) {
	area := clip.Rect(image.Rect(0, from, f.size.X, f.size.Y)).Push(gtx.Ops)
	paint.LinearGradientOp{
		Stop1: f32.Pt(0, float32(from)), Color1: palette.WithAlpha(a.Deep, 0),
		Stop2: f32.Pt(0, float32(to)), Color2: palette.WithAlpha(a.Deep, alpha),
	}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	area.Pop()
}

// blit draws an image stretched over rect at opacity.
func blit(gtx layout.Context, img paint.ImageOp, rect image.Rectangle, opacity float32) {
	if img.Size().X == 0 || rect.Empty() || opacity <= 0 {
		return
	}
	alpha := paint.PushOpacity(gtx.Ops, min(opacity, 1))
	stack := op.Offset(rect.Min).Push(gtx.Ops)
	cell := gtx
	cell.Constraints = layout.Exact(rect.Size())
	widget.Image{Src: img, Fit: widget.Fill, Scale: 1}.Layout(cell)
	stack.Pop()
	alpha.Pop()
}

// softDot is a round light of colour fading to nothing at its rim.
func softDot(c color.NRGBA, size int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	centre := float64(size-1) / 2
	for y := range size {
		for x := range size {
			r := math.Hypot(float64(x)-centre, float64(y)-centre) / centre
			a := math.Exp(-r * r * 4.2)
			if r >= 1 {
				a = 0
			}
			at := y*out.Stride + x*4
			out.Pix[at] = uint8(float64(c.R) * a)
			out.Pix[at+1] = uint8(float64(c.G) * a)
			out.Pix[at+2] = uint8(float64(c.B) * a)
			out.Pix[at+3] = uint8(255 * a)
		}
	}
	return out
}

// cardLevel is the music's level at x along the bands, 0 low to 1 high.
func cardLevel(f cardFrame, x float64) float64 {
	at := min(max(x, 0), 1) * float64(len(f.bands)-1)
	i := min(int(at), len(f.bands)-2)
	if i < 0 {
		return float64(f.bands[0])
	}
	frac := at - float64(i)
	return float64(f.bands[i])*(1-frac) + float64(f.bands[i+1])*frac
}

// cardBeat stands in for the music on a card with no sound: a kick on
// every beat at 120 a minute, a hat between, and a slow swell, all whole
// turns of the loop so it still joins.
func cardBeat(f cardFrame) []float32 {
	beat := f.at.Seconds() * 2
	kick := math.Pow(1-(beat-math.Floor(beat)), 4)
	half := beat + .5
	hat := math.Pow(1-(half-math.Floor(half)), 8)
	bands := make([]float32, 24)
	for i := range bands {
		x := float64(i) / float64(len(bands)-1)
		swell := .5 + .5*math.Sin(2*math.Pi*(f.t*2+x*1.3+f.seed*5))
		level := .55*kick*(1-x)*(1-x) + .4*hat*x + .25*swell*(1-.5*x) + .08
		bands[i] = float32(min(level, 1))
	}
	return bands
}
