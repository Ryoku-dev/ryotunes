package chrome

import (
	"image"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
)

// The marquee's pace and pauses. A line wider than its zone holds still for a
// moment, then travels its own width plus one gap at 30 dp a second, so a long
// track name can be read from its start without the reader chasing it. The gap
// is what the second copy shows behind the first as the cycle comes round, so
// the loop has no blank stretch.
const (
	marqueeSpeed = 30 // dp a second
	marqueeHold  = 1500 * time.Millisecond
	marqueeGap   = 32 // dp between the end of one copy and the start of the next
)

// marqueeOffset is how far the line has travelled at elapsed: nothing through
// the hold, then a steady marqueeSpeed, wrapping at span.
func marqueeOffset(elapsed time.Duration, span int) int {
	if span <= 0 {
		return 0
	}
	cycle := marqueeHold + time.Duration(span)*time.Second/time.Duration(marqueeSpeed)
	if cycle <= marqueeHold {
		return 0
	}
	elapsed %= cycle
	if elapsed <= marqueeHold {
		return 0
	}
	return int((elapsed - marqueeHold) * time.Duration(marqueeSpeed) / time.Second)
}

// marqueeText draws a single line of text. A line that fits is drawn exactly
// as a plain label draws it; a wider one scrolls through its full text while
// the pointer is over it, and stays still under reduced motion, on a still
// frame, or when the pointer is elsewhere. The measured width is kept for the
// fixed string, so a frame that only moves the text does not shape it again.
type marqueeText struct {
	label   string
	width   int
	running bool
	start   time.Time
}

// Layout draws text through draw, which must render one line at the width it
// is given (an unbounded width means the whole line).
func (m *marqueeText) Layout(gtx layout.Context, text string, animate bool, draw layout.Widget) layout.Dimensions {
	width := max(0, gtx.Constraints.Max.X)
	if m.label != text {
		m.label, m.width, m.running = text, measureLine(gtx, draw), false
	}
	if m.width <= width || !animate || anim.Reduced() {
		m.running = false
		return draw(gtx)
	}
	if !m.running {
		m.running = true
		m.start = gtx.Now
	}
	free := gtx
	free.Constraints.Min.X = 0
	free.Constraints.Max.X = 1 << 20
	record := op.Record(gtx.Ops)
	natural := draw(free)
	call := record.Stop()

	span := natural.Size.X + gtx.Dp(marqueeGap)
	offset := marqueeOffset(gtx.Now.Sub(m.start), span)
	height := min(natural.Size.Y, gtx.Constraints.Max.Y)
	defer clip.Rect(image.Rect(0, 0, width, height)).Push(gtx.Ops).Pop()
	for _, x := range [2]int{-offset, span - offset} {
		place := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		place.Pop()
	}
	gtx.Execute(op.InvalidateCmd{})
	return layout.Dimensions{Size: image.Pt(min(natural.Size.X, width), height)}
}

// measureLine is the width of one unbounded line, with its ops discarded.
// Min.X must be cleared: an Exact parent leaves Min equal to the zone, and
// kit.Label then reports that zone as the line's width.
func measureLine(gtx layout.Context, draw layout.Widget) int {
	free := gtx
	free.Constraints.Min.X = 0
	free.Constraints.Max.X = 1 << 20
	record := op.Record(gtx.Ops)
	natural := draw(free)
	record.Stop()
	return natural.Size.X
}
