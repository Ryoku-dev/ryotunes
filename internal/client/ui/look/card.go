package look

import (
	"hash/fnv"
	"image"
	"image/color"
	"image/draw"
	"math"
	"sort"
	"sync"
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

// CardLoop is one turn of a moving card, the length of its video: one
// slow turn reads as a card held still, two read as it being waved.
const CardLoop = 12 * time.Second

// Loop is how long the song's card runs.
func (s CardSong) Loop() time.Duration {
	if s.Length > 0 {
		return s.Length
	}
	return CardLoop
}

// turn is one lean of the card and drift of its lights: whole turns fill
// the card's length, each near CardLoop, so any length still joins.
func (s CardSong) turn() time.Duration {
	loop := s.Loop()
	return loop / time.Duration(max(1, int(float64(loop)/float64(CardLoop)+.5)))
}

// CardStillAt is the moment a picture of the card shows: just after the
// first line it quotes is sung through, so the words stand fully lit. Big
// words show a few at a time, so theirs is when the last of them has landed.
func CardStillAt(style CardStyle, song CardSong) time.Duration {
	lines := cardTimes(song.Lines)
	at := 4.5
	i := max(lineAt(lines, song.Position), 0)
	// a card started just before a chosen line quotes that line, not the
	// one already sung through
	for i+1 < len(lines) && lines[i].End <= song.Position {
		i++
	}
	switch {
	case i >= len(lines):
	case style == CardWords:
		for _, shout := range shouts(lines[i:]) {
			if shout.words[0].Start > song.Position-wordLead {
				at = shout.words[len(shout.words)-1].Start - wordLead + shoutLand + .02 - song.Position
				break
			}
		}
	default:
		end := lines[i].End
		if i+1 < len(lines) {
			lead := lineLead
			if style == CardTyped {
				lead = wordLead
			}
			end = min(end, lines[i+1].Start-lead)
		}
		at = end - song.Position - .02
	}
	return time.Duration(min(max(at, .5), song.Loop().Seconds()-.5) * float64(time.Second))
}

// CardStyle is the card's look.
type CardStyle uint8

const (
	// CardHolo sets the song on a foil collectible card that turns in the
	// light.
	CardHolo CardStyle = iota
	// CardLyrics sets the lyric huge, its letters cut from the cover.
	CardLyrics
	// CardWords throws the words up one at a time as they are sung, each as
	// wide as the card.
	CardWords
	// CardTyped types the lyric out letter by letter.
	CardTyped
	// CardCover runs the cover edge to edge, melting into the ground.
	CardCover
	// CardSticker floats a small frosted label with the song on the ground.
	CardSticker
)

// CardStyles lists every look.
var CardStyles = []CardStyle{CardHolo, CardLyrics, CardWords, CardTyped, CardCover, CardSticker}

// Name is the look's name.
func (s CardStyle) Name() string {
	return [...]string{"Holo card", "Lyrics", "Big words", "Typed", "Cover", "Sticker"}[s]
}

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
	// words stay: clear of a story's profile row and reply bar, without
	// leaving the card's foot empty for a caption that may never come.
	safe [4]int
	// scale sizes the type against the story's.
	scale float32
}{
	CardStory:  {"Story", "Reels, TikTok, Shorts, Stories", image.Pt(1080, 1920), [4]int{120, 160, 120, 200}, 1},
	CardPost:   {"Post", "X, Instagram, Threads, Bluesky", image.Pt(1080, 1350), [4]int{100, 84, 100, 84}, .86},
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
	// Lines are the song's lyric, timed in seconds into the song; the card
	// sings those from Position on. Empty sets the title in their place.
	Lines []CardLine
	// Position and Duration are where the card starts in the song and how
	// long the song is, in seconds; a zero Duration leaves the times out.
	Position, Duration float64
	// Length is how long the card runs; 0 is CardLoop.
	Length time.Duration
	// Spectrum gives the song's band levels, low to high, 0 to 1, at a
	// moment of the card; nil draws a steady beat instead, for a card
	// with no sound.
	Spectrum func(at time.Duration) []float32
	// Plays is how often the song was played in the last 30 days, which
	// earns its rarity and score; Serial is this card's own number.
	Plays, Serial int
}

// CardLine is one lyric line and when it is sung, in seconds into the
// song. Words, when the lyric has them, time each word; an End of 0 ends
// the line by its length.
type CardLine struct {
	Text       string
	Start, End float64
	Words      []CardWord
}

