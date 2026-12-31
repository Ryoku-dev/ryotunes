package look

import (
	"image"
	"image/color"
	"math"

	"sync"
	"time"

	"gioui.org/f32"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
)

// Lightfall is the reactbits Lightfall background (DavidHDev/react-bits,
// src/content/Backgrounds/Lightfall) ported to Gio: the STREAKS fragment
// shader's tunnel raymarch and streak math, the four-level bloom pyramid
// of DOWNSAMPLE/BLUR, and COMPOSITE's tone map, top glow and grain, with
// the component's default settings (speed .3, streakCount 2, width .8,
// length 1, glow 1, density .6, twinkle .3, zoom 3, backgroundGlow .1,
// headGlow .6, depth .5, bloom .35).
//
// The whole scene is a pure function of one scalar clock, and the
// expensive half - the per-pixel raymarch of the curved tunnel, its
// theta, jacobian and per-lane seeds - never changes with the clock, so
// it is computed once per size and cached (lightfallScene). A frame only
// walks the cached lanes and re-solves the exponentials: two streak
// layers at a quarter-resolution field, which is milliseconds. Frames
// are rendered at most lightfallFPS a second into one reused image and
// blitted; reduced motion renders a single settled frame and stops.
//
// The mouse lens, hold-to-warp and intro are the component's interactive
// half; this is the passive loop, so touch stays 0, stretch 1 and
// presence 1, exactly as the component renders after its intro.
const (
	// the motion is slow (about three degrees a second at the default
	// speed), so ten frames a second read as continuous; the scene caps
	// keep one background render under a third of a core
	lightfallFPS   = 8
	lightfallScale = 3 // the field is rendered at a third and upscaled: a soft glow loses nothing
	lightfallMaxW  = 480
	lightfallMaxH  = 240
)

// component defaults, verbatim from Lightfall.jsx
const (
	lfSpeed        = .3
	lfStreakCount  = 2
	lfStreakWidth  = .8
	lfStreakLength = 1
	lfGlow         = 1
	lfDensity      = .6
	lfTwinkle      = .3
	lfZoom         = 3
	lfBackGlow     = .1
	lfHeadGlow     = .6
	lfDepth        = .5
	lkBloom        = .35
)

// shader constants, verbatim from the STREAKS source
const (
	lfTAU       = 6.28318530718
	lfSpacing   = .005
	lfCamX      = 0.0
	lfCamY      = -0.8888889
	lfCamZ      = -0.2222222
	lfEncodeInv = 4 // RGBA8 encode is .25, decode its inverse
)

// Lightfall rains over a field. Colours come from the theme: white and
// the accent for the streaks (the component's palette slot), the accent
// again for the top glow (its backgroundGlow).
type Lightfall struct {
	mu        sync.Mutex
	key       lightfallKey
	scene     *lightfallScene
	pixels    []float64 // rgb working buffer, reused
	bloomBuf  [][]float64
	op        paint.ImageOp
	lastFrame *image.RGBA
	pinged    time.Time
	ready     bool
	building  bool
	gen       uint64
	bufs      *lightfallBufs
	started   time.Time
	white     [3]float64
	accent    [3]float64
	top       [3]float64
}

// lightfallBufs are the frame scratch buffers, allocated once per scene
// and reused by the render goroutine; only the output image is fresh
// each frame, because Gio caches texture uploads per image.
type lightfallBufs struct {
	pixels []float64
	halo   []float64
	down   [][]float64
	tmp    [][]float64
	sizes  [][2]int
}

type lightfallKey struct {
	width, height int
	scale         float32
	accent        color.NRGBA
	fg            color.NRGBA
}

// lightfallScene is the cached per-pixel geometry: everything the shader
// computes before uPhase enters.
type lightfallScene struct {
	w, h int
	// per pixel
	theta     []float64
	along     []float64
	skew      []float64
	spacing   []float64
	halfWidth []float64
	headRad   []float64
	headReach []float64
	fogDetail []float64 // fog * detail, premultiplied
	hitX      []float64
	// per pixel, per streak layer (lane): the column math is static too
	// per pixel, per lane
	laneAcross []float64
	laneHue    []float64
	laneMult   []float64
	laneOffset []float64
	laneEdge   []float64 // weight's spacing falloff divisor input
	rings      float64
	period     float64
}

