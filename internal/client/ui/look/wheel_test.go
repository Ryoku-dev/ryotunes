package look

import (
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
)

const (
	rigView  = 400
	rigNotch = 150 // one notch as Gio reports it on Wayland
	rigMid   = 30  // a row far from both ends
)

var unevenHeights = []int{24, 300, 40, 56, 180, 72, 260, 44, 220, 60}

// wheelRig drives a Scroller through a real router over rows of uneven height.
type wheelRig struct {
	t       *testing.T
	s       Scroller
	th      *Theme
	ops     op.Ops
	router  input.Router
	epoch   time.Time
	now     time.Time
	dt      time.Duration
	heights []int
	px      float32
	travel  int // the pixels the list moved, summed frame by frame
	focus   int
	early   bool // ask for input before Layout, as Settings and Lyrics do
	tags    [1000]uint8
}

func newWheelRig(t *testing.T, dt time.Duration, px float32) *wheelRig {
	t.Helper()
	x11, reduced := scrollOnX11, anim.Reduced()
	scrollOnX11 = false
	anim.SetReduce(false)
	t.Cleanup(func() { scrollOnX11 = x11; anim.SetReduce(reduced) })
	epoch := time.Unix(900, 0)
	r := &wheelRig{t: t, th: NewTheme(palette.Signature(true), libtheme.Comfortable), epoch: epoch, now: epoch, dt: dt, px: px, focus: -1}
	for i := range 100 {
		r.heights = append(r.heights, unevenHeights[i%len(unevenHeights)])
	}
	r.frame()
	r.frame()
	return r
}

func (r *wheelRig) context() layout.Context {
	return layout.Context{
		Ops: &r.ops, Source: r.router.Source(), Now: r.now,
		Metric:      unit.Metric{PxPerDp: r.px, PxPerSp: r.px},
		Constraints: layout.Exact(image.Pt(200, rigView)),
	}
}

func (r *wheelRig) distance(p layout.Position) int {
	d := p.Offset
	for i := range min(p.First, len(r.heights)) {
		d += r.heights[i]
	}
	return d
}

// at is how far down the list is, in pixels.
func (r *wheelRig) at() int { return r.distance(r.s.Position) }

// end is at's largest value.
func (r *wheelRig) end() int {
	total := 0
	for _, h := range r.heights {
		total += h
	}
	return max(0, total-rigView)
}

func (r *wheelRig) frame() {
	r.ops.Reset()
	before := r.s.Position
	gtx := r.context()
	if r.focus >= 0 {
		gtx.Execute(key.FocusCmd{Tag: &r.tags[r.focus]})
		r.focus = -1
	}
	if r.early {
		r.s.UpdateInput(gtx)
	}
	r.s.Layout(gtx, r.th, len(r.heights), func(gtx layout.Context, i int) layout.Dimensions {
		area := clip.Rect(image.Rect(0, 0, 200, r.heights[i])).Push(gtx.Ops)
		event.Op(gtx.Ops, &r.tags[i])
		for {
			if _, ok := gtx.Event(key.FocusFilter{Target: &r.tags[i]}); !ok {
				break
			}
		}
		area.Pop()
		return layout.Dimensions{Size: image.Pt(200, r.heights[i])}
	})
	r.router.Frame(&r.ops)
	r.travel += r.distance(r.s.Position) - r.distance(before)
	r.now = r.now.Add(r.dt)
}

func (r *wheelRig) frames(n int) {
	for range n {
		r.frame()
	}
}

func scrollAt(at time.Duration, dy float32) []event.Event {
	return []event.Event{
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(20, 20), Time: at},
		pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(20, 20), Scroll: f32.Pt(0, dy), Time: at},
	}
}

// queue puts one scroll event per delta in front of the next frame.
func (r *wheelRig) queue(deltas ...float32) {
	for _, d := range deltas {
		r.router.Queue(scrollAt(r.now.Sub(r.epoch), d)...)
	}
}

// settle runs frames until nothing is owed, and a few more.
func (r *wheelRig) settle() {
	r.t.Helper()
	for range 2000 {
		r.frame()
		if r.s.wheel.owed == 0 && !r.s.Gliding() && !r.s.springActive {
			r.frames(3)
			return
		}
	}
	r.t.Fatalf("never settled: owed %v", r.s.wheel.owed)
}