// CardWord is one sung word and when.
type CardWord struct {
	Text       string
	Start, End float64
}

// CardRarity is how rare a song's card is, earned by playing it; each
// wears its own finish.
type CardRarity uint8

const (
	RarityCommon CardRarity = iota
	RarityRare
	RarityEpic
	RarityLegendary
	RarityMythic
)

// CardRarities lists every rarity, lowest first.
var CardRarities = []CardRarity{RarityCommon, RarityRare, RarityEpic, RarityLegendary, RarityMythic}

// rarityPlays are the plays in 30 days each rarity is earned at.
var rarityPlays = [...]int{0, 3, 6, 12, 25}

// Name is the rarity's name.
func (r CardRarity) Name() string {
	return [...]string{"Common", "Rare", "Epic", "Legendary", "Mythic"}[r]
}

// Plays is how many plays in 30 days earn the rarity.
func (r CardRarity) Plays() int { return rarityPlays[r] }

// RarityOf is the rarity plays in 30 days earn.
func RarityOf(plays int) CardRarity {
	r := RarityCommon
	for next := RarityRare; next <= RarityMythic; next++ {
		if plays >= rarityPlays[next] {
			r = next
		}
	}
	return r
}

// ScoreOf is a song's score from its plays in 30 days, 100 to 999: each
// play counts for less than the one before, so a favourite climbs fast
// and the top stays hard to reach.
func ScoreOf(plays int) int {
	return 100 + int(899*(1-math.Exp(-float64(max(plays, 0))/12))+.5)
}

// CardGround is what a card stands on.
type CardGround uint8

const (
	// GroundGlow is the cover's colours flowing slowly.
	GroundGlow CardGround = iota
	// GroundCover is the cover itself, blurred and dimmed.
	GroundCover
	// GroundDark is near black with a little of the cover's tone.
	GroundDark
)

// CardGrounds lists every ground in picker order.
var CardGrounds = []CardGround{GroundGlow, GroundCover, GroundDark}

// Name is the ground as the picker shows it.
func (g CardGround) Name() string { return [...]string{"Cover colours", "Cover", "Dark"}[g] }

// CardLook is how a card is drawn: its look, the Holo card's finish and
// what it stands on.
type CardLook struct {
	Style  CardStyle
	Rarity CardRarity
	Ground CardGround
	// Preview works the foils out at a third of their fineness, for a card drawn
	// small and live; Hold leans the case to Yaw and Pitch in place of its
	// own slow lean, by how much (0 to 1).
	Preview          bool
	Hold, Yaw, Pitch float64
}

// lean is the case's yaw and pitch at t in the loop, as it is held.
func (k CardLook) lean(t float64) (yaw, pitch float64) {
	yaw, pitch = caseLean(t)
	return yaw + (k.Yaw-yaw)*k.Hold, pitch + (k.Pitch-pitch)*k.Hold
}

// fine is a texture's cell for this card: three times as coarse in a preview.
func (k CardLook) fine(cell int) int {
	if k.Preview {
		return cell * 3
	}
	return cell
}

// cardRows runs row for every y in h, spread over a few cores: the foils
// are worked out pixel by pixel for every frame.
func cardRows(h int, row func(y int)) {
	const crews = 4
	var wait sync.WaitGroup
	for crew := range crews {
		wait.Go(func() {
			for y := crew; y < h; y += crews {
				row(y)
			}
		})
	}
	wait.Wait()
}

// rowNoise starts a row's own run of noise, so rows can be worked out in
// any order and still come out the same in every frame.
func rowNoise(seed uint32, y int) uint32 {
	state := (seed ^ uint32(y+1)*2654435761) | 1
	for range 3 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
	}
	return state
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
	// blur is the cover blurred small, stretched for the Cover ground
	blur paint.ImageOp
	// lit is the cover lifted bright, for letters cut from it to read on
	// the dark ground whatever the cover's own light.
	lit paint.ImageOp
	// melt is the cover fading out toward its foot, and toward its right
	melt [2]paint.ImageOp
	glow *sprite
	// halo is a soft light of the cover's colour, behind a sung word
	halo *sprite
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
			a.glow = newSprite(cardGlow(blur))
			a.blur = paint.NewImageOp(blur)
		}
		a.lit = paint.NewImageOp(cardLit(nrgba(square)))
		a.melt = [2]paint.ImageOp{paint.NewImageOp(cardMelt(nrgba(square), false)), paint.NewImageOp(cardMelt(nrgba(square), true))}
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
	a.halo = newSprite(softDot(cardTint(a, .72), 64))
	return a
}