// Layout rains over bounds, blitting the latest rendered frame.
func (l *Lightfall) Layout(gtx layout.Context, th *Theme, bounds image.Rectangle) layout.Dimensions {
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return layout.Dimensions{}
	}
	// measurement passes hand the same field slightly different bounds
	// every frame; the scene is quantized to 16 px steps so a pass does
	// not rebuild the whole tunnel, and a real resize rebuilds at most
	// once per quarter second
	// the scene keeps a fixed two-to-one aspect regardless of the field:
	// it is a soft glow, the blit stretches it, and a key that followed
	// the field height would rebuild the whole tunnel on every
	// measurement pass the scroll makes
	w := min(max(16, bounds.Dx()/lightfallScale), lightfallMaxW)
	key := lightfallKey{
		width:  w - w%16,
		height: min(lightfallMaxH, max(16, (w/2)/16*16)),
		scale:  gtx.Metric.PxPerDp,
		accent: th.Accent.Fill,
		fg:     th.R.Fg,
	}
	if key != l.key {
		l.key = key
		l.reset(key)
		l.build(key)
	}
	if l.started.IsZero() {
		l.started = gtx.Now
	}
	if anim.Reduced() {
		if !l.ready {
			l.renderOnce()
		}
	} else {
		l.mu.Lock()
		l.pinged = gtx.Now
		l.mu.Unlock()
		// ask for the next weather frame on the ticker's own beat: an
		// unconditional invalidate would drag the whole window to sixty
		// layouts a second for a ten-frame glow
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / lightfallFPS)})
	}
	l.mu.Lock()
	ready := l.ready
	imageOp := l.op
	l.mu.Unlock()
	if !ready {
		return layout.Dimensions{}
	}
	move := op.Offset(bounds.Min).Push(gtx.Ops)
	stack := op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Point{
		X: float32(bounds.Dx()) / float32(l.key.width),
		Y: float32(bounds.Dy()) / float32(l.key.height),
	})).Push(gtx.Ops)
	imageOp.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	stack.Pop()
	move.Pop()
	return layout.Dimensions{Size: bounds.Size()}
}

// reset drops the cache; the scene build follows synchronously, once per
// size and palette. The trace is a few tens of ms and the slab unfolds
// over 260 ms anyway, so the first rained frame costs nothing visible.
func (l *Lightfall) reset(key lightfallKey) {
	l.mu.Lock()
	l.ready = false
	l.scene = nil
	l.building = true
	l.started = time.Time{}
	l.mu.Unlock()
	l.white = [3]float64{1, 1, 1}
	l.accent = linear(key.accent)
	l.top = l.accent
}

func linear(c color.NRGBA) [3]float64 {
	// the component feeds colours through toLinear: channel squared
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	return [3]float64{r * r, g * g, b * b}
}