// jump puts the list at px from the top and leaves it at rest.
func (r *wheelRig) jump(px int) {
	first := 0
	for first < len(r.heights)-1 && px >= r.heights[first] {
		px -= r.heights[first]
		first++
	}
	r.s.AnchorTo(first, -px)
	r.frames(2)
	r.now = r.now.Add(time.Second)
}

// wantsFrame runs one frame and reports whether it asked for another at once or later.
func (r *wheelRig) wantsFrame() (soon, later bool) {
	r.router.WakeupTime()
	now := r.now
	r.frame()
	at, ok := r.router.WakeupTime()
	return ok && !at.After(now), ok
}

func (r *wheelRig) wantAt(want, slack int, format string, args ...any) {
	r.t.Helper()
	if got := r.at(); got < want-slack || got > want+slack {
		r.t.Fatalf("%s: at %d, want %d (owed %v)", fmt.Sprintf(format, args...), got, want, r.s.wheel.owed)
	}
}

// slackFor allows a pixel where a scale makes a notch a fraction of one.
func slackFor(total float32) int {
	if total == float32(math.Trunc(float64(total))) {
		return 0
	}
	return 1
}

func TestWheelTotalIsExactOverUnevenRows(t *testing.T) {
	patterns := []struct {
		name string
		gap  int // frames between queues
		each []float32
		n    int
	}{
		{name: "single", gap: 1, each: []float32{rigNotch}, n: 1},
		{name: "one a frame", gap: 1, each: []float32{rigNotch}, n: 9},
		{name: "mid glide", gap: 4, each: []float32{rigNotch}, n: 7},
		{name: "three in a frame", gap: 2, each: []float32{rigNotch, rigNotch, rigNotch}, n: 4},
		{name: "after rest", gap: 40, each: []float32{rigNotch}, n: 5},
	}
	for _, x11 := range []bool{false, true} {
		for _, px := range []float32{1, 1.25, 1.3, 2} {
			for _, p := range patterns {
				for _, down := range []float32{1, -1} {
					t.Run(fmt.Sprintf("x11=%v/%v/%s/%+v", x11, px, p.name, down), func(t *testing.T) {
						r := newWheelRig(t, 16*time.Millisecond, px)
						scrollOnX11 = x11
						r.s.ScrollTo(rigMid)
						r.frames(2)
						start, total, moved := r.at(), float32(0), r.travel
						for range p.n {
							deltas := make([]float32, len(p.each))
							for i, d := range p.each {
								if x11 {
									d = x11Notch
								}
								deltas[i] = d * down
								total += mapScrollDelta(deltas[i], px, x11)
							}
							r.queue(deltas...)
							r.frames(p.gap)
						}
						r.settle()
						r.wantAt(start+int(total), slackFor(total), "%v px of notches", total)
						if got := r.travel - moved; got != r.at()-start {
							t.Fatalf("frame by frame it moved %d, end to end %d", got, r.at()-start)
						}
					})
				}
			}
		}
	}
}

func TestWheelNotchGlidesAndOnlyOneWay(t *testing.T) {
	for _, down := range []int{1, -1} {
		r := newWheelRig(t, time.Second/60, 1)
		r.s.ScrollTo(rigMid)
		r.frames(2)
		start := r.at()
		r.queue(float32(down * rigNotch))
		r.frame()
		last := (r.at() - start) * down
		if last <= 0 || last > rigNotch/2 {
			t.Fatalf("the arrival frame moved %d of %d", last, rigNotch)
		}
		for r.s.wheel.owed != 0 {
			r.frame()
			step := (r.at()-start)*down - last
			if step < 0 || (r.at()-start)*down > rigNotch {
				t.Fatalf("the glide went back or past: at %d after %d", (r.at()-start)*down, last)
			}
			last += step
		}
		if last != rigNotch {
			t.Fatalf("the glide ended at %d", last)
		}
	}
}

