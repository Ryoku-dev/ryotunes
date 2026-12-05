package look

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"time"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
)

// Lightfall rains streaks of light down a curved field: the reactbits
// Lightfall motion ported to Gio. A hot head rides a fading tail, the
// lanes bend on a slow sine like the shader's tunnel, and a soft crown
// glows at the top. Every sprite is prerendered once per size, scale and
// ink pair, so a frame costs two blits per lane and nothing else. The
// loop is passive; reduced motion draws one settled frame and stops
// asking for frames.
type Lightfall struct {
	key     lightfallKey
	started time.Time
	lanes   []lightfallLane
	head    [2]paint.ImageOp
	tail    [2]paint.ImageOp
	crown   paint.ImageOp
}

type lightfallKey struct {
	width, height int
	scale         float32
	inkA, inkB    color.NRGBA
}

// lightfallLane is one fall column: where it stands, how fast and far it
// runs, how much it bends, which ink it carries. The numbers come from a
// scramble hash of the lane index, like the shader: deterministic per
// width, never random between frames.
type lightfallLane struct {
	x     float32
	speed float32
	phase float32
	bend  float32
	hue   int
	twink float32
}

const (
	lightfallSpacing unit.Dp = 74
	lightfallTail    unit.Dp = 120
	lightfallHeadDp  unit.Dp = 17
	lightfallSpeed   float32 = 34  // dp per second at the base rate
	lightfallBend    unit.Dp = 10  // the lane's sideways swing
	lightfallCrown   unit.Dp = 300 // the top glow's spread
)

// sprite pixel sizes: the head glow, and the tail's thin streak.
const (
	lightfallHeadPx    = 32
	lightfallTailPx    = 6
	lightfallTailLenPx = 64
)

// Layout rains over bounds. The inks come from the theme: the accent for
// the hot lanes, a quiet fg2 for the rest.
func (l *Lightfall) Layout(gtx layout.Context, th *Theme, bounds image.Rectangle) layout.Dimensions {
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return layout.Dimensions{}
	}
	inkA, inkB := th.Accent.Fill, th.R.Fg
	key := lightfallKey{width: bounds.Dx(), height: bounds.Dy(), scale: gtx.Metric.PxPerDp, inkA: inkA, inkB: inkB}
	if key != l.key {
		l.build(gtx, key)
		l.started = time.Time{}
	}
	if !anim.Reduced() {
		gtx.Execute(op.InvalidateCmd{})
	}
	if l.started.IsZero() {
		l.started = gtx.Now
	}
	clock := float32(gtx.Now.Sub(l.started).Seconds())
	if anim.Reduced() {
		clock = 7 // a fixed settled frame: motion stands, no wakeups
	}
	area := clip.Rect(bounds).Push(gtx.Ops)
	defer area.Pop()

	l.paintCrown(gtx, bounds)

	height := float32(bounds.Dy())
	span := height + float32(gtx.Dp(lightfallTail))
	for _, lane := range l.lanes {
		travel := (lane.speed*lightfallSpeed)*clock + lane.phase*span
		travel = mod(travel, span)
		y := float32(bounds.Dy()) - travel
		drift := lane.bend * float32(math.Sin(float64(y)/float64(max(height, 1))*2*math.Pi+float64(lane.phase)*6))
		x := float32(bounds.Min.X) + lane.x + drift
		twinkle := 1 - .26*(1+float32(math.Sin(float64(clock)*2.2+float64(lane.twink))))/2
		alpha := float32(.9)
		if lane.hue == 1 {
			alpha = .5
		}
		alpha *= twinkle
		l.paintStreak(gtx, lane.hue, x, y, float32(gtx.Dp(lightfallHeadDp)), float32(gtx.Dp(lightfallTail)), alpha)
	}
	return layout.Dimensions{Size: bounds.Size()}
}

// build prerenders the sprites for this size and inks and lays the lanes
// out across the width.
func (l *Lightfall) build(gtx layout.Context, key lightfallKey) {
	l.key = key
	l.head[0] = paint.NewImageOp(glowSprite(key.inkA, lightfallHeadPx, 3))
	l.head[1] = paint.NewImageOp(glowSprite(key.inkB, lightfallHeadPx, 3))
	l.tail[0] = paint.NewImageOp(tailSprite(key.inkA, lightfallTailPx, lightfallTailLenPx))
	l.tail[1] = paint.NewImageOp(tailSprite(key.inkB, lightfallTailPx, lightfallTailLenPx))
	l.crown = paint.NewImageOp(crownSprite(key.inkA, 96, 48))

	l.lanes = l.lanes[:0]
	spacing := gtx.Dp(lightfallSpacing)
	if spacing <= 0 {
		spacing = 1
	}
	count := max(1, key.width/spacing)
	for index := range count {
		seed := scramble(uint32(index) + 7919)
		next := scramble(seed)
		lane := lightfallLane{
			x:     float32(index*spacing+spacing/2) + (frac(next)-.5)*float32(spacing)*.5,
			speed: .7 + frac(seed)*.6,
			phase: frac(next),
			bend:  float32(gtx.Dp(lightfallBend)) * (frac(seed>>8) - .5) * 2,
			hue:   int(frac(seed>>16) * 2),
			twink: frac(seed>>4) * 6.283185,
		}
		if lane.hue > 1 {
			lane.hue = 1
		}
		l.lanes = append(l.lanes, lane)
	}
}