// build computes the cached scene, then the first frame.
func (l *Lightfall) build(key lightfallKey) {
	s := &lightfallScene{}
	s.w, s.h = key.width, key.height
	s.rings = math.Max(1, math.Floor(lfTAU*math.Max(lfDensity, .05)+.5))
	s.period = lfTAU / s.rings
	n := s.w * s.h
	s.theta = make([]float64, n)
	s.along = make([]float64, n)
	s.skew = make([]float64, n)
	s.spacing = make([]float64, n)
	s.halfWidth = make([]float64, n)
	s.headRad = make([]float64, n)
	s.headReach = make([]float64, n)
	s.fogDetail = make([]float64, n)
	s.hitX = make([]float64, n)
	lanes := lfStreakCount
	s.laneAcross = make([]float64, n*lanes)
	s.laneHue = make([]float64, n*lanes)
	s.laneMult = make([]float64, n*lanes)
	s.laneOffset = make([]float64, n*lanes)
	s.laneEdge = make([]float64, n*lanes)

	workers := 4
	chunk := (s.h + workers - 1) / workers
	var wg sync.WaitGroup
	for part := range workers {
		from, to := part*chunk, min((part+1)*chunk, s.h)
		if from >= to {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for y := from; y < to; y++ {
				for x := range s.w {
					s.trace(y*s.w+x, x, y)
				}
			}
		}()
	}
	wg.Wait()

	bufs := &lightfallBufs{
		pixels: make([]float64, n*3),
		halo:   make([]float64, n*3),
	}
	sourceW, sourceH := s.w, s.h
	for range 4 {
		sourceW, sourceH = max(1, sourceW/2), max(1, sourceH/2)
		bufs.sizes = append(bufs.sizes, [2]int{sourceW, sourceH})
		bufs.down = append(bufs.down, make([]float64, sourceW*sourceH*3))
		bufs.tmp = append(bufs.tmp, make([]float64, sourceW*sourceH*3))
	}
	l.mu.Lock()
	l.scene = s
	l.bufs = bufs
	l.building = false
	l.gen++
	gen := l.gen
	l.mu.Unlock()
	if anim.Reduced() {
		l.renderOnce()
		return
	}
	// the render loop lives off the UI thread: scrolling and clicking
	// never pay for the raymarch, they only blit the newest frame
	go func() {
		interval := time.Second / lightfallFPS
		tick := time.NewTicker(interval)
		defer tick.Stop()
		start := time.Now()
		for range tick.C {
			l.mu.Lock()
			current := l.gen == gen && !l.building
			fresh := !l.pinged.IsZero() && time.Since(l.pinged) < time.Second
			l.mu.Unlock()
			if !current {
				return
			}
			if !fresh {
				// a hidden or idle window stops the weather entirely
				continue
			}
			l.renderAt(float64(time.Since(start)) * .1 * lfSpeed / float64(time.Second))
		}
	}()
}

// renderOnce paints a single settled frame for reduced motion.
func (l *Lightfall) renderOnce() {
	l.mu.Lock()
	ready := l.ready
	l.mu.Unlock()
	if ready {
		return
	}
	l.renderAt(0)
}