func TestWheelEndsDropTheRestAndTurnBackExactly(t *testing.T) {
	for _, dt := range []time.Duration{8 * time.Millisecond, 16 * time.Millisecond, 66 * time.Millisecond} {
		for _, down := range []int{1, -1} {
			// wait is the frames between the notch into the end and the one back
			for _, wait := range []int{1, 2, 4, 100} {
				t.Run(fmt.Sprintf("%v/%+d/back after %d", dt, down, wait), func(t *testing.T) {
					r := newWheelRig(t, dt, 1)
					end := 0
					if down > 0 {
						end = r.end()
					}
					r.jump(end - down*100)
					r.s.UserScrolled()
					r.queue(float32(down * rigNotch))
					r.frames(wait)
					r.queue(float32(-down * rigNotch))
					r.settle()
					r.wantAt(end-down*rigNotch, 0, "one notch back from the end")

					r.jump(end - down*200)
					r.s.UserScrolled()
					arrived := false
					for i := range 200 {
						if i < 5 {
							r.queue(float32(down * rigNotch))
						}
						r.frame()
						if r.at() == end && r.s.wheel.owed != 0 {
							t.Fatalf("at the end and still owing %v", r.s.wheel.owed)
						}
						// the queue page reads this each frame and asks for more at the end
						if heard := r.s.UserScrolled(); r.at() == end && !arrived {
							arrived = true
							if !heard {
								t.Fatal("arriving at the end was not reported")
							}
						}
					}
					r.wantAt(end, 0, "five notches into an end 200 away")
					if r.s.wheel.owed != 0 || r.s.fraction != 0 {
						t.Fatalf("a tail: owed %v fraction %v", r.s.wheel.owed, r.s.fraction)
					}
					for range 60 {
						r.frame()
						r.wantAt(end, 0, "at rest on the end")
					}
					// more into the end does nothing, and one back is one back
					r.queue(float32(down * rigNotch))
					r.settle()
					r.wantAt(end, 0, "a notch against the end")
					r.queue(float32(-down * rigNotch))
					r.frame()
					if r.at() == end {
						t.Fatal("the turn back did not move on its own frame")
					}
					r.settle()
					r.wantAt(end-down*rigNotch, 0, "the exact turn back")
				})
			}
		}
	}
}

// Turned back before the glide has left the end it started from: the list only lets the
// way it has come through, and still owes the whole notch back.
func TestWheelTurnsBackRightAfterLeavingAnEnd(t *testing.T) {
	for _, dt := range []time.Duration{8 * time.Millisecond, 16 * time.Millisecond, 66 * time.Millisecond} {
		for _, away := range []int{1, -1} {
			for _, wait := range []int{1, 2, 4} {
				t.Run(fmt.Sprintf("%v/%+d/back after %d", dt, away, wait), func(t *testing.T) {
					r := newWheelRig(t, dt, 1)
					from := 0
					if away < 0 {
						// the wheel gets there, so every row on the way has been measured
						from = r.end()
						r.jump(from - 300)
						r.queue(3 * rigNotch)
						r.settle()
						r.wantAt(from, 0, "on the far end")
					}
					r.queue(float32(away * rigNotch))
					r.frames(wait)
					r.queue(float32(-away * rigNotch))
					r.settle()
					r.wantAt(from, 0, "a notch and one back")
				})
			}
		}
	}
}

func TestWheelOppositeNotchesCancelAtAnyGap(t *testing.T) {
	for _, dt := range []time.Duration{8 * time.Millisecond, 16 * time.Millisecond, 66 * time.Millisecond} {
		for _, px := range []float32{1, 1.25, 2} {
			r := newWheelRig(t, dt, px)
			r.s.ScrollTo(rigMid)
			r.frames(2)
			for _, down := range []float32{1, -1} {
				for gap := range 25 {
					start := r.at()
					r.queue(down * rigNotch)
					r.frames(gap) // 0 puts both in one frame
					r.queue(-down * rigNotch)
					r.settle()
					r.wantAt(start, 1, "%v px=%v gap %d", dt, px, gap)
				}
			}
		}
	}
}

func TestWheelRandomNotchesAddUp(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 11))
	for round := range 200 {
		r := newWheelRig(t, time.Duration(4+random.IntN(70))*time.Millisecond, 1)
		r.s.ScrollTo(50)
		r.frames(2)
		start, sum := r.at(), 0
		var script []string
		for range 2 + random.IntN(10) {
			d := rigNotch * (1 - 2*random.IntN(2))
			gap := random.IntN(9)
			script = append(script, fmt.Sprintf("%+d/%d", d, gap))
			sum += d
			r.queue(float32(d))
			r.frames(gap)
		}
		r.settle()
		r.wantAt(start+sum, 0, "round %d, %v: %v", round, r.dt, script)
	}
}

