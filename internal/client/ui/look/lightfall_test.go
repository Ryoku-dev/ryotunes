package look

import (
	"image/color"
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
