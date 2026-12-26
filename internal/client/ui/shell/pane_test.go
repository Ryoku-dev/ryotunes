package shell

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"reflect"
	"testing"
	"unsafe"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

var (
	paneWindow = image.Pt(560, 440)
	paneLoud   = color.NRGBA{R: 255, B: 255, A: 255}
	paneBody   = color.NRGBA{R: 40, G: 220, B: 90, A: 255}
	paneScales = []float32{1, 1.25, 1.3, 2}
)

// paneThemes runs f under every design, dark and light.
func paneThemes(t *testing.T, f func(t *testing.T, th *look.Theme), modes ...string) {
	if len(modes) == 0 {
		modes = []string{"dark", "light"}
	}
	for _, design := range []string{"lithic", "material", "adwaita", "fluent"} {
		for _, mode := range modes {
			t.Run(design+"/"+mode, func(t *testing.T) {
				t.Setenv("LITHIC_DESIGN", design)
				t.Setenv("LITHIC_MODE", mode)
				dir := t.TempDir()
				th := look.NewThemeFor(palette.ReadDesktop(palette.WithDirs(dir, dir, "/dev/null")), libtheme.Comfortable)
				if th.Planes().Side.A != 255 {
					t.Fatalf("the window paper is not opaque: %v", th.Planes().Side)
				}
				f(t, th)
			})
		}
	}
}

type paneCamera struct {
	t      *testing.T
	window *headless.Window
}

func newPaneCamera(t *testing.T) paneCamera {
	window, err := headless.NewWindow(paneWindow.X, paneWindow.Y)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(window.Release)
	return paneCamera{t, window}
}

func (c paneCamera) shot(scale float32, draw func(gtx layout.Context)) *image.RGBA {
	var ops op.Ops
	draw(layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(paneWindow)})
	if err := c.window.Frame(&ops); err != nil {
		c.t.Fatal(err)
	}
	picture := image.NewRGBA(image.Rectangle{Max: paneWindow})
	if err := c.window.Screenshot(picture); err != nil {
		c.t.Fatal(err)
	}
	return picture
}

// farPixels counts the pixels more than 8/255 apart and says where the first one is.
func farPixels(a, b *image.RGBA) (n int, at image.Point, worst int) {
	for i := 0; i < len(a.Pix); i += 4 {
		d := 0
		for k := range 4 {
			v := int(a.Pix[i+k]) - int(b.Pix[i+k])
			d = max(d, v, -v)
		}
		worst = max(worst, d)
		if d > 8 {
			if n == 0 {
				at = image.Pt(i/4%a.Rect.Dx(), i/4/a.Rect.Dx())
			}
			n++
		}
	}
	return n, at, worst
}

type paneCase struct {
	at          image.Rectangle
	top, bottom int
}

// paneCases are the panes a frame lays out, at this scale: the two cuts the layout passes,
// odd places and sizes, one with a square foot, and the smallest that still takes the new way.
func paneCases(gtx layout.Context, th *look.Theme) []paneCase {
	top, bottom := gtx.Dp(th.Cut.Large), gtx.Dp(th.Cut.Mid)
	if th.Engraved() {
		bottom = top
	}
	side := 0
	for _, corner := range look.Corners(gtx, th, image.Rect(0, 0, 400, 400), top, bottom, max(1, gtx.Dp(1))) {
		side = max(side, corner.Square.Dx())
	}
	return []paneCase{
		{image.Rect(13, 9, 527, 411), top, bottom},
		{image.Rect(2, 3, 551, 83), top, bottom},
		{image.Rect(7, 11, 196, 436), top, bottom},
		{image.Rect(40, 40, 141, 141), top, bottom},
		{image.Rect(21, 17, 320, 260), top, 0},
		{image.Rectangle{Min: image.Pt(31, 27), Max: image.Pt(31+2*side, 27+2*side)}, top, bottom},
		{image.Rectangle{Min: image.Pt(30, 26), Max: image.Pt(31+2*side, 27+2*side)}, top, bottom},
	}
}

func paneFill(size image.Point, ink color.NRGBA) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		paint.Fill(gtx.Ops, ink)
		return layout.Dimensions{Size: size}
	}
}

func paneEmpty(size image.Point) layout.Widget {
	return func(layout.Context) layout.Dimensions { return layout.Dimensions{Size: size} }
}