// CardCoverSource is a cover as NewCardArt takes it, square and at the size
// it draws.
func CardCoverSource(cover image.Image) *image.NRGBA { return nrgba(art.Square(cover, 1024)) }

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
	cardRows(src.Rect.Dy(), func(y int) {
		for i := y * src.Stride; i < y*src.Stride+src.Rect.Dx()*4; i += 4 {
			c := colorToOKLCH(color.NRGBA{R: src.Pix[i], G: src.Pix[i+1], B: src.Pix[i+2], A: 255})
			c.L = .74 + .26*c.L
			c.C = min(c.C*.55, .08)
			lit := oklchToColor(c)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = lit.R, lit.G, lit.B, 255
		}
	})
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
var cardShadow = func() *sprite {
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
	return newSprite(out)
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

var cardSpeck = newSprite(softDot(color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, 32))

// cardFrame is one card's canvas: its size, where the apps leave it
// clear, its type, and when in the loop it is.
type cardFrame struct {
	size image.Point
	safe image.Rectangle
	ty   cardType
	// t is the moment as a turn of the loop, 0 to 1; song is the same
	// moment in seconds into the song.
	t    float64
	at   time.Duration
	song float64
	seed float64
	look CardLook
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
func DrawCard(gtx layout.Context, th *Theme, lk CardLook, format CardFormat, song CardSong, a *CardArt, at time.Duration) {
	spec := cardFormatSpecs[format]
	size := spec.size
	// parts measure themselves, so nothing is stretched to the card
	gtx.Constraints = layout.Constraints{Max: size}
	defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	f := cardFrame{
		size: size,
		safe: image.Rect(spec.safe[0], spec.safe[1], size.X-spec.safe[2], size.Y-spec.safe[3]),
		ty:   newCardType(th, spec.scale),
		t:    float64(at%song.turn()) / float64(song.turn()),
		at:   at, seed: song.seed(), look: lk,
		song: song.Position + at.Seconds(),
	}
	song.Lines = cardTimes(song.Lines)
	if song.Spectrum != nil {
		f.bands = song.Spectrum(at)
	}
	if len(f.bands) == 0 {
		f.bands = cardBeat(f)
	}
	drawCardGround(gtx, f, a)
	switch lk.Style {
	case CardLyrics:
		drawCardLyrics(gtx, th, f, song, a)
	case CardWords:
		drawCardWords(gtx, th, f, song, a)
	case CardTyped:
		drawCardTyped(gtx, th, f, song, a)
	case CardCover:
		drawCardCover(gtx, th, f, song, a)
	case CardSticker:
		drawCardSticker(gtx, th, f, song, a)
	default:
		drawCardHolo(gtx, th, f, song, a)
	}
	drawCardGrain(gtx, f)
}

// drawCardGround lays the card's ground as its look asks: the cover's
// colours flowing, the cover itself blurred, or dark.
func drawCardGround(gtx layout.Context, f cardFrame, a *CardArt) {
	full := image.Rectangle{Max: f.size}
	switch f.look.Ground {
	case GroundCover:
		if a.blur.Size().X > 0 {
			// the cover overfills the card, breathing a few percent once a loop
			side := float64(max(f.size.X, f.size.Y)) * (1.12 + .03*math.Sin(2*math.Pi*f.t))
			c := image.Pt(f.size.X/2, f.size.Y/2)
			blit(gtx, a.blur, image.Rect(c.X-int(side/2), c.Y-int(side/2), c.X+int(side/2), c.Y+int(side/2)), 1)
			paint.FillShape(gtx.Ops, palette.WithAlpha(a.Deep, .72), clip.Rect(full).Op())
			shed(gtx, cardVignette, full, .85)
			return
		}
		fallthrough
	case GroundDark:
		paint.FillShape(gtx.Ops, a.Deep, clip.Rect(full).Op())
		shed(gtx, a.glow, image.Rect(-f.size.X/2, -f.size.Y/3, f.size.X*3/2, f.size.Y*2/3), .14)
		shed(gtx, cardVignette, full, 1)
		return
	}
	drawCardFlow(gtx, f, a)
}

// cardVignette darkens toward the rim, stretched over the whole card.
var cardVignette = func() *sprite {
	const size = 64
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			u, v := (float64(x)+.5)/size-.5, (float64(y)+.5)/size-.5
			a := .75 * smoothstep(.3, .75, math.Hypot(u, v))
			out.Pix[(y*size+x)*4+3] = uint8(255 * a)
		}
	}
	return newSprite(out)
}()