// sample is how far one notch has come at each time after the frame it arrived on.
func sample(t *testing.T, fps int, at ...time.Duration) []int {
	r := newWheelRig(t, time.Second/time.Duration(fps), 1)
	r.s.ScrollTo(rigMid)
	r.frames(2)
	start, arrived := r.at(), r.now
	r.queue(rigNotch)
	r.frame()
	var got []int
	for _, when := range at {
		for r.now.Sub(arrived) <= when+time.Millisecond {
			r.frame()
		}
		got = append(got, r.at()-start)
	}
	return got
}

func TestWheelPaysByTimeNotByFrames(t *testing.T) {
	want := sample(t, 120, 0, 100*time.Millisecond, 200*time.Millisecond)
	for _, fps := range []int{20, 30, 60, 240} {
		got := sample(t, fps, 0, 100*time.Millisecond, 200*time.Millisecond)
		for i := range want {
			if got[i] < want[i]-1 || got[i] > want[i]+1 {
				t.Errorf("%d fps: %v at 0/100/200 ms, 120 fps: %v", fps, got, want)
				break
			}
		}
	}
	if got := sample(t, 15, 0, 200*time.Millisecond); got[0] != want[0] || got[1] < want[2]-1 || got[1] > want[2]+1 {
		t.Errorf("15 fps: %v at 0/200 ms, 120 fps: %v", got, want)
	}
	// 95 % of a notch is done by Motion.Wheel
	motion := NewTheme(palette.Signature(true), libtheme.Comfortable).Motion.Wheel
	if got := sample(t, 200, motion); got[0] < rigNotch*95/100 {
		t.Errorf("%v after its frame a notch had come %d of %d", motion, got[0], rigNotch)
	}
}

func TestWheelInputAskedBeforeLayoutPaysOnce(t *testing.T) {
	path := func(early bool) (got []int) {
		r := newWheelRig(t, 16*time.Millisecond, 1)
		r.early = early
		r.s.ScrollTo(rigMid)
		r.frames(2)
		r.queue(rigNotch, rigNotch)
		for range 30 {
			r.frame()
			got = append(got, r.at())
		}
		return got
	}
	if early, late := path(true), path(false); fmt.Sprint(early) != fmt.Sprint(late) {
		t.Fatalf("with UpdateInput first the path is %v, without %v", early, late)
	}
}

func TestWheelAsksForNoFrameAtRest(t *testing.T) {
	r := newWheelRig(t, 16*time.Millisecond, 1)
	rest := func(name string) {
		t.Helper()
		r.frames(100) // past the thumb's hold and fade
		for range 5 {
			if soon, later := r.wantsFrame(); soon || later {
				t.Fatalf("%s: still asking for frames (soon %v, later %v)", name, soon, later)
			}
		}
	}
	rest("untouched")
	r.queue(rigNotch)
	if soon, _ := r.wantsFrame(); !soon {
		t.Fatal("a glide under way asked for no frame")
	}
	r.settle()
	if soon, _ := r.wantsFrame(); soon {
		t.Fatal("a finished glide still asks for a frame at once")
	}
	rest("after a glide")
	r.queue(rigNotch)
	r.frame()
	r.queue(-rigNotch)
	r.settle()
	rest("after a turn back")
	r.jump(20)
	r.queue(-rigNotch)
	r.settle()
	rest("after the top")
	r.jump(r.end() - 20)
	r.queue(rigNotch)
	r.settle()
	rest("after the bottom")
}

