package look

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

// scene is a window drawn through a real router, for what stands around a list.
type scene struct {
	th     *Theme
	ops    op.Ops
	router input.Router
	epoch  time.Time
	now    time.Time
	draw   func(gtx layout.Context)
}

func newScene(t *testing.T, draw func(s *scene, gtx layout.Context)) *scene {
	t.Helper()
	x11, reduced := scrollOnX11, anim.Reduced()
	scrollOnX11 = false
	anim.SetReduce(false)
	t.Cleanup(func() { scrollOnX11 = x11; anim.SetReduce(reduced) })
	epoch := time.Unix(900, 0)
	s := &scene{th: NewTheme(palette.Signature(true), libtheme.Comfortable), epoch: epoch, now: epoch}
	s.draw = func(gtx layout.Context) { draw(s, gtx) }
	s.frames(3)
	return s
}

func (s *scene) context() layout.Context {
	return layout.Context{
		Ops: &s.ops, Source: s.router.Source(), Now: s.now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(600, 600)),
	}
}

func (s *scene) frames(n int) {
	for range n {
		s.ops.Reset()
		s.draw(s.context())
		s.router.Frame(&s.ops)
		s.now = s.now.Add(16 * time.Millisecond)
	}
}

// wheel turns the wheel over (x, y) and runs until the glides are over.
func (s *scene) wheel(x, y int, dx, dy float32) {
	at := f32.Pt(float32(x), float32(y))
	s.router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at, Time: s.now.Sub(s.epoch)},
		pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: at, Scroll: f32.Pt(dx, dy), Time: s.now.Sub(s.epoch)},
	)
	s.frames(60)
}

// drawAt draws w at r.
func drawAt(gtx layout.Context, r image.Rectangle, w func(gtx layout.Context)) {
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: r.Size()}).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(r.Size())
	w(gtx)
}

// column draws a vertical list of rows 40 px high.
func column(s *scene, gtx layout.Context, list *Scroller, rows int) {
	list.Layout(gtx, s.th, rows, func(gtx layout.Context, _ int) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 40)}
	})
}

func px(p layout.Position, row int) int { return p.First*row + p.Offset }

// A shelf row inside a list, as on Home: each takes its own direction, at the list's
// end as much as anywhere.
func TestScrollingAShelfInsideAList(t *testing.T) {
	var list Scroller
	var shelf HScroller
	const rows, shelfRow = 40, 100
	s := newScene(t, func(s *scene, gtx layout.Context) {
		list.Layout(gtx, s.th, rows, func(gtx layout.Context, i int) layout.Dimensions {
			width := gtx.Constraints.Max.X
			if i == 0 || i == rows-1 {
				gtx.Constraints = layout.Exact(image.Pt(width, shelfRow))
				shelf.Layout(gtx, s.th, 20, func(gtx layout.Context, _ int) layout.Dimensions {
					return layout.Dimensions{Size: image.Pt(120, shelfRow)}
				})
				return layout.Dimensions{Size: image.Pt(width, shelfRow)}
			}
			return layout.Dimensions{Size: image.Pt(width, 40)}
		})
	})
	end := (rows-2)*40 + 2*shelfRow - 600
	at := func() int {
		if list.Position.First == 0 {
			return list.Position.Offset
		}
		return shelfRow + (list.Position.First-1)*40 + list.Position.Offset
	}
	s.wheel(300, 50, 150, 0)
	if at() != 0 || px(shelf.Position, 120) != 150 {
		t.Fatalf("sideways over the shelf: list %d, shelf %d", at(), px(shelf.Position, 120))
	}
	s.wheel(300, 50, 0, 150)
	if at() != 150 || px(shelf.Position, 120) != 150 {
		t.Fatalf("down over the shelf: list %d, shelf %d", at(), px(shelf.Position, 120))
	}
	for range 30 {
		s.wheel(300, 300, 0, 150)
	}
	if at() != end {
		t.Fatalf("at %d, want the end %d", at(), end)
	}
	before := px(shelf.Position, 120)
	s.wheel(300, 550, 150, 0) // the last row is the shelf again
	if at() != end || px(shelf.Position, 120) != before+150 {
		t.Fatalf("sideways at the list's end: list %d, shelf moved %d", at(), px(shelf.Position, 120)-before)
	}
	s.wheel(300, 550, 0, -150)
	if at() != end-150 || px(shelf.Position, 120) != before+150 {
		t.Fatalf("back up over the shelf: list %d of %d, shelf %d", at(), end, px(shelf.Position, 120))
	}
}