// A solid body ends where kit.Shape ends it.
func TestPaneCornersMatchTheKitsShape(t *testing.T) {
	camera := newPaneCamera(t)
	paneThemes(t, func(t *testing.T, th *look.Theme) {
		for _, scale := range paneScales {
			gtx := layout.Context{Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}}
			for _, c := range paneCases(gtx, th) {
				size := c.at.Size()
				bounds := image.Rectangle{Max: size}
				got := camera.shot(scale, func(gtx layout.Context) {
					paint.Fill(gtx.Ops, paneLoud)
					layoutAt(gtx, c.at.Min, size, func(gtx layout.Context) layout.Dimensions {
						return drawPane(gtx, th, bounds, c.top, c.bottom, paneLoud, paneFill(size, paneBody))
					})
				})
				top, bottom := paneCuts(bounds, c.top, c.bottom)
				want := camera.shot(scale, func(gtx layout.Context) {
					paint.Fill(gtx.Ops, paneLoud)
					layoutAt(gtx, c.at.Min, size, func(gtx layout.Context) layout.Dimensions {
						defer clip.Outline{Path: kit.Shape(gtx, th.Theme, bounds, top, top, bottom, bottom)}.Op().Push(gtx.Ops).Pop()
						return paneFill(size, paneBody)(gtx)
					})
				})
				if n, at, worst := farPixels(got, want); n > 0 {
					t.Errorf("x%v %v cuts %d/%d: %d pixels off kit.Shape, first at %v, worst %d", scale, c.at, c.top, c.bottom, n, at, worst)
				}
			}
		}
	})
}

// An empty pane on its own paper draws the line and fill the kit draws.
func TestPaneLineMatchesTheKits(t *testing.T) {
	camera := newPaneCamera(t)
	paneThemes(t, func(t *testing.T, th *look.Theme) {
		planes := th.Planes()
		for _, scale := range paneScales {
			gtx := layout.Context{Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}}
			for _, c := range paneCases(gtx, th) {
				size := c.at.Size()
				bounds := image.Rectangle{Max: size}
				got := camera.shot(scale, func(gtx layout.Context) {
					paint.Fill(gtx.Ops, planes.Side)
					layoutAt(gtx, c.at.Min, size, func(gtx layout.Context) layout.Dimensions {
						return drawPane(gtx, th, bounds, c.top, c.bottom, planes.Side, paneEmpty(size))
					})
				})
				top, bottom := paneCuts(bounds, c.top, c.bottom)
				want := camera.shot(scale, func(gtx layout.Context) {
					paint.Fill(gtx.Ops, planes.Side)
					layoutAt(gtx, c.at.Min, size, func(gtx layout.Context) layout.Dimensions {
						kit.FillCorners(gtx, th.Theme, bounds, top, top, bottom, bottom, planes.Pane)
						kit.StrokeCorners(gtx, th.Theme, bounds, top, top, bottom, bottom, max(1, gtx.Dp(1)), planes.PaneStroke)
						return layout.Dimensions{Size: size}
					})
				})
				if n, at, worst := farPixels(got, want); n > 0 {
					t.Errorf("x%v %v cuts %d/%d: %d pixels off the kit's line, first at %v, worst %d", scale, c.at, c.top, c.bottom, n, at, worst)
				}
			}
		}
	})
}

// Paper that shows through keeps the clip of the pane's shape.
func TestPaneOnClearPaperClipsToItsShape(t *testing.T) {
	camera := newPaneCamera(t)
	paneThemes(t, func(t *testing.T, th *look.Theme) {
		planes := th.Planes()
		clear := planes.Side
		clear.A = 200
		at := image.Rect(13, 9, 527, 411)
		size := at.Size()
		bounds := image.Rectangle{Max: size}
		for _, scale := range paneScales {
			shot := func(pane func(gtx layout.Context, top int) layout.Dimensions) *image.RGBA {
				return camera.shot(scale, func(gtx layout.Context) {
					paint.Fill(gtx.Ops, paneLoud)
					layoutAt(gtx, at.Min, size, func(gtx layout.Context) layout.Dimensions { return pane(gtx, gtx.Dp(th.Cut.Large)) })
				})
			}
			got := shot(func(gtx layout.Context, top int) layout.Dimensions {
				return drawPane(gtx, th, bounds, top, top, clear, paneFill(size, paneBody))
			})
			want := shot(func(gtx layout.Context, top int) layout.Dimensions {
				paintPlane(gtx, th, bounds, top, top, planes.Pane, planes.PaneStroke)
				return clipped(gtx, th, bounds, top, top, paneFill(size, paneBody))
			})
			if n, first, worst := farPixels(got, want); n > 0 {
				t.Errorf("x%v: %d pixels off the clipped pane, first at %v, worst %d", scale, n, first, worst)
			}
		}
	})
}

