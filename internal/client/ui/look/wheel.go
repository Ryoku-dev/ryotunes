package look

import (
	"image"
	"math"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
)

const (
	// this many time constants fit in Motion.Wheel: 95 % of a notch is done by
	// then (tau 47 ms, what was liked on screen; 5 would nearly jump at 30 frames/s)
	wheelTaus = 3
	// a notch already moves on the frame it arrives
	wheelLead = 10 * time.Millisecond
	// Gio names every Wayland scroll a mouse wheel, so only size tells: an event
	// below this (before PxPerDp; a notch is 150, on X11 48) is a touchpad's
	wheelMin = 40
	// this long without an event ends a gesture
	wheelPause = 150 * time.Millisecond
)

// wheelEase pays a wheel notch off over the next frames where the list would
// jump by it; docs/DESIGN.md "Scrolling" has the rules.
type wheelEase struct {
	tag    uint8 // Gio tells tags apart by address, so not a zero-size type
	motion time.Duration
	owed   float32
	fresh  float32       // the part of owed that arrived this frame
	at     time.Time     // when owed was last paid
	events int           // pointer scrolls since the last frame
	seen   time.Duration // the last of them, on the events' clock
	// this gesture has shown a small event, so all of it stays 1:1
	continuous bool
}

// pointed reports whether a wheel or touchpad reached the list since the last
// frame: a drag, a touch fling or a focus reveal moves it without one. The area
// over the list counts the events but is given none of their distance.
func (w *wheelEase) pointed(gtx layout.Context) bool {
	w.events = 0
	for {
		raw, ok := gtx.Event(pointer.Filter{Target: &w.tag, Kinds: pointer.Scroll})
		if !ok {
			return w.events > 0
		}
		e, ok := raw.(pointer.Event)
		if !ok || e.Kind != pointer.Scroll {
			continue
		}
		// timed by the events where they carry a time: a long frame is no pause
		at := e.Time
		if at == 0 {
			at = time.Duration(gtx.Now.UnixNano())
		}
		if (at - w.seen).Abs() > wheelPause {
			w.continuous = false
		}
		w.seen = at
		w.events++
	}
}

// catch lays the area that counts the events, over the list: it takes none of
// the scroll.
func (w *wheelEase) catch(ops *op.Ops, size image.Point) {
	pass := pointer.PassOp{}.Push(ops)
	area := clip.Rect(image.Rectangle{Max: size}).Push(ops)
	event.Op(ops, &w.tag)
	area.Pop()
	pass.Pop()
}

// glides reports whether this frame's scroll, delta pixels in all, is a wheel's
// to glide; false means apply it at once.
func (w *wheelEase) glides(gtx layout.Context, delta float32) bool {
	// the average event, so that a frame's sum of a swipe is not read as a notch
	if float32(math.Abs(float64(delta))) < wheelMin*gtx.Metric.PxPerDp*float32(max(1, w.events)) {
		w.continuous = true
	}
	return !w.continuous && !anim.Reduced() && w.motion > 0
}

// owe makes total what the list still has to travel. What stands of the old debt
// is paid by the time since the last frame; the rest starts as from rest.
func (w *wheelEase) owe(total float32) {
	w.fresh = total - max(min(w.owed, 0), min(total, max(w.owed, 0)))
	w.owed = total
}

// step is this frame's share of what is owed: by time, not by frames.
func (w *wheelEase) step(gtx layout.Context) float32 {
	step := w.owed
	if tau := w.motion / wheelTaus; tau > 0 && !anim.Reduced() {
		share := func(d time.Duration) float32 { return float32(-math.Expm1(-float64(d) / float64(tau))) }
		step = (w.owed-w.fresh)*share(gtx.Now.Sub(w.at)) + w.fresh*share(wheelLead)
	}
	w.at, w.fresh = gtx.Now, 0
	if math.Abs(float64(w.owed-step)) < 1 {
		step = w.owed
	}
	w.owed -= step
	return step
}