// paintStreak blits one lane's tail and head: the tail hangs above the
// head and fades upward, the head is the glow.
func (l *Lightfall) paintStreak(gtx layout.Context, hue int, x, y, head, tail, alpha float32) {
	opacity := paint.PushOpacity(gtx.Ops, alpha)
	tw, th := head*.6, tail
	// place first, then scale: the offset must not ride the scale
	move := op.Offset(image.Pt(int(x-tw/2), int(y-th))).Push(gtx.Ops)
	stack := op.Affine(f32Scale(tw/lightfallTailPx, th/lightfallTailLenPx)).Push(gtx.Ops)
	cell := gtx
	cell.Constraints = layout.Exact(image.Pt(lightfallTailPx, lightfallTailLenPx))
	widget.Image{Src: l.tail[hue]}.Layout(cell)
	stack.Pop()
	move.Pop()
	hw := head
	hmove := op.Offset(image.Pt(int(x-hw/2), int(y-hw/2))).Push(gtx.Ops)
	hstack := op.Affine(f32Scale(hw/lightfallHeadPx, hw/lightfallHeadPx)).Push(gtx.Ops)
	hcell := gtx
	hcell.Constraints = layout.Exact(image.Pt(lightfallHeadPx, lightfallHeadPx))
	widget.Image{Src: l.head[hue]}.Layout(hcell)
	hstack.Pop()
	hmove.Pop()
	opacity.Pop()
}

// paintCrown glows at the top centre, the shader's light source.
func (l *Lightfall) paintCrown(gtx layout.Context, bounds image.Rectangle) {
	spread := float32(gtx.Dp(lightfallCrown))
	move := op.Offset(image.Pt(int(float32(bounds.Dx())/2-spread/2), -int(spread/4))).Push(gtx.Ops)
	stack := op.Affine(f32Scale(spread/96, spread/48*.5)).Push(gtx.Ops)
	opacity := paint.PushOpacity(gtx.Ops, .26)
	ccell := gtx
	ccell.Constraints = layout.Exact(image.Pt(96, 48))
	widget.Image{Src: l.crown}.Layout(ccell)
	stack.Pop()
	move.Pop()
	opacity.Pop()
}

// glowSprite is a radial exp falloff, premultiplied with ink.
func glowSprite(ink color.NRGBA, size int, sigma float64) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	center := float64(size) / 2
	s := float64(size) / sigma
	for y := range size {
		for x := range size {
			dx, dy := float64(x)+.5-center, float64(y)+.5-center
			a := math.Exp(-(dx*dx + dy*dy) / (2 * s * s))
			setPremul(out, x, y, ink, a)
		}
	}
	return out
}

// tailSprite is a thin vertical streak: full at the foot (the head),
// fading up, softened sideways.
func tailSprite(ink color.NRGBA, width, height int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	center := float64(width) / 2
	for y := range height {
		up := float64(height-y-1) / float64(height)
		along := math.Exp(-up * 3.4)
		for x := range width {
			dx := (float64(x) + .5 - center) / center
			across := math.Exp(-dx * dx * 2.2)
			setPremul(out, x, y, ink, along*across)
		}
	}
	return out
}

// crownSprite is a wide soft half-glow for the top of the field.
func crownSprite(ink color.NRGBA, width, height int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	center := float64(width) / 2
	for y := range height {
		down := float64(y) / float64(height)
		fade := math.Exp(-down * 2.6)
		for x := range width {
			dx := (float64(x) + .5 - center) / center
			across := math.Exp(-dx * dx * 1.1)
			setPremul(out, x, y, ink, fade*across)
		}
	}
	return out
}

func setPremul(out *image.RGBA, x, y int, ink color.NRGBA, a float64) {
	if a <= 0 {
		return
	}
	if a > 1 {
		a = 1
	}
	alpha := uint32(a * 255)
	out.Set(x, y, color.NRGBA{
		R: uint8(uint32(ink.R) * alpha / 255),
		G: uint8(uint32(ink.G) * alpha / 255),
		B: uint8(uint32(ink.B) * alpha / 255),
		A: uint8(alpha),
	})
}

func f32Scale(sx, sy float32) f32.Affine2D {
	return f32.Affine2D{}.Scale(f32.Point{}, f32.Point{X: sx, Y: sy})
}

func scramble(x uint32) uint32 {
	x ^= x >> 16
	x *= 0x7feb352d
	x ^= x >> 15
	x *= 0x846ca68b
	x ^= x >> 16
	return x
}

func frac(x uint32) float32 {
	return float32(x&0xffff) / 65535
}

func mod(v, m float32) float32 {
	return v - m*float32(math.Floor(float64(v/m)))
}