func TestWheelReducedMotionJumps(t *testing.T) {
	r := newWheelRig(t, 16*time.Millisecond, 1)
	r.s.ScrollTo(rigMid)
	r.frames(2)
	start := r.at()
	anim.SetReduce(true)
	r.queue(rigNotch)
	soon, _ := r.wantsFrame()
	if r.at() != start+rigNotch || r.s.wheel.owed != 0 || soon {
		t.Fatalf("reduced: moved %d, owed %v, asks at once %v", r.at()-start, r.s.wheel.owed, soon)
	}
	anim.SetReduce(false)
	r.queue(rigNotch)
	r.frame()
	anim.SetReduce(true) // switched on mid glide
	r.frame()
	r.wantAt(start+2*rigNotch, 0, "reduced mid glide")
	if r.s.wheel.owed != 0 {
		t.Fatalf("reduced mid glide still owes %v", r.s.wheel.owed)
	}
}

func TestWheelGivesWayToWhatTakesOver(t *testing.T) {
	glideTheme := NewTheme(palette.Signature(true), libtheme.Comfortable)
	row := func(r *wheelRig, i int) int { return r.distance(layout.Position{First: i}) }
	touch := func(r *wheelRig, kind pointer.Kind, y float32) {
		r.router.Queue(pointer.Event{Kind: kind, Source: pointer.Touch, PointerID: 7, Position: f32.Pt(100, y), Time: r.now.Sub(r.epoch)})
	}
	cases := []struct {
		name string
		take func(r *wheelRig, here int) int // returns where the list must rest
	}{
		{"ScrollTo", func(r *wheelRig, _ int) int { r.s.ScrollTo(3); return row(r, 3) }},
		{"AnchorTo", func(r *wheelRig, _ int) int { r.s.AnchorTo(40, -7); return row(r, 40) + 7 }},
		{"GlideTo", func(r *wheelRig, _ int) int { r.s.GlideTo(12, glideTheme.Motion.Move); return row(r, 12) }},
		{"SpringBy", func(r *wheelRig, here int) int { r.s.SpringBy(100); return here + 100 }},
		{"focus reveal", func(r *wheelRig, here int) int {
			r.router.ScrollFocus(image.Pt(0, 40))
			return here + 40
		}},
		{"touch press", func(r *wheelRig, here int) int {
			touch(r, pointer.Press, 350)
			r.frames(3)
			touch(r, pointer.Release, 350)
			return here
		}},
		{"touch drag", func(r *wheelRig, here int) int {
			touch(r, pointer.Press, 350)
			r.frame()
			for i := 1; i <= 8; i++ {
				touch(r, pointer.Move, 350-float32(i)*20)
				r.frame()
				// the first move past the slop takes the grab, the next pays all of it
				if i > 1 {
					r.wantAt(here+i*20, 1, "drag step %d", i)
				}
			}
			// a finger that stops before lifting flings nothing
			for range 12 {
				r.now = r.now.Add(30 * time.Millisecond)
				touch(r, pointer.Move, 190)
				r.frame()
			}
			touch(r, pointer.Release, 190)
			return here + 160
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			r := newWheelRig(t, 10*time.Millisecond, 1)
			r.focus = rigMid + 1
			r.s.ScrollTo(rigMid)
			r.frames(3)
			r.now = r.now.Add(time.Second)
			r.queue(rigNotch)
			r.frames(2)
			if r.s.wheel.owed == 0 {
				t.Fatal("nothing owed to take over")
			}
			want := test.take(r, r.at())
			r.settle()
			r.wantAt(want, 1, "%s", test.name)
			r.frames(30)
			r.wantAt(want, 1, "%s, later", test.name)
		})
	}
}

func TestWheelAFlingIsNotEased(t *testing.T) {
	r := newWheelRig(t, 10*time.Millisecond, 1)
	r.s.ScrollTo(rigMid)
	r.frames(2)
	r.queue(rigNotch)
	r.frames(2)
	touch := func(kind pointer.Kind, y float32) {
		r.router.Queue(pointer.Event{Kind: kind, Source: pointer.Touch, PointerID: 7, Position: f32.Pt(100, y), Time: r.now.Sub(r.epoch)})
	}
	touch(pointer.Press, 390)
	r.frame()
	for i := 1; i <= 10; i++ {
		touch(pointer.Move, 390-float32(i)*30)
		r.frame()
	}
	touch(pointer.Release, 90)
	before := r.at()
	for range 60 {
		r.frame()
		if r.s.wheel.owed != 0 {
			t.Fatal("a fling was eased")
		}
	}
	if r.at() <= before {
		t.Fatalf("no fling: %d then %d", before, r.at())
	}
}