// trace is the STREAKS shader up to (but not including) uPhase: the
// screen mapping, the cube raymarch, the jacobian and the per-lane
// column math, with the mouse lens off (warp = identity).
func (s *lightfallScene) trace(i, px, py int) {
	// gl_FragCoord.y points up; image rows point down
	fx, fy := float64(px)+.5, float64(s.h)-float64(py)-.5
	sx := (2*fx - float64(s.w)) / float64(s.w)
	sy := (2*fy - float64(s.h)) / float64(s.w)
	dx, dy, dz := sx, sy, float64(lfZoom)

	// exits and Newton on |h|^4 = 1, verbatim
	ex := (1 - lfCamX*sign(dx)) / maxAbs(dx, 1e-6)
	ey := (1 - lfCamY*sign(dy)) / maxAbs(dy, 1e-6)
	ez := (1 - lfCamZ*sign(dz)) / maxAbs(dz, 1e-6)
	u := min(ex, min(ey, ez))
	for range 5 {
		hx := lfCamX + u*dx
		hy := lfCamY + u*dy
		hz := lfCamZ + u*dz
		h2x, h2y, h2z := hx*hx, hy*hy, hz*hz
		dot := h2x*h2x + h2y*h2y + h2z*h2z - 1
		deriv := 4 * (dx*h2x*hx + dy*h2y*hy + dz*h2z*hz)
		if deriv == 0 {
			break
		}
		u -= dot / deriv
	}
	hx := lfCamX + u*dx
	hy := lfCamY + u*dy
	hz := lfCamZ + u*dz
	nx, ny, nz := hx*hx*hx, hy*hy*hy, hz*hz*hz
	facing := nx*dx + ny*dy + nz*dz
	stepXx := u * (1 - dx*(nx/facing))
	stepYy := u * (1 - dy*(ny/facing))
	stepXz := u * (0 - dz*(nx/facing))
	stepYz := u * (1 - dz*(ny/facing))
	ring := hy*hy + hz*hz
	theta := math.Atan2(hz, hy)

	j00 := stepXx * (2 / float64(s.w))
	j01 := ((hy*stepXz - hz*stepYy) / max(ring, 1e-12)) * (2 / float64(s.w))
	j10 := stepYy * (2 / float64(s.w))
	j11 := ((hy*stepYz - hz*stepXx) / max(ring, 1e-12)) * (2 / float64(s.w))
	// mat2(a,b,c,d) in GLSL is columns (a,b),(c,d): gradX=(j00,j10), gradTheta=(j01,j11)
	gx := math.Hypot(j00, j10)
	det := math.Abs(j00*j11 - j01*j10)
	scale := max(gx, 1e-8)
	det = max(det, 1e-12)
	along := scale / det
	skew := (j00*j01 + j10*j11) / det
	spacing := lfSpacing / scale
	detail := smoothstep(1.6, 3.2, spacing)
	dirLen := math.Sqrt(dx*dx + dy*dy + dz*dz)
	fog := math.Exp(-max(u*dirLen-.6, 0) * 1.6 * lfDepth)

	s.theta[i] = theta
	s.along[i] = along
	s.skew[i] = skew
	s.spacing[i] = spacing
	s.fogDetail[i] = fog * detail
	s.hitX[i] = hx
	if detail <= 0 {
		s.halfWidth[i] = 0
		return
	}
	halfWidth := min(lfStreakWidth*5e-4/scale, .2*spacing)
	headRadius := min(2*lfStreakWidth*5e-4/scale, .35*spacing)
	s.halfWidth[i] = halfWidth
	s.headRad[i] = headRadius
	s.headReach[i] = 4 * max(.6*headRadius, .7)

	for layer := range lfStreakCount {
		x := hx + float64(layer)*lfSpacing/8
		nearest := math.Floor(x/lfSpacing + .5)
		// uColumns = 1 (streakWidth .8 <= 1): only k = 0, so the side
		// branch of the shader never fires at the default width
		column := nearest
		j := i*lfStreakCount + layer
		s.laneAcross[j] = (x - column*lfSpacing) / scale
		seed := scramble(uint32(int(column)+65536) + uint32(layer)*0x9e3779b9)
		next := scramble(seed)
		hue := unit16(seed >> 16)
		s.laneHue[j] = hue
		s.laneMult[j] = 1 + math.Floor(unit16(seed)*16)/16
		s.laneOffset[j] = unit16(next) * s.period
		s.laneEdge[j] = math.Abs(s.laneAcross[j]) / spacing
	}
}

// render walks the cached scene for the current clock, tone maps, blooms
// and writes the output image.
func (l *Lightfall) renderAt(clock float64) {
	l.mu.Lock()
	s, bufs := l.scene, l.bufs
	if s == nil || l.building {
		l.mu.Unlock()
		return
	}
	buf := bufs.pixels
	out := image.NewRGBA(image.Rect(0, 0, s.w, s.h)) // fresh: Gio caches uploads per image
	l.mu.Unlock()
	phase := math.Mod(clock+9, 16*s.period)
	twinkleClock := math.Mod(clock+9, lfTAU)
	colors := [2][3]float64{l.white, l.accent}

	pixelWork := func(from, to int) {
		for i := from; i < to; i++ {
			total := [3]float64{}
			if s.halfWidth[i] > 0 || s.fogDetail[i] > 0 {
				for layer := range lfStreakCount {
					j := i*lfStreakCount + layer
					across := s.laneAcross[j]
					hue := s.laneHue[j]
					delta := s.theta[i] - phase*s.laneMult[j] - s.laneOffset[j]
					delta -= s.period * math.Floor(delta/s.period+.5)
					ahead := delta*s.along[i] - across*s.skew[i]
					if math.Abs(ahead) > s.headReach[i] && (delta > 0 || -delta*lfTail() > 3.2) {
						continue
					}
					behind := max(-delta, 0)
					fall := math.Exp(-lfTail()*behind) *
						(1 - smoothstep(.5, .95, behind/(.5*s.period)))
					fall *= 1 - smoothstep(1.2, 3.2, lfTail()*behind)
					reach := math.Hypot(across, ahead)
					trail := stroke(boolSelect(ahead > 0, reach, math.Abs(across)),
						s.halfWidth[i]*mix(.4, 1, fall)) * fall
					glint := orb(reach, s.headRad[i]) * 3
					weight := mix(1.5, 1+math.Sin(twinkleClock+7*hue+4), lfTwinkle)
					weight *= 1 - smoothstep(.72, 1, s.laneEdge[j])
					c := colors[min(int(hue*2), 1)]
					hot := [3]float64{
						mix(c[0], 1, lfHeadGlow),
						mix(c[1], 1, lfHeadGlow),
						mix(c[2], 1, lfHeadGlow),
					}
					for ch := range 3 {
						total[ch] += (trail*c[ch] + glint*hot[ch]) * weight
					}
				}
			}
			fd := s.fogDetail[i]
			k := i * 3
			for ch := range 3 {
				buf[k+ch] = total[ch] * fd * .25 // uEncode
			}
		}
	}
	workers := 4
	n := s.w * s.h
	chunk := (n + workers - 1) / workers
	var wg sync.WaitGroup
	for part := range workers {
		from, to := part*chunk, min((part+1)*chunk, n)
		if from >= to {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			pixelWork(from, to)
		}()
	}
	wg.Wait()

	l.bloom(buf, s, bufs)
	l.compose(buf, s, out)

	l.mu.Lock()
	l.op = paint.NewImageOp(out)
	l.lastFrame = out
	l.ready = true
	l.mu.Unlock()
}

