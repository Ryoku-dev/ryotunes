package look

import (
	"image"
	"math"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestSpatialMapPointerHoldsTheSourceExactlyUnderIt(t *testing.T) {
	h := newMotionHarness(t)
	h.size = image.Pt(400, 240)
	stage := model.Spatial{Enabled: true, X: 0, Distance: .15}
	var stageMap SpatialMap
	draw := func(gtx layout.Context) {
		stageMap.Layout(gtx, h.theme, &stage, 240)
	}
	h.frame(draw)
	bounds := spatialPlotBounds(layout.Context{Metric: h.metric()}, h.size)
	start := f32.Pt(float32(bounds.Min.X)+float32(bounds.Dx())*.6, float32(bounds.Max.Y)-float32(bounds.Dy())*.3)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Buttons: pointer.ButtonPrimary, Position: start})
	h.frame(draw)
	if stage.Preset != "" {
		t.Fatalf("pressing the stage left preset %q", stage.Preset)
	}
	to := f32.Pt(float32(bounds.Min.X)+float32(bounds.Dx())*.25, float32(bounds.Max.Y)-float32(bounds.Dy())*.8)
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 1, Buttons: pointer.ButtonPrimary, Position: to})
	h.frame(draw)
	wantX := math.Round((float64((to.X-float32(bounds.Min.X))/float32(bounds.Dx()))*2-1)*1000) / 1000
	wantDistance := math.Round(float64((float32(bounds.Max.Y)-to.Y)/float32(bounds.Dy()))*1000) / 1000
	if math.Abs(stage.X-wantX) > .0015 || math.Abs(stage.Distance-wantDistance) > .0015 {
		t.Fatalf("dragged to x %.3f distance %.3f, want under the pointer %.3f and %.3f", stage.X, stage.Distance, wantX, wantDistance)
	}
	if stageMap.chasing {
		t.Fatal("a held source lagged behind the pointer (R2)")
	}
	h.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Position: to})
	h.frame(draw)
	h.settled("stage after a drag", draw)
}

func TestSpatialMapKeysGlideWithoutOvershoot(t *testing.T) {
	h := newMotionHarness(t)
	h.size = image.Pt(400, 240)
	stage := model.Spatial{Enabled: true, X: 0, Distance: .15}
	var stageMap SpatialMap
	draw := func(gtx layout.Context) { stageMap.Layout(gtx, h.theme, &stage, 240) }
	h.settled("stage at rest", draw)
	bounds := spatialPlotBounds(layout.Context{Metric: h.metric()}, h.size)
	center := f32.Pt(float32(bounds.Min.X)+float32(bounds.Dx())/2, float32(bounds.Max.Y)-float32(bounds.Dy())*.3)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Buttons: pointer.ButtonPrimary, Position: center})
	h.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Position: center})
	h.frame(draw)
	held := stage.X
	h.router.Queue(key.Event{Name: key.NameRightArrow, State: key.Press})
	h.frame(draw)
	if stage.X <= held {
		t.Fatalf("focused Right arrow did not move the source: %.3f", stage.X)
	}
	target := stage.X
	h.advance(16 * time.Millisecond)
	h.frame(draw)
	if !stageMap.chasing {
		t.Fatal("a key step jumped the source instead of gliding it")
	}
	if shown := stageMap.display.X; shown <= held || shown >= target {
		t.Fatalf("gliding source shows %.3f, want between %.3f and %.3f", shown, held, target)
	}
	h.router.Queue(key.Event{Name: key.NameRightArrow, State: key.Release})
	for range 50 {
		h.advance(16 * time.Millisecond)
		h.frame(draw)
		if shown := stageMap.display.X; shown < held || shown > target+.0001 {
			t.Fatalf("glide overshot: %.3f outside %.3f..%.3f", shown, held, target)
		}
	}
	h.settled("stage after a key step", draw)
	if stageMap.chasing {
		t.Fatal("the glide had not landed")
	}
}

func TestSpatialMapHoverGrowsTheSourceAndSettles(t *testing.T) {
	h := newMotionHarness(t)
	h.size = image.Pt(400, 240)
	stage := model.Spatial{Enabled: true, X: 0, Distance: .15}
	var stageMap SpatialMap
	draw := func(gtx layout.Context) { stageMap.Layout(gtx, h.theme, &stage, 240) }
	h.frame(draw)
	bounds := spatialPlotBounds(layout.Context{Metric: h.metric()}, h.size)
	point := spatialPoint(stage, bounds)
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 1, Position: point})
	h.frame(draw)
	h.advance(60 * time.Millisecond)
	h.frame(draw)
	if hover := stageMap.hover.Value(layout.Context{Now: h.now}); hover <= 0 || hover >= 1 {
		t.Fatalf("hover 60 ms in = %.2f, want it on its way (120 ms on OutCubic)", hover)
	}
	h.settled("hovered stage", draw)
	h.router.Queue(pointer.Event{Kind: pointer.Leave, Source: pointer.Mouse, PointerID: 1, Position: f32.Pt(-10, -10)})
	h.frame(draw)
	h.settled("left stage", draw)
	if hover := stageMap.hover.Value(layout.Context{Now: h.now}); hover != 0 {
		t.Fatalf("hover after leaving = %.2f, want 0", hover)
	}
}

func TestSpatialFormattingAndPreview(t *testing.T) {
	if got := FormatPan(0); got != "Center" {
		t.Fatalf("FormatPan(0) = %q", got)
	}
	if got := FormatPan(-.35); got != "L 35" {
		t.Fatalf("FormatPan(-.35) = %q", got)
	}
	if got := FormatPan(.9); got != "R 90" {
		t.Fatalf("FormatPan(.9) = %q", got)
	}
	if got := FormatDistance(.3); got != "0.30" {
		t.Fatalf("FormatDistance(.3) = %q", got)
	}
	h := newMotionHarness(t)
	stage := model.Spatial{Enabled: true, X: -.55, Distance: .25}
	draw := func(gtx layout.Context) {
		h.size = image.Pt(120, 48)
		SpatialPreview(gtx, h.theme, stage, 48)
	}
	h.settled("spatial preview", draw)
}