// Every small size: a pane its corners would fill keeps the clip of its shape, as the
// open panel passes through every width, and the next size up matches the kit.
func TestPaneSmallSizesDrawAsTheClippedPane(t *testing.T) {
	camera := newPaneCamera(t)
	paneThemes(t, func(t *testing.T, th *look.Theme) {
		planes := th.Planes()
		for _, scale := range []float32{1, 2} {
			gtx := layout.Context{Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}}
			top := gtx.Dp(th.Cut.Large)
			tiny, shaped := 0, 0
			for n := 1; n <= 3*top; n++ {
				for _, size := range []image.Point{{X: n, Y: n}, {X: 200, Y: n}, {X: n, Y: 200}} {
					bounds := image.Rectangle{Max: size}
					cutTop, cutBottom := paneCuts(bounds, top, top)
					side := 0
					for _, corner := range look.Corners(gtx, th, bounds, cutTop, cutBottom, max(1, gtx.Dp(1))) {
						side = max(side, corner.Square.Dx())
					}
					fallback := size.X < 2*side || size.Y < 2*side
					shot := func(pane layout.Widget) *image.RGBA {
						return camera.shot(scale, func(gtx layout.Context) {
							paint.Fill(gtx.Ops, planes.Side)
							layoutAt(gtx, image.Pt(30, 30), size, pane)
						})
					}
					same := func(what string, body, want layout.Widget) {
						got := shot(func(gtx layout.Context) layout.Dimensions {
							return drawPane(gtx, th, bounds, top, top, planes.Side, body)
						})
						if off, first, worst := farPixels(got, shot(want)); off > 0 {
							t.Fatalf("x%v %v %s: %d pixels off, first at %v, worst %d", scale, size, what, off, first, worst)
						}
					}
					kitPlane := func(gtx layout.Context) layout.Dimensions {
						paintPlane(gtx, th, bounds, top, top, planes.Pane, planes.PaneStroke)
						return layout.Dimensions{Size: size}
					}
					if fallback {
						tiny++
						same("under its corners", paneFill(size, paneBody), func(gtx layout.Context) layout.Dimensions {
							kitPlane(gtx)
							return clipped(gtx, th, bounds, top, top, paneFill(size, paneBody))
						})
						continue
					}
					shaped++
					same("outline", paneFill(size, paneBody), func(gtx layout.Context) layout.Dimensions {
						defer clip.Outline{Path: kit.Shape(gtx, th.Theme, bounds, cutTop, cutTop, cutBottom, cutBottom)}.Op().Push(gtx.Ops).Pop()
						return paneFill(size, paneBody)(gtx)
					})
					same("line", paneEmpty(size), kitPlane)
				}
			}
			if tiny == 0 || shaped == 0 {
				t.Fatalf("x%v: %d panes under their corners, %d over", scale, tiny, shaped)
			}
		}
	}, "dark")
}

func TestPaneLeavesNoPaneSizedMask(t *testing.T) {
	paneThemes(t, func(t *testing.T, th *look.Theme) {
		size := image.Pt(1600, 1000)
		bounds := image.Rectangle{Max: size}
		for _, scale := range paneScales {
			record := func(paper color.NRGBA) int {
				var ops op.Ops
				gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(size)}
				top := gtx.Dp(th.Cut.Large)
				layoutAt(gtx, image.Pt(10, 10), size, func(gtx layout.Context) layout.Dimensions {
					return drawPane(gtx, th, bounds, top, top, paper, paneFill(size, paneBody))
				})
				return largestMask(&ops, image.Rectangle{Max: image.Pt(1700, 1100)})
			}
			// the clip of a shape is what the measure must see
			clear := th.Planes().Side
			clear.A = 200
			if got := record(clear); got < 1500*900 {
				t.Fatalf("x%v: the measure missed a shape clip: largest mask %d px", scale, got)
			}
			if got := record(th.Planes().Side); got >= 1<<16 {
				t.Errorf("x%v: a pane records a mask of %d px", scale, got)
			}
		}
	})
}