// lfTail: the shader's uTail with stretch settled at 1 (intro done).
func lfTail() float64 { return 19 / lfStreakLength }

// bloom runs the component's four levels of downsample + separable blur
// and returns the summed halos into halo (per-pixel rgb, reused).
func (l *Lightfall) bloom(buf []float64, s *lightfallScene, bufs *lightfallBufs) {
	source := buf
	sourceW, sourceH := s.w, s.h
	halo := bufs.halo
	for at := range halo {
		halo[at] = 0
	}
	weights := [4]float64{.42, .3, .18, .1}
	for index, size := range bufs.sizes {
		down := bufs.down[index]
		tmp := bufs.tmp[index]
		// DOWNSAMPLE: four diagonal taps, *0.25, clamped at 4*.25=1
		for y := range size[1] {
			for x := range size[0] {
				sx := (float64(x) + .5) * float64(sourceW) / float64(size[0])
				sy := (float64(y) + .5) * float64(sourceH) / float64(size[1])
				tx := 1 / float64(sourceW)
				ty := 1 / float64(sourceH)
				at := func(fx, fy float64, ch int) float64 {
					ix := int(math.Round(fx*float64(sourceW) - .5))
					iy := int(math.Round(fy*float64(sourceH) - .5))
					if ix < 0 || iy < 0 || ix >= sourceW || iy >= sourceH {
						return 0
					}
					return source[(iy*sourceW+ix)*3+ch]
				}
				k := (y*size[0] + x) * 3
				for ch := range 3 {
					v := at(sx-tx, sy-ty, ch) + at(sx+tx, sy+ty, ch) +
						at(sx+tx, sy-ty, ch) + at(sx-tx, sy+ty, ch)
					down[k+ch] = min(v*.25, 1)
				}
			}
		}
		// BLUR horizontal then vertical, the shader's five-tap weights
		blur1D(down, tmp, size[0], size[1], true)
		blur1D(tmp, down, size[0], size[1], false)
		// accumulate at full res (linear upscale), weighted
		for y := range s.h {
			fy := (float64(y) + .5) * float64(size[1]) / float64(s.h)
			y0 := min(max(int(fy-.5), 0), size[1]-1)
			for x := range s.w {
				fx := (float64(x) + .5) * float64(size[0]) / float64(s.w)
				x0 := min(max(int(fx-.5), 0), size[0]-1)
				k := (y0*size[0] + x0) * 3
				o := (y*s.w + x) * 3
				for ch := range 3 {
					halo[o+ch] += down[k+ch] * weights[index]
				}
			}
		}
		source, sourceW, sourceH = down, size[0], size[1]
	}
	for i := range s.w * s.h * 3 {
		buf[i] += halo[i] * lkBloom
	}
}