func TestScrollingAListBesideAnother(t *testing.T) {
	var left, right Scroller
	s := newScene(t, func(s *scene, gtx layout.Context) {
		drawAt(gtx, image.Rect(0, 0, 300, 600), func(gtx layout.Context) { column(s, gtx, &left, 30) })
		drawAt(gtx, image.Rect(300, 0, 600, 600), func(gtx layout.Context) { column(s, gtx, &right, 100) })
	})
	for range 10 {
		s.wheel(100, 100, 0, 150)
	}
	if got := px(left.Position, 40); got != 30*40-600 || px(right.Position, 40) != 0 {
		t.Fatalf("left %d, right %d", got, px(right.Position, 40))
	}
	s.wheel(400, 100, 0, 150)
	s.wheel(100, 100, 0, 150) // into the left one's end again
	s.wheel(400, 100, 0, 150)
	if px(right.Position, 40) != 300 || px(left.Position, 40) != 30*40-600 {
		t.Fatalf("left %d, right %d, want %d and 300", px(left.Position, 40), px(right.Position, 40), 30*40-600)
	}
}

// A dialog or menu over a list keeps what is scrolled on it, and a listener laid over
// the list without blocking it (the queue's pull) still hears the wheel at its end.
func TestScrollingWhatLiesOverAList(t *testing.T) {
	var page, dialog Scroller
	var open, listening bool
	var listener, scrim struct{ _ byte }
	heard := float32(0)
	s := newScene(t, func(s *scene, gtx layout.Context) {
		column(s, gtx, &page, 30)
		if listening {
			for {
				raw, ok := gtx.Event(pointer.Filter{Target: &listener, Kinds: pointer.Scroll, ScrollY: pointer.ScrollRange{Max: 1}})
				if !ok {
					break
				}
				heard += raw.(pointer.Event).Scroll.Y
			}
			pass := pointer.PassOp{}.Push(gtx.Ops)
			area := clip.Rect(image.Rect(0, 0, 600, 600)).Push(gtx.Ops)
			event.Op(gtx.Ops, &listener)
			area.Pop()
			pass.Pop()
		}
		if !open {
			return
		}
		area := clip.Rect(image.Rect(0, 0, 600, 600)).Push(gtx.Ops)
		event.Op(gtx.Ops, &scrim)
		area.Pop()
		drawAt(gtx, image.Rect(100, 100, 500, 500), func(gtx layout.Context) { column(s, gtx, &dialog, 20) })
	})
	open = true
	s.frames(3)
	for range 8 {
		s.wheel(300, 300, 0, 150)
	}
	if px(dialog.Position, 40) != 20*40-400 || px(page.Position, 40) != 0 {
		t.Fatalf("dialog %d, page %d", px(dialog.Position, 40), px(page.Position, 40))
	}
	s.wheel(20, 20, 0, 150) // on the scrim
	if px(page.Position, 40) != 0 {
		t.Fatalf("the page moved under the scrim: %d", px(page.Position, 40))
	}
	open, listening = false, true
	s.frames(3)
	for range 10 {
		s.wheel(300, 300, 0, 150)
	}
	end := 30*40 - 600
	if got := px(page.Position, 40); got != end {
		t.Fatalf("page at %d, want the end %d", got, end)
	}
	heard = 0
	s.wheel(300, 300, 0, 150)
	if heard != 1 {
		t.Fatalf("the listener heard %v at the end, want 1", heard)
	}
	s.wheel(300, 300, 0, -150)
	if got := px(page.Position, 40); got != end-150 {
		t.Fatalf("back up: %d, want %d", got, end-150)
	}
}

// rowsRig is a list of rows that hear clicks.
type rowsRig struct {
	*scene
	list   Scroller
	rows   int
	clicks []int
	row    []gesture.Click
	built  []int
}

const rowsHeight = 40