// drawCardFlow floods the card with a slow liquid of the cover's colours:
// each swatch a light drifting on its own closed path, mixed into the deep
// tone and darkened toward the rim. It is worked out small and stretched,
// which a field this soft never shows.
func drawCardFlow(gtx layout.Context, f cardFrame, a *CardArt) {
	cell := f.look.fine(15)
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
			x: .5 + .3*math.Sin(fx*turn+p),
			y: aspect * (.5 + .28*math.Cos(fy*turn+p*1.7)),
			r: .34 + .08*float64(i%3),
		}
	}
	deep := linearOf(a.Deep)
	swatches := make([][3]float64, len(a.swatches))
	for i, c := range a.swatches {
		swatches[i] = linearOf(c)
	}
	cardRows(h, func(y int) {
		for x := range w {
			u, v := (float64(x)+.5)/float64(w), (float64(y)+.5)/float64(w)
			// a gentle warp, so the lights melt rather than sit as discs
			u += .02 * math.Sin(v*7+turn)
			v += .02 * math.Cos(u*6-turn)
			sum, weight := [3]float64{deep[0] * .5, deep[1] * .5, deep[2] * .5}, .5
			for i, l := range lights {
				d := ((u-l.x)*(u-l.x) + (v-l.y)*(v-l.y)) / (l.r * l.r)
				k := falloff(d * 1.6)
				sum[0], sum[1], sum[2] = sum[0]+swatches[i][0]*k, sum[1]+swatches[i][1]*k, sum[2]+swatches[i][2]*k
				weight += k
			}
			rim := math.Hypot((u-.5)*1.6, (float64(y)/float64(h)-.5)*1.25)
			dim := 1 - .7*smoothstep(.35, 1, rim)
			at := y*img.Stride + x*4
			for c := range 3 {
				img.Pix[at+c] = srgbOf[int(min(max(sum[c]/weight*dim, 0), 1)*4095)]
			}
			img.Pix[at+3] = 255
		}
	})
	blit(gtx, paint.NewImageOp(img), image.Rectangle{Max: f.size}, 1)
}

func linearOf(c color.NRGBA) [3]float64 {
	return [3]float64{srgbToLinear(float64(c.R) / 255), srgbToLinear(float64(c.G) / 255), srgbToLinear(float64(c.B) / 255)}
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
		shed(gtx, cardSpeck, image.Rectangle{Min: at, Max: at}.Inset(-int(r*2.2)), alpha*fade)
	}
}