func TestWheelNotchStopsAGlideAndAPinKeepsTheEase(t *testing.T) {
	r := newWheelRig(t, 10*time.Millisecond, 1)
	r.s.GlideTo(40, r.th.Motion.Move)
	r.frames(3)
	here := r.at()
	r.queue(rigNotch)
	r.frame()
	if r.s.Gliding() {
		t.Fatal("the wheel did not stop the glide")
	}
	r.settle()
	if got := r.at() - here; got < rigNotch || got > rigNotch+r.end()/10 {
		t.Fatalf("after the glide a notch moved %d", got)
	}

	// the queue pins the list where it stands on every frame of a reorder
	r.queue(rigNotch)
	here = r.at()
	r.frame()
	for range 60 {
		r.s.AnchorTo(r.s.Position.First, -r.s.Position.Offset)
		r.frame()
	}
	r.wantAt(here+rigNotch, 0, "a notch while pinned")
}

func TestWheelRowsChangeMidGlide(t *testing.T) {
	// glide starts a notch down from row rigMid and changes the rows under it
	glide := func(t *testing.T, change func(r *wheelRig), want func(r *wheelRig) int) {
		r := newWheelRig(t, 10*time.Millisecond, 1)
		r.s.ScrollTo(rigMid)
		r.frames(2)
		moved := r.travel
		r.queue(rigNotch)
		r.frames(2)
		change(r)
		r.settle()
		if got, w := r.travel-moved, want(r); got != w {
			t.Fatalf("travelled %d, want %d (at %d, %d rows)", got, w, r.at(), len(r.heights))
		}
		if r.s.wheel.owed != 0 {
			t.Fatalf("still owes %v", r.s.wheel.owed)
		}
		if soon, _ := r.wantsFrame(); soon {
			t.Fatal("still asking for frames")
		}
	}
	whole := func(*wheelRig) int { return rigNotch }
	t.Run("added below", func(t *testing.T) {
		glide(t, func(r *wheelRig) { r.heights = append(r.heights, 500, 500) }, whole)
	})
	t.Run("removed below", func(t *testing.T) {
		glide(t, func(r *wheelRig) { r.heights = r.heights[:80] }, whole)
	})
	t.Run("resized ahead", func(t *testing.T) {
		glide(t, func(r *wheelRig) {
			for i := rigMid + 1; i < rigMid+8; i++ {
				r.heights[i] = 31 + i%3
			}
		}, whole)
	})
	t.Run("resized behind", func(t *testing.T) {
		glide(t, func(r *wheelRig) {
			for i := range rigMid - 2 {
				r.heights[i] += 90
			}
		}, whole)
	})
	t.Run("the first row resized", func(t *testing.T) {
		glide(t, func(r *wheelRig) { r.heights[r.s.Position.First] += 200 }, whole)
	})
	t.Run("added at the end it is heading for", func(t *testing.T) {
		r := newWheelRig(t, 10*time.Millisecond, 1)
		r.jump(r.end() - 100)
		r.queue(rigNotch)
		r.frame()
		r.heights = append(r.heights, 400)
		r.settle()
		// what the old end refused at input time stays refused
		if got := r.at(); got > r.end()-300 || got < r.end()-450 {
			t.Fatalf("at %d of %d after rows arrived", got, r.end())
		}
	})
	t.Run("removed up to the viewport", func(t *testing.T) {
		r := newWheelRig(t, 10*time.Millisecond, 1)
		r.s.ScrollTo(rigMid)
		r.frames(2)
		r.queue(rigNotch)
		r.frames(2)
		r.heights = r.heights[:rigMid+2]
		r.settle()
		r.wantAt(r.end(), 0, "the list shrank under the glide")
		if r.s.wheel.owed != 0 {
			t.Fatalf("a tail: %v", r.s.wheel.owed)
		}
	})
	for _, left := range []int{0, 1, 3} {
		for _, d := range []float32{rigNotch, -rigNotch} {
			t.Run(fmt.Sprintf("%d rows left %+v", left, d), func(t *testing.T) {
				r := newWheelRig(t, 10*time.Millisecond, 1)
				r.s.ScrollTo(rigMid)
				r.frames(2)
				r.queue(d)
				r.frames(2)
				r.heights = r.heights[:left]
				r.settle()
				r.frames(60)
				if at := r.at(); at < 0 || at > r.end() || r.s.wheel.owed != 0 {
					t.Fatalf("at %d of %d, owed %v", at, r.end(), r.s.wheel.owed)
				}
			})
		}
	}
}