func newRowsRig(t *testing.T, rows int) *rowsRig {
	r := &rowsRig{rows: rows, row: make([]gesture.Click, rows)}
	r.scene = newScene(t, func(s *scene, gtx layout.Context) {
		r.built = r.built[:0]
		r.list.Layout(gtx, s.th, r.rows, func(gtx layout.Context, i int) layout.Dimensions {
			size := image.Pt(gtx.Constraints.Max.X, rowsHeight)
			r.built = append(r.built, i)
			area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
			r.row[i].Add(gtx.Ops)
			for {
				e, ok := r.row[i].Update(gtx.Source)
				if !ok {
					break
				}
				if e.Kind == gesture.KindClick {
					r.clicks = append(r.clicks, i)
				}
			}
			area.Pop()
			return layout.Dimensions{Size: size}
		})
	})
	return r
}

func (r *rowsRig) at() int { return px(r.list.Position, rowsHeight) }

func (r *rowsRig) point(kind pointer.Kind, source pointer.Source, y float32) {
	e := pointer.Event{Kind: kind, Source: source, Position: f32.Pt(300, y), Time: r.now.Sub(r.epoch)}
	if source == pointer.Mouse {
		e.Buttons = pointer.ButtonPrimary
		if kind == pointer.Release {
			e.Buttons = 0
		}
	}
	r.router.Queue(e)
}

// tap presses and lets go at y; the row under it must hear it once.
func (r *rowsRig) tap(t *testing.T, source pointer.Source, y int, when string) {
	t.Helper()
	want := (r.at() + y) / rowsHeight
	r.clicks = r.clicks[:0]
	r.point(pointer.Press, source, float32(y))
	r.point(pointer.Release, source, float32(y))
	r.frames(3)
	if len(r.clicks) != 1 || r.clicks[0] != want {
		t.Fatalf("%s: clicks %v, want one on row %d", when, r.clicks, want)
	}
}

func TestScrollerRowsHearClicksOnce(t *testing.T) {
	for name, source := range map[string]pointer.Source{"mouse": pointer.Mouse, "touch": pointer.Touch} {
		t.Run(name, func(t *testing.T) {
			r := newRowsRig(t, 100)
			r.tap(t, source, 210, "at rest")
			r.wheel(300, 300, 0, 150)
			r.tap(t, source, 210, "after a notch")
			for range 30 {
				r.wheel(300, 300, 0, 150)
			}
			r.tap(t, source, 590, "at the end")
			r.wheel(300, 300, 0, -150)
			r.tap(t, source, 10, "back from the end")

			// mid glide: the row under the pointer as last drawn
			r.router.Queue(scrollAt(r.now.Sub(r.epoch), -150)...)
			r.frames(2)
			drawn := r.at()
			r.clicks = r.clicks[:0]
			r.point(pointer.Press, source, 215)
			r.point(pointer.Release, source, 215)
			r.frames(1)
			r.frames(40)
			if want := (drawn + 215) / rowsHeight; len(r.clicks) != 1 || r.clicks[0] != want {
				t.Fatalf("mid glide: clicks %v, want one on row %d", r.clicks, want)
			}
		})
	}
}

// drag is a finger going from one y to another in steps of 8 ms, a frame each.
func (r *rowsRig) drag(from, to float32, steps int) {
	for i := range steps {
		r.point(pointer.Move, pointer.Touch, from+(to-from)*float32(i+1)/float32(steps))
		r.frames(1)
	}
}

func TestScrollerDragPastAnEndAndBack(t *testing.T) {
	for _, side := range []string{"top", "bottom"} {
		t.Run(side, func(t *testing.T) {
			r := newRowsRig(t, 100)
			end, sign := 0, float32(1) // a finger going down pulls toward the top
			if side == "bottom" {
				for range 40 {
					r.wheel(300, 300, 0, 150)
				}
				end, sign = 100*rowsHeight-600, -1
			}
			r.clicks = r.clicks[:0]
			r.point(pointer.Press, pointer.Touch, 300)
			r.frames(1)
			r.drag(300, 300+sign*200, 10)
			if r.at() != end {
				t.Fatalf("past the end: at %d, want %d", r.at(), end)
			}
			r.drag(300+sign*200, 300+sign*100, 5)
			// back by the finger's way, with nothing to make up for the overshoot
			if got := end - int(sign)*-100; r.at() != got {
				t.Fatalf("back from past the end: at %d, want %d", r.at(), got)
			}
			r.point(pointer.Release, pointer.Touch, 300+sign*100)
			r.frames(200)
			if len(r.clicks) != 0 {
				t.Fatalf("a drag clicked rows %v", r.clicks)
			}
		})
	}
}

