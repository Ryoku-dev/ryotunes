package chrome

import (
	"image"
	"testing"
	"time"

	"gioui.org/layout"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
)

func TestMarqueeOffset(t *testing.T) {
	if got := marqueeOffset(time.Second, 0); got != 0 {
		t.Fatalf("a zero span travelled %d", got)
	}
	for _, elapsed := range []time.Duration{0, time.Second, marqueeHold} {
		if got := marqueeOffset(elapsed, 300); got != 0 {
			t.Fatalf("during the hold at %v the line travelled %d", elapsed, got)
		}
	}
	if got := marqueeOffset(marqueeHold+time.Second, 300); got != marqueeSpeed {
		t.Fatalf("one second after the hold the line travelled %d, want %d", got, marqueeSpeed)
	}
	// a span of 300 dp takes 10 seconds, so the cycle is the hold plus that
	cycle := marqueeHold + 10*time.Second
	if got := marqueeOffset(cycle+time.Second, 300); got != 0 {
		t.Fatalf("one second into a wrapped cycle is still the hold, travelled %d", got)
	}
	if got := marqueeOffset(cycle+marqueeHold+time.Second, 300); got != marqueeSpeed {
		t.Fatalf("the cycle did not wrap: travelled %d a second after the hold", got)
	}
	if got := marqueeOffset(marqueeHold+3*time.Second, 300); got != 3*marqueeSpeed {
		t.Fatalf("three seconds after the hold the line travelled %d", got)
	}
}

func TestMarqueeTextScrollsOnlyWhileAsked(t *testing.T) {
	const title = "Sleep Token- RAIN (MAPHRA Vocal Cover Visualizer)"
	h := newPlayerHarness(t)
	line := func(text string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return (kit.Label{Style: h.theme.T.Row, Color: h.theme.R.Fg, MaxLines: 1}).Layout(gtx, h.theme.Theme, text)
		}
	}
	draw := func(m *marqueeText, text string, animate bool, width int) func(layout.Context) {
		return func(gtx layout.Context) {
			gtx.Constraints = layout.Exact(image.Pt(width, 24))
			m.Layout(gtx, text, animate, line(text))
		}
	}

	var fitting marqueeText
	h.frame(draw(&fitting, "RAIN", true, 1000))
	if fitting.width == 0 || h.wants() {
		t.Fatalf("a line that fits measured %d and asked for frames: %v", fitting.width, h.wants())
	}

	const zone = 200 // Row style measures the recording title under 400 dp

	var still marqueeText
	h.frame(draw(&still, title, false, zone))
	if h.wants() {
		t.Fatal("a line without the pointer asked for frames")
	}

	var moving marqueeText
	h.frame(draw(&moving, title, true, zone))
	if !h.wants() {
		t.Fatal("a line wider than its zone did not ask for frames")
	}
	if moving.width <= zone {
		t.Fatalf("the long title measured %d, inside its %d dp zone", moving.width, zone)
	}
	h.advance(3 * time.Second)
	h.frame(draw(&moving, title, true, zone))
	if !h.wants() {
		t.Fatal("the marquee stopped asking for frames mid-cycle")
	}

	anim.SetReduce(true)
	t.Cleanup(func() { anim.SetReduce(false) })
	var stilled marqueeText
	h.frame(draw(&stilled, title, true, zone))
	if h.wants() {
		t.Fatal("reduced motion kept the marquee moving")
	}
}