// swipe is a touchpad stream: a delta every 8 ms, small as it starts and ends.
func swipe(turn bool) (deltas []float32) {
	deltas = []float32{1, 2, 3, 5, 8, 11, 15, 19, 24, 29, 33, 38, 45, 55, 70, 90, 90, 90, 80, 70}
	for range 30 {
		deltas = append(deltas, 60)
	}
	for d := float32(50); d >= 1; d -= 3 {
		deltas = append(deltas, d)
	}
	if turn {
		for i := range 30 {
			deltas = append(deltas, -float32(2+i*3))
		}
	}
	return deltas
}

// grow gives the rig a list long enough for a whole swipe either way.
func (r *wheelRig) grow() {
	for len(r.heights) < 600 {
		r.heights = append(r.heights, unevenHeights[len(r.heights)%len(unevenHeights)])
	}
	r.frames(2)
	r.s.ScrollTo(300)
	r.frames(2)
	r.now = r.now.Add(time.Second)
}

// follow plays deltas at 125 Hz into frames dt apart, one of them hitch longer, and
// returns the furthest the list stood from the finger.
func follow(r *wheelRig, deltas []float32, dt, hitch time.Duration) int {
	const every = 8 * time.Millisecond
	start, began := r.at(), r.now.Sub(r.epoch)
	finger, next, worst := float32(0), 0, 0
	r.dt = dt
	for frame := 0; next < len(deltas); frame++ {
		if frame == 3 && hitch > 0 {
			r.now = r.now.Add(hitch)
		}
		for next < len(deltas) && began+time.Duration(next)*every <= r.now.Sub(r.epoch) {
			r.router.Queue(scrollAt(began+time.Duration(next)*every, deltas[next])...)
			finger += deltas[next] * r.px
			next++
		}
		r.frame()
		off := int(math.Abs(float64(float32(r.at()-start) - finger)))
		worst = max(worst, off)
		if r.s.wheel.owed != 0 {
			return 1 << 20 // the list is gliding behind the finger
		}
	}
	return worst
}

func TestWheelTouchpadStaysUnderTheFinger(t *testing.T) {
	for _, px := range []float32{1, 1.25, 2} {
		for _, fps := range []int{15, 20, 30, 40, 60, 120} {
			for _, hitch := range []time.Duration{0, 160 * time.Millisecond, 400 * time.Millisecond} {
				for _, down := range []float32{1, -1} {
					t.Run(fmt.Sprintf("%v/%dfps/hitch %v/%+v", px, fps, hitch, down), func(t *testing.T) {
						r := newWheelRig(t, 16*time.Millisecond, px)
						r.grow()
						deltas := swipe(true)
						for i := range deltas {
							deltas[i] *= down
						}
						if worst := follow(r, deltas, time.Second/time.Duration(fps), hitch); worst > 1 {
							t.Fatalf("stood %d px from the finger", worst)
						}
					})
				}
			}
		}
	}
}

// A swipe whose first frame already holds several events is read by their size, not
// by their sum.
func TestWheelAQuickSwipeFromTheFirstFrameIsNotANotch(t *testing.T) {
	for _, px := range []float32{1, 1.25, 2} {
		for _, down := range []float32{1, -1} {
			r := newWheelRig(t, 66*time.Millisecond, px)
			r.grow()
			start := r.at()
			r.queue(30*down, 30*down, 30*down, 30*down, 30*down, 30*down, 30*down, 30*down)
			r.frame()
			r.wantAt(start+int(240*down*px), 1, "x%v %+v: the first frame", px, down)
			if r.s.wheel.owed != 0 {
				t.Fatalf("x%v %+v: gliding behind the finger, owes %v", px, down, r.s.wheel.owed)
			}
		}
	}
}