func TestScrollerTouchFlingOnRows(t *testing.T) {
	r := newRowsRig(t, 100)
	fling := func(from, step float32) (released, rested int) {
		t.Helper()
		r.clicks = r.clicks[:0]
		r.point(pointer.Press, pointer.Touch, from)
		r.frames(1)
		r.drag(from, from+8*step, 8)
		released = r.at()
		r.point(pointer.Release, pointer.Touch, from+8*step)
		r.frames(400)
		if len(r.clicks) != 0 {
			t.Fatalf("a fling clicked rows %v", r.clicks)
		}
		return released, r.at()
	}
	released, rested := fling(500, -30)
	if released == 0 || rested < released+200 {
		t.Fatalf("no fling: let go at %d, rests at %d", released, rested)
	}
	r.router.WakeupTime()
	r.frames(1)
	if _, ok := r.router.WakeupTime(); ok {
		t.Fatal("a fling at rest still asks for frames")
	}
	r.tap(t, pointer.Touch, 210, "after a fling")
	for range 8 {
		fling(500, -55)
	}
	if end := 100*rowsHeight - 600; r.at() != end {
		t.Fatalf("flung into the end: at %d, want %d", r.at(), end)
	}
	r.router.WakeupTime()
	r.frames(1)
	if _, ok := r.router.WakeupTime(); ok {
		t.Fatal("a fling stopped by the end still asks for frames")
	}
	r.wheel(300, 300, 0, -150)
	if want := 100*rowsHeight - 600 - 150; r.at() != want {
		t.Fatalf("a notch after the flings: at %d, want %d", r.at(), want)
	}
}

// Reading input lays the list out on the side, more than once: no row is built for it,
// so nothing loads a cover or asks for a page.
func TestScrollerReadingInputBuildsNoRow(t *testing.T) {
	r := newRowsRig(t, 1000)
	frame := func(deltas []float32, when string) {
		t.Helper()
		for _, d := range deltas {
			r.router.Queue(scrollAt(r.now.Sub(r.epoch), d)...)
		}
		r.ops.Reset()
		gtx := r.context()
		r.built = r.built[:0]
		before := r.list.Position.First
		r.list.UpdateInput(gtx)
		if len(r.built) != 0 {
			t.Fatalf("%s: reading input built rows %v", when, r.built)
		}
		if !r.list.Position.BeforeEnd && when != "into the end" {
			t.Fatalf("%s: the list says it is at its end", when)
		}
		r.draw(gtx)
		// each row once, and only those on the way from where the list was
		low, high := min(before, r.list.Position.First)-1, max(before, r.list.Position.First)+600/rowsHeight+2
		seen := map[int]bool{}
		for _, i := range r.built {
			if seen[i] || i < low || i > high {
				t.Fatalf("%s: rows built %v, on the way %d to %d", when, r.built, low, high)
			}
			seen[i] = true
		}
		if len(seen) == 0 {
			t.Fatalf("%s: nothing built", when)
		}
		r.router.Frame(&r.ops)
		r.now = r.now.Add(16 * time.Millisecond)
	}
	frame(nil, "idle")
	frame([]float32{150}, "a notch")
	frame(nil, "gliding")
	frame([]float32{150, 150, 150, 150}, "four notches")
	frame([]float32{12}, "a touchpad")
	frame([]float32{-150}, "back")
	r.list.AnchorTo(999, 0)
	r.frames(2)
	frame([]float32{150}, "into the end")
}

