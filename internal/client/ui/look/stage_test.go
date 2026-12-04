package look

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

// stageHarness lays a Stage out frame by frame through a real router, as the
// shell does. The router turns moves that cross the cover's registered area
// into the Enter and Leave every filter sees.
type stageHarness struct {
	t      *testing.T
	stage  Stage
	router input.Router
	ops    op.Ops
	now    time.Time
	th     *Theme
	size   image.Point
	drawn  int
	wake   bool
}

func newStageHarness(t *testing.T, size image.Point) *stageHarness {
	return &stageHarness{
		t:    t,
		th:   NewTheme(palette.Signature(true), libtheme.Comfortable),
		now:  time.Unix(4000, 0),
		size: size,
	}
}

func (h *stageHarness) frame() {
	h.ops.Reset()
	h.drawn = 0
	gtx := layout.Context{
		Ops: &h.ops, Source: h.router.Source(), Now: h.now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(h.size),
	}
	h.stage.Layout(gtx, h.th, h.size, Shape{Cut: 16}, func(gtx layout.Context) layout.Dimensions {
		h.drawn++
		return layout.Dimensions{Size: gtx.Constraints.Max}
	})
	h.router.Frame(&h.ops)
	// the wake flag latches until read: consume it every frame so waking()
	// reports the last frame's request, as the app loop does.
	_, h.wake = h.router.WakeupTime()
	h.now = h.now.Add(16 * time.Millisecond)
}

func (h *stageHarness) move(source pointer.Source, at f32.Point) {
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: source, PointerID: 1, Position: at})
}

func (h *stageHarness) leave() {
	h.move(pointer.Mouse, f32.Pt(600, 600))
}

// waking reports whether the last frame asked for another one.
func (h *stageHarness) waking() bool {
	return h.wake
}

// TestStageLiftsToThePointerAndRestsQuietly proves the two contract halves
// of the calm depth: the cover answers the mouse, and it goes silent
// afterwards; a settled stage must schedule no wake-up of its own.
func TestStageLiftsToThePointerAndRestsQuietly(t *testing.T) {
	anim.SetReduce(false)
	h := newStageHarness(t, image.Pt(240, 240))
	h.frame()

	h.move(pointer.Mouse, f32.Pt(120, 120))
	for range 3 {
		h.frame()
	}
	if !h.stage.hovered {
		t.Fatal("the pointer on the cover lifts it")
	}
	if !h.waking() {
		t.Fatal("a cover mid-lift asks for the next frame")
	}

	h.leave()
	for range 60 {
		h.frame()
	}
	if h.stage.hovered {
		t.Fatal("the pointer leaving drops the cover")
	}
	if h.waking() {
		t.Fatal("a settled cover draws no idle frames")
	}
}

// TestStageIgnoresTouchHover keeps the poster a picture under a finger: a
// touch is a press (PlayArt answers it), not a hover, so the lift and its
// frames never start.
func TestStageIgnoresTouchHover(t *testing.T) {
	anim.SetReduce(false)
	h := newStageHarness(t, image.Pt(240, 240))
	h.frame()

	h.move(pointer.Touch, f32.Pt(120, 120))
	h.move(pointer.Touch, f32.Pt(120, 120))
	for range 10 {
		h.frame()
	}
	if h.stage.hovered {
		t.Fatal("a finger on the cover is a press, not a hover")
	}
	if h.waking() {
		t.Fatal("a touched cover asks for no frames")
	}
}

// TestStageReducedMotionStaysStill: with the desktop asking motion be
// reduced, hovering the poster must animate nothing and draw no frames.
func TestStageReducedMotionStaysStill(t *testing.T) {
	anim.SetReduce(true)
	t.Cleanup(func() { anim.SetReduce(false) })
	h := newStageHarness(t, image.Pt(240, 240))
	h.frame()

	h.move(pointer.Mouse, f32.Pt(120, 120))
	h.move(pointer.Mouse, f32.Pt(120, 120))
	for range 6 {
		h.frame()
	}
	if h.drawn != 1 {
		t.Fatalf("reduced motion still draws the cover, drew %d", h.drawn)
	}
	if h.stage.hovered {
		t.Fatal("reduced motion does not lift the poster")
	}
	if h.waking() {
		t.Fatal("reduced motion draws no frames")
	}
}