func TestWheelAPauseEndsATouchpadGesture(t *testing.T) {
	for _, pause := range []time.Duration{140 * time.Millisecond, 150 * time.Millisecond, 160 * time.Millisecond, time.Second} {
		r := newWheelRig(t, 10*time.Millisecond, 1)
		r.s.ScrollTo(rigMid)
		r.frames(2)
		r.now = r.now.Add(time.Second)
		last := r.now.Sub(r.epoch)
		r.router.Queue(scrollAt(last, 10)...)
		r.frame()
		start := r.at()
		r.now = r.now.Add(pause)
		r.router.Queue(scrollAt(last+pause, rigNotch)...)
		r.frame()
		moved := r.at() - start
		if pause <= wheelPause && moved != rigNotch {
			t.Errorf("after %v the same swipe moved %d of %d at once", pause, moved, rigNotch)
		}
		if pause > wheelPause && (moved >= rigNotch || r.s.wheel.owed == 0) {
			t.Errorf("after %v a notch moved %d at once", pause, moved)
		}
	}
}

func TestWheelTouchDragStaysUnderTheFinger(t *testing.T) {
	for _, px := range []float32{1, 2} {
		for _, fps := range []int{15, 30, 60, 120} {
			for _, hitch := range []time.Duration{0, 250 * time.Millisecond} {
				t.Run(fmt.Sprintf("%v/%dfps/hitch %v", px, fps, hitch), func(t *testing.T) {
					r := newWheelRig(t, time.Second/time.Duration(fps), px)
					r.s.ScrollTo(50)
					r.frames(2)
					start, began := r.at(), r.now.Sub(r.epoch)
					touch := func(kind pointer.Kind, y float32, at time.Duration) {
						r.router.Queue(pointer.Event{Kind: kind, Source: pointer.Touch, PointerID: 7, Position: f32.Pt(100, y), Time: at})
					}
					const every = 8 * time.Millisecond
					touch(pointer.Press, 390, began)
					r.frame()
					y, next := float32(390), 1
					for frame := 0; next <= 60; frame++ {
						if frame == 3 && hitch > 0 {
							r.now = r.now.Add(hitch)
						}
						for next <= 60 && began+time.Duration(next)*every <= r.now.Sub(r.epoch) {
							y = 390 - float32(next*6)
							touch(pointer.Move, y, began+time.Duration(next)*every)
							next++
						}
						r.frame()
						// Gio's slop: the grab takes one move, then all of the way counts
						if finger := int(390 - y); next > 3 {
							r.wantAt(start+finger, 1, "finger at %d", finger)
						}
					}
				})
			}
		}
	}
}

// A page a little longer than its window: the end shortens every notch, so the list has
// never seen a whole one to take back.
func TestWheelShortListTurnsBack(t *testing.T) {
	for _, extra := range []int{40, 100, 149} {
		for _, down := range []float32{1, -1} {
			t.Run(fmt.Sprintf("%d px to scroll/%+v", extra, down), func(t *testing.T) {
				r := newWheelRig(t, 16*time.Millisecond, 1)
				r.heights = []int{rigView, extra}
				r.frames(3)
				from := 0
				if down < 0 {
					from = extra
					r.jump(from)
				}
				r.queue(down * rigNotch)
				r.frame()
				r.queue(-down * rigNotch) // turned back while the first is still gliding
				r.settle()
				r.wantAt(from, 0, "a notch and one back")
			})
		}
	}
}

// A notch that lands while another glides must start as the first one did, whatever the
// frame rate.
func TestWheelANotchMidGlidePaysByTimeToo(t *testing.T) {
	// arrival is where the list stands on the frame of a second notch, 200 ms after the first
	arrival := func(fps int) int {
		r := newWheelRig(t, time.Second/time.Duration(fps), 1)
		r.s.ScrollTo(rigMid)
		r.frames(2)
		start, began := r.at(), r.now
		r.queue(rigNotch)
		for r.now.Sub(began) <= 199*time.Millisecond {
			r.frame()
		}
		r.queue(rigNotch)
		r.frame()
		return r.at() - start
	}
	want := arrival(120)
	for _, fps := range []int{15, 30, 60} {
		if got := arrival(fps); got < want-8 || got > want+8 {
			t.Errorf("%d fps: %d px on the second notch's frame, %d at 120 fps", fps, got, want)
		}
	}
}