// Rows never laid out are taken at the average, so an end of taller ones may stop a
// notch short; the next goes on, never past what the wheel said.
func TestScrollerEndOfTallRowsNeverSeen(t *testing.T) {
	const small, tall = 200, 5
	for _, end := range []string{"bottom", "top"} {
		for _, burst := range []int{1, 4} {
			t.Run(end+"/"+string(rune('0'+burst)), func(t *testing.T) {
				height := func(i int) int {
					if end == "bottom" && i >= small || end == "top" && i < tall {
						return 600
					}
					return 40
				}
				var list Scroller
				s := newScene(t, func(s *scene, gtx layout.Context) {
					list.Layout(gtx, s.th, small+tall, func(gtx layout.Context, i int) layout.Dimensions {
						return layout.Dimensions{Size: image.Pt(600, height(i))}
					})
				})
				distance := func() (d int) {
					for i := range list.Position.First {
						d += height(i)
					}
					return d + list.Position.Offset
				}
				bottom := small*40 + tall*600 - 600
				sign, goal, first := 1, bottom, small-20
				if end == "top" {
					sign, goal, first = -1, 0, tall+20
				}
				list.ScrollTo(first)
				s.frames(3)
				here := distance()
				for turn := 0; here != goal; turn++ {
					if turn > 200 {
						t.Fatalf("never arrives: at %d of %d", here, goal)
					}
					for range burst {
						s.router.Queue(scrollAt(s.now.Sub(s.epoch), float32(sign*150))...)
					}
					s.frames(60)
					moved := (distance() - here) * sign
					if moved <= 0 || moved > burst*150 {
						t.Fatalf("turn %d at %d: moved %d", turn, here, moved)
					}
					here = distance()
				}
				s.frames(80) // past the thumb's wait
				s.router.WakeupTime()
				s.frames(1)
				if _, ok := s.router.WakeupTime(); ok || list.wheel.owed != 0 {
					t.Fatalf("at rest on the end: asks %v, owes %v", ok, list.wheel.owed)
				}
			})
		}
	}
}

func TestScrollerAsksForNoFrameAtAnEndOrEmpty(t *testing.T) {
	var list Scroller
	rows := 100
	s := newScene(t, func(s *scene, gtx layout.Context) { column(s, gtx, &list, rows) })
	quiet := func(when string) {
		t.Helper()
		s.frames(80) // past the thumb's wait
		s.router.WakeupTime()
		s.frames(1)
		if at, ok := s.router.WakeupTime(); ok {
			t.Fatalf("%s: a frame asked for %v on", when, at.Sub(s.now))
		}
		if list.wheel.owed != 0 {
			t.Fatalf("%s: owes %v", when, list.wheel.owed)
		}
		list.UserScrolled() // what the last scroll left unread
		s.frames(2)
		if list.UserScrolled() {
			t.Fatalf("%s: reports scrolling at rest", when)
		}
	}
	quiet("untouched")
	s.wheel(300, 300, 0, -150)
	quiet("a notch against the top")
	for range 40 {
		s.wheel(300, 300, 0, 150)
	}
	list.UserScrolled()
	s.wheel(300, 300, 0, 150)
	if list.UserScrolled() {
		t.Fatal("a notch against the end is reported as scrolling")
	}
	quiet("a notch against the end")
	for _, left := range []int{3, 0} {
		rows = 100
		s.frames(3)
		list.ScrollTo(40)
		s.frames(3)
		s.router.Queue(scrollAt(s.now.Sub(s.epoch), 150)...)
		s.frames(2)
		rows = left
		s.frames(60)
		if px(list.Position, 40) != 0 {
			t.Fatalf("%d rows left mid glide: at %d", left, px(list.Position, 40))
		}
		quiet("emptied or shortened mid glide")
	}
	rows = 100
	s.frames(3)
	s.wheel(300, 300, 0, 150)
	if got := px(list.Position, 40); got != 150 {
		t.Fatalf("refilled: at %d, want 150", got)
	}
}

// A swipe that runs into an end on its very first frame is there at once.
func TestScrollerSwipeIntoAnEndHasNoLag(t *testing.T) {
	for _, down := range []float32{1, -1} {
		for _, events := range [][]float32{{30, 30, 30}, {35}, {5, 12, 25, 39}} {
			var list Scroller
			s := newScene(t, func(s *scene, gtx layout.Context) { column(s, gtx, &list, 100) })
			end := 100*40 - 600
			goal, near := end, end-20
			if down < 0 {
				goal, near = 0, 20
			}
			list.ScrollTo(near / 40)
			list.Position.Offset = near % 40
			s.frames(3)
			for _, d := range events {
				s.router.Queue(scrollAt(s.now.Sub(s.epoch), d*down)...)
			}
			s.frames(1)
			if got := px(list.Position, 40); got != goal || list.wheel.owed != 0 {
				t.Fatalf("%+v %v: first frame at %d, want %d (owed %v)", down, events, got, goal, list.wheel.owed)
			}
			// and the finger turning back is followed at once
			s.router.Queue(scrollAt(s.now.Sub(s.epoch), -30*down)...)
			s.frames(1)
			if got := px(list.Position, 40); got != goal-int(30*down) || list.wheel.owed != 0 {
				t.Fatalf("%+v %v: turned back to %d (owed %v)", down, events, got, list.wheel.owed)
			}
		}
	}
}