// cardStreak is a band of light, brightest down its middle.
var cardStreak = func() *sprite {
	const w = 64
	out := image.NewRGBA(image.Rect(0, 0, w, 1))
	for x := range w {
		d := (float64(x) + .5 - w/2) / (w / 2)
		a := uint8(255 * .4 * math.Exp(-d*d*5))
		out.Pix[x*4], out.Pix[x*4+1], out.Pix[x*4+2], out.Pix[x*4+3] = a, a, a, a
	}
	return newSprite(out)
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

// paintAll paints ink over the whole clip.
func paintAll(gtx layout.Context, ink color.NRGBA) {
	paint.ColorOp{Color: ink}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// cardClocks are the song's two times: where it is at this moment of the
// card, running, and how long it is; none when its length is unknown.
func cardClocks(gtx layout.Context, th *Theme, f cardFrame, song CardSong, style libtheme.TextStyle) [2]cardBlock {
	if song.Duration <= 0 {
		return [2]cardBlock{}
	}
	return [2]cardBlock{
		record(gtx, cardLabel(th, style, cardInk(.66), 1, text.Start, clock(min(f.song, song.Duration)))),
		record(gtx, cardLabel(th, style, cardInk(.66), 1, text.Start, clock(song.Duration))),
	}
}

// drawCardSignature draws the song's signature across r: n bars of a
// shape only this song has, moving with its music, lows in the middle and
// highs at the ends, lit up to where it is playing, between its times.
func drawCardSignature(gtx layout.Context, f cardFrame, song CardSong, lit color.NRGBA, r image.Rectangle, times [2]cardBlock, gap, n int) {
	if times[0].size.X > 0 {
		place(gtx, times[0], image.Pt(r.Min.X, r.Min.Y+(r.Dy()-times[0].size.Y)/2))
		place(gtx, times[1], image.Pt(r.Max.X-times[1].size.X, r.Min.Y+(r.Dy()-times[1].size.Y)/2))
		r.Min.X += times[0].size.X + gap
		r.Max.X -= times[1].size.X + gap
	}
	played := .38
	if song.Duration > 0 {
		played = min(max(f.song/song.Duration, 0), 1)
	}
	pitch := float64(r.Dx()) / float64(n)
	bar := max(int(pitch*.55), 2)
	mid := (r.Min.Y + r.Max.Y) / 2
	for i := range n {
		fi := float64(i)
		shape := math.Abs(math.Sin(fi*1.7+f.seed*50) * math.Sin(fi*.43+f.seed*13))
		at := fi / float64(n)
		music := cardLevel(f, math.Abs(2*at-1))
		level := .1 + .9*music*(.55+.45*shape)
		ink := palette.WithAlpha(lit, .28)
		if at <= played {
			ink = lit
		}
		h := max(int(level*float64(r.Dy())), bar)
		x := r.Min.X + int(pitch*fi)
		paint.FillShape(gtx.Ops, ink, clip.UniformRRect(image.Rect(x, mid-h/2, x+bar, mid+h/2), bar/2).Op(gtx.Ops))
	}
	head := r.Min.X + int(played*float64(r.Dx()))
	dot := r.Dy() / 5
	shed(gtx, cardSpeck, image.Rect(head-dot*3, mid-dot*3, head+dot*3, mid+dot*3), .7)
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

// sprite is a small soft picture drawn at many strengths. Every opacity
// pushed is a layer the GPU draws apart and lays back, and a card has
// dozens; a sprite keeps a fainter copy of itself for each strength instead.
type sprite struct {
	source *image.RGBA
	mu     sync.Mutex
	faded  [spriteSteps + 1]paint.ImageOp
}

const spriteSteps = 64

func newSprite(source *image.RGBA) *sprite { return &sprite{source: source} }

func (s *sprite) at(opacity float32) paint.ImageOp {
	step := int(min(max(opacity, 0), 1)*spriteSteps + .5)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.faded[step].Size().X == 0 {
		out := image.NewRGBA(s.source.Rect)
		for i, v := range s.source.Pix {
			out.Pix[i] = uint8((int(v)*step + spriteSteps/2) / spriteSteps)
		}
		s.faded[step] = paint.NewImageOp(out)
	}
	return s.faded[step]
}

// shed draws a sprite stretched over rect at opacity.
func shed(gtx layout.Context, s *sprite, rect image.Rectangle, opacity float32) {
	if s != nil && opacity > .5/spriteSteps {
		blit(gtx, s.at(opacity), rect, 1)
	}
}

// falloff is e to the -x, from a table: the foils and the ground take it
// several times for every pixel of every frame.
func falloff(x float64) float64 {
	i := int(x * (falloffSteps / falloffEnd))
	if i >= falloffSteps {
		return 0
	}
	return falloffs[i]
}

const falloffSteps, falloffEnd = 8192, 12

var falloffs = func() (out [falloffSteps]float64) {
	for i := range out {
		out[i] = math.Exp(-(float64(i) + .5) * falloffEnd / falloffSteps)
	}
	return out
}()

// wave is the sine of a number of whole turns, from a table.
func wave(turns float64) float64 {
	return waves[int((turns-math.Floor(turns))*waveSteps)&(waveSteps-1)]
}

const waveSteps = 4096

var waves = func() (out [waveSteps]float64) {
	for i := range out {
		out[i] = math.Sin(2 * math.Pi * (float64(i) + .5) / waveSteps)
	}
	return out
}()

// blit draws an image stretched over rect at opacity.
func blit(gtx layout.Context, img paint.ImageOp, rect image.Rectangle, opacity float32) {
	if img.Size().X == 0 || rect.Empty() || opacity <= 0 {
		return
	}
	if opacity < 1 {
		// each opacity is a layer of its own on the GPU
		defer paint.PushOpacity(gtx.Ops, opacity).Pop()
	}
	stack := op.Offset(rect.Min).Push(gtx.Ops)
	cell := gtx
	cell.Constraints = layout.Exact(rect.Size())
	widget.Image{Src: img, Fit: widget.Fill, Scale: 1}.Layout(cell)
	stack.Pop()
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