// blur1D is the shader's five-tap gaussian along one axis. A tap that would
// leave the field reads the centre instead. It runs for every pixel of every
// level, so it walks the axis itself and works no position out by dividing.
func blur1D(src, dst []float64, w, h int, horizontal bool) {
	length, lines, step, stride := w, h, 3, w*3
	if !horizontal {
		length, lines, step, stride = h, w, w*3, 3
	}
	for line := range lines {
		for at := range length {
			base := line*stride + at*step
			tap := func(off int) int {
				if n := at + off; n < 0 || n >= length {
					return base
				}
				return base + off*step
			}
			p1, m1, p3, m3, p5, m5 := tap(1), tap(-1), tap(3), tap(-3), tap(5), tap(-5)
			for ch := range 3 {
				v := src[base+ch] * .181862
				v += (src[p1+ch] + src[m1+ch]) * .284316
				v += (src[p3+ch] + src[m3+ch]) * .106598
				v += (src[p5+ch] + src[m5+ch]) * .018156
				dst[base+ch] = v
			}
		}
	}
}

// compose is COMPOSITE: halos already added, glow, top glow, tone map,
// grain, and the premultiplied output the component's CSS would blend.
func (l *Lightfall) compose(buf []float64, s *lightfallScene, out *image.RGBA) {
	aspect := float64(s.w) / float64(s.h)
	spread := .34 * max(aspect, .75)
	for y := range s.h {
		vy := (float64(y) + .5) / float64(s.h)
		qy := 1.04 - (1 - vy) // frag y-up uv: uv.y = 1 - row
		for x := range s.w {
			vx := (float64(x) + .5) / float64(s.w)
			qx := (vx - .5) * aspect
			k := (y*s.w + x) * 3
			core := math.Exp(-qx*qx/(spread*spread) - qy*qy/.06)
			halo := math.Exp(-qx*qx/(3.6*spread*spread) - qy*qy/.18)
			top := lfBackGlow * (core*.85 + halo*.3)
			for ch := range 3 {
				lit := buf[k+ch]*lfEncodeInv*lfGlow + l.top[ch]*top
				if lit < 0 {
					lit = 0
				}
				mapped := math.Sqrt(1 - math.Exp(-1.3*lit*lit/(lit+.025)))
				buf[k+ch] = mapped
			}
			grain := (frac(52.9829189*frac(float64(x)*.06711056+float64(y)*.00583715)) - .5) / 255
			r := lfClamp(buf[k] + grain)
			g := lfClamp(buf[k+1] + grain)
			b := lfClamp(buf[k+2] + grain)
			a := max(r, max(g, b))
			// premultiplied: the component draws with alpha and its own
			// background behind; here the slab is the background
			out.SetRGBA(x, y, color.RGBA{
				R: uint8(r * a * 255),
				G: uint8(g * a * 255),
				B: uint8(b * a * 255),
				A: uint8(a * 255),
			})
		}
	}
}

// stroke and orb are the shader's helpers, verbatim.
func stroke(d, w float64) float64 {
	s := max(.75*w, .55)
	return .75 * w / s * math.Exp(-.5*d*d/(s*s))
}

func orb(d, r float64) float64 {
	s := max(.6*r, .7)
	e := .6 * r / s
	return e * e * math.Exp(-.5*d*d/(s*s))
}

func scramble(x uint32) uint32 {
	x ^= x >> 16
	x *= 0x7feb352d
	x ^= x >> 15
	x *= 0x846ca68b
	x ^= x >> 16
	return x
}

func unit16(x uint32) float64 {
	return float64(x&0xffff) / 65535
}

func smoothstep(a, b, x float64) float64 {
	t := lfClamp((x - a) / (b - a))
	return t * t * (3 - 2*t)
}

func mix(a, b, t float64) float64 { return a + (b-a)*t }

func boolSelect(cond bool, a, b float64) float64 {
	if cond {
		return a
	}
	return b
}

func frac(v float64) float64 { return v - math.Floor(v) }

func sign(v float64) float64 {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

func maxAbs(v, floor float64) float64 {
	return max(math.Abs(v), floor)
}

func lfClamp(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
