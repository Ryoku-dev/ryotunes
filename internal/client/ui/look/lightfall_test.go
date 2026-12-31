package look

import (
	"image/color"
	"math"
	"testing"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
)

// The shader port must actually paint: a frame at the component's
// defaults carries streaks and glow across the field, not an empty
// image. This catches a silent break in the trace, the lane math or
// the tone map.
func TestLightfallPortRendersFrame(t *testing.T) {
	anim.SetReduce(true)
	t.Cleanup(func() { anim.SetReduce(false) })
	var lf Lightfall
	key := lightfallKey{width: 304, height: 64, scale: 1, accent: color.NRGBA{R: 230, G: 120, B: 40, A: 255}}
	lf.reset(key)
	lf.build(key)
	lf.mu.Lock()
	ready := lf.ready
	lf.mu.Unlock()
	if !ready {
		t.Fatal("render never completed")
	}
	lit, maxA := 0, uint8(0)
	for at := 3; at < len(lf.lastFrame.Pix); at += 4 {
		if lf.lastFrame.Pix[at] > 8 {
			lit++
		}
		if lf.lastFrame.Pix[at] > maxA {
			maxA = lf.lastFrame.Pix[at]
		}
	}
	if lit == 0 {
		t.Fatal("the port produced an empty frame")
	}
	if maxA < 50 {
		t.Fatalf("no streak burned: brightest alpha %d", maxA)
	}
}

// The blur against its plain form: each tap rounded to the field, or the centre.
func TestBlurReadsTheCentreForTapsOutsideTheField(t *testing.T) {
	const w, h = 13, 4 // narrower than the widest tap one way
	src := make([]float64, w*h*3)
	for i := range src {
		src[i] = float64(i*7919%101) / 101
	}
	weights := map[int]float64{0: .181862, 1: .284316, 3: .106598, 5: .018156}
	for _, horizontal := range []bool{true, false} {
		got := make([]float64, len(src))
		blur1D(src, got, w, h, horizontal)
		for y := range h {
			for x := range w {
				for ch := range 3 {
					var want float64
					for _, off := range []int{0, 1, 3, 5} {
						for _, sign := range []int{1, -1} {
							if off == 0 && sign < 0 {
								continue
							}
							tx, ty := x, y
							if horizontal {
								tx += sign * off
							} else {
								ty += sign * off
							}
							if tx < 0 || tx >= w || ty < 0 || ty >= h {
								tx, ty = x, y
							}
							want += src[(ty*w+tx)*3+ch] * weights[off]
						}
					}
					if have := got[(y*w+x)*3+ch]; math.Abs(have-want) > 1e-12 {
						t.Fatalf("horizontal=%v (%d,%d,%d) = %v, want %v", horizontal, x, y, ch, have, want)
					}
				}
			}
		}
	}
}

func BenchmarkBlur(b *testing.B) {
	src, dst := make([]float64, 240*120*3), make([]float64, 240*120*3)
	for i := range src {
		src[i] = float64(i%97) / 97
	}
	for b.Loop() {
		blur1D(src, dst, 240, 120, true)
		blur1D(dst, src, 240, 120, false)
	}
}