// largestMask is the area of the largest path mask Gio's renderer would make for ops: a path's
// mask covers what is painted under it, inside every clip above. It reads the op stream of
// gioui.org 0.10.3, which needs no GPU.
func largestMask(ops *op.Ops, viewport image.Rectangle) int {
	w := maskWalk{viewport: viewport, saved: map[uint32]f32.Affine2D{}, now: f32.AffineId()}
	data := reflect.ValueOf(&ops.Internal).Elem()
	w.walk(data, 0, 0, len(data.FieldByName("data").Bytes()))
	largest := 0
	for _, mask := range w.masks {
		largest = max(largest, mask.Dx()*mask.Dy())
	}
	return largest
}

type maskClip struct {
	within image.Rectangle
	path   int // index into masks, -1 for a rectangle
}

type maskWalk struct {
	viewport image.Rectangle
	now      f32.Affine2D
	stack    []f32.Affine2D
	saved    map[uint32]f32.Affine2D
	clips    []maskClip
	masks    []image.Rectangle
	path     bool
}

// sizes and refs of internal/ops, from TypeMacro (200) on
var maskOps = [...]struct{ size, refs int }{
	{9, 0}, {17, 1}, {1, 0}, {26, 0}, {1, 0}, {5, 0}, {1, 0}, {2, 2}, {1, 0}, {5, 0},
	{25, 0}, {1, 0}, {1, 0}, {1, 1}, {2, 1}, {5, 0}, {5, 0}, {1, 0}, {19, 0}, {1, 0},
	{2, 0}, {9, 0}, {5, 0}, {1, 1}, {1, 1}, {2, 0}, {2, 0}, {2, 0}, {2, 0},
}

func (w *maskWalk) walk(ops reflect.Value, pc, ref, end int) {
	data := ops.FieldByName("data").Bytes()
	refs := ops.FieldByName("refs")
	le := binary.LittleEndian
	for pc < end {
		kind := int(data[pc]) - 200
		d := data[pc:]
		switch kind {
		case 0: // macro: skip its definition
			if to := int(le.Uint32(d[1:])); to != 0 {
				pc, ref = to, int(le.Uint32(d[5:]))
				continue
			}
			return
		case 1: // call
			field := refs.Index(ref)
			other := reflect.ValueOf(reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().Interface()).Elem()
			w.walk(other, int(le.Uint32(d[1:])), int(le.Uint32(d[5:])), int(le.Uint32(d[9:])))
		case 3: // transform
			v := func(i int) float32 { return math.Float32frombits(le.Uint32(d[2+4*i:])) }
			if d[1] != 0 {
				w.stack = append(w.stack, w.now)
			}
			w.now = w.now.Mul(f32.NewAffine2D(v(0), v(1), v(2), v(3), v(4), v(5)))
		case 4:
			w.now, w.stack = w.stack[len(w.stack)-1], w.stack[:len(w.stack)-1]
		case 8: // paint
			area := w.viewport
			if n := len(w.clips); n > 0 {
				area = w.clips[n-1].within
			}
			for _, c := range w.clips {
				if c.path >= 0 && !area.Empty() {
					w.masks[c.path] = w.masks[c.path].Union(area)
				}
			}
		case 15: // save
			w.saved[le.Uint32(d[1:])] = w.now
		case 16: // load
			w.now = w.saved[le.Uint32(d[1:])]
		case 17: // a path's segments fill the rest of its macro
			return
		case 18: // clip
			at := func(i int) float32 { return float32(int32(le.Uint32(d[1+4*i:]))) }
			a, b := w.now.Transform(f32.Pt(at(0), at(1))), w.now.Transform(f32.Pt(at(2), at(3)))
			within := image.Rect(int(math.Floor(float64(a.X))), int(math.Floor(float64(a.Y))), int(math.Ceil(float64(b.X))), int(math.Ceil(float64(b.Y))))
			above := w.viewport
			if n := len(w.clips); n > 0 {
				above = w.clips[n-1].within
			}
			c := maskClip{within: within.Intersect(above), path: -1}
			if w.path {
				c.path, w.path = len(w.masks), false
				w.masks = append(w.masks, image.Rectangle{})
			}
			w.clips = append(w.clips, c)
		case 19:
			w.clips = w.clips[:len(w.clips)-1]
		case 21:
			w.path = true
		}
		pc, ref = pc+maskOps[kind].size, ref+maskOps[kind].refs
	}
}
