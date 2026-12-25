package spatialpage

import (
	"context"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/spatial"
)

type harness struct {
	t      *testing.T
	page   *Page
	env    *env.Env
	ops    op.Ops
	router input.Router
	now    time.Time
	size   image.Point
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	anim.SetReduce(false)
	t.Cleanup(func() { anim.SetReduce(false) })
	stage := model.Spatial{
		Enabled: true, X: -.35, Depth: .3, Preset: "Mineral stage",
		Low:  model.SpatialPoint{X: -.35, Depth: .3},
		Mid:  model.SpatialPoint{X: -.35, Depth: .3},
		High: model.SpatialPoint{X: -.35, Depth: .3},
	}
	e := &env.Env{
		Th:       look.NewTheme(palette.Signature(true), libtheme.Comfortable),
		Overlays: new(look.Overlays),
		Store:    state.New(protocol.Snapshot{Spatial: stage}),
		Go:       func(run func(context.Context)) { run(context.Background()) },
	}
	page := New(env.Route{Kind: env.RouteSpatial}).(*Page)
	page.presetsLoaded = true
	return &harness{t: t, page: page, env: e, now: time.Unix(2000, 0), size: image.Pt(1000, 1100)}
}

func (h *harness) frame(w func(gtx layout.Context) layout.Dimensions) layout.Dimensions {
	h.ops.Reset()
	gtx := layout.Context{
		Ops: &h.ops, Source: h.router.Source(), Now: h.now,
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(h.size),
	}
	dims := w(gtx)
	h.router.Frame(&h.ops)
	h.now = h.now.Add(16 * time.Millisecond)
	return dims
}

func (h *harness) pageFrame() layout.Dimensions {
	return h.frame(func(gtx layout.Context) layout.Dimensions { return h.page.Layout(gtx, h.env) })
}

func TestSpatialPageRisesInAndThenDrawsNoFrames(t *testing.T) {
	h := newHarness(t)
	h.pageFrame()
	if _, ok := h.router.WakeupTime(); !ok {
		t.Fatal("the page's first frame asked for no other: its sections should rise in")
	}
	for range 60 {
		h.pageFrame()
	}
	h.now = h.now.Add(2 * time.Second)
	h.pageFrame()
	h.router.WakeupTime()
	h.pageFrame()
	if wake, ok := h.router.WakeupTime(); ok {
		t.Fatalf("a spatial page at rest still asks for a frame at %v", wake)
	}
}

func TestSpatialPageSplitBehindDrawsAndRests(t *testing.T) {
	h := newHarness(t)
	stage := model.Spatial{
		Enabled: true, Split: true, X: 0, Depth: .1,
		Low:  model.SpatialPoint{X: -.6, Depth: -.4},
		Mid:  model.SpatialPoint{X: 0, Depth: .1},
		High: model.SpatialPoint{X: .6, Depth: .5},
	}
	h.env.Store = state.New(protocol.Snapshot{Spatial: stage})
	h.page.initialized = false
	for range 60 {
		h.pageFrame()
	}
	h.now = h.now.Add(2 * time.Second)
	h.pageFrame()
	h.router.WakeupTime()
	h.pageFrame()
	if wake, ok := h.router.WakeupTime(); ok {
		t.Fatalf("a split spatial page at rest still asks for a frame at %v", wake)
	}
	if h.page.working.Low.Depth >= 0 || h.page.working.High.Depth <= 0 {
		t.Fatalf("split stage lost its behind/front bands: %#v", h.page.working)
	}
}

func TestSpatialPageFiguresFollowTheStage(t *testing.T) {
	h := newHarness(t)
	h.page.reconcile(h.env)
	h.page.updateFigures(h.env.Th)
	specs := make(map[string]string, len(h.page.specs))
	for _, spec := range h.page.specs {
		specs[spec.Label] = spec.Value
	}
	if specs["State"] != "On" || specs["Preset"] != "Mineral stage" || specs["Pan"] != "L 35" || specs["Depth"] != "0.30 front" || specs["Level"] != "-3.6 dB" {
		t.Fatalf("spec strip = %v", specs)
	}
	h.page.working.Enabled = false
	h.page.updateFigures(h.env.Th)
	for _, spec := range h.page.specs {
		if spec.Label == "State" && spec.Value != "Bypassed" {
			t.Fatalf("bypassed state reads %q", spec.Value)
		}
	}
	if h.page.caption != "Bypassed. The stage leaves the signal untouched." {
		t.Fatalf("bypassed caption = %q", h.page.caption)
	}

	// behind the listener: the readout says behind and the level drops further
	h.page.working.Enabled = true
	h.page.working.Depth = -.3
	h.page.working.Low = model.SpatialPoint{X: -.35, Depth: -.3}
	h.page.working.Mid = h.page.working.Low
	h.page.working.High = h.page.working.Low
	h.page.updateFigures(h.env.Th)
	specs = make(map[string]string, len(h.page.specs))
	for _, spec := range h.page.specs {
		specs[spec.Label] = spec.Value
	}
	if specs["Depth"] != "0.30 behind" || specs["Level"] != "-4.5 dB" {
		t.Fatalf("behind spec strip = %v", specs)
	}
	if !strings.Contains(h.page.caption, "behind") || !strings.Contains(h.page.caption, "Placed L 35") {
		t.Fatalf("behind caption = %q", h.page.caption)
	}

	// split bands: the specs name the selected band and the caption lists them
	h.page.working.Split = true
	h.page.working.Low = model.SpatialPoint{X: -.6, Depth: -.4}
	h.page.working.Mid = model.SpatialPoint{X: 0, Depth: .1}
	h.page.working.High = model.SpatialPoint{X: .6, Depth: .5}
	h.page.band = model.BandMid
	h.page.updateFigures(h.env.Th)
	specs = make(map[string]string, len(h.page.specs))
	for _, spec := range h.page.specs {
		specs[spec.Label] = spec.Value
	}
	if specs["Band"] != "Mid" || specs["Depth"] != "0.10 front" || specs["Pan"] != "Center" {
		t.Fatalf("split spec strip = %v", specs)
	}
	if !strings.Contains(h.page.caption, "Split bands: Low L 60, 0.40 behind") ||
		!strings.Contains(h.page.caption, "High R 60, 0.50 front") || !strings.Contains(h.page.caption, "Mid air rolls off") {
		t.Fatalf("split caption = %q", h.page.caption)
	}
}

func TestPresetGlideLandsAndUndoKeepsLaterEdits(t *testing.T) {
	h := newHarness(t)
	var undo func()
	h.env.Undoable = func(_ string, u func()) { undo = u }
	for range 30 {
		h.pageFrame()
	}
	before := h.page.working
	target := presetSpatial(model.SpatialPreset{Name: "Right stage", X: .55, Depth: .25}, true)
	h.frame(func(gtx layout.Context) layout.Dimensions {
		h.page.animateTo(gtx, h.env, target)
		h.page.offerUndo(h.env, "Switched to Right stage.", spatialChange{before: before, after: target})
		return layout.Dimensions{}
	})
	if !h.page.presetAnimating {
		t.Fatal("a preset switch did not glide")
	}
	for range 30 {
		h.pageFrame()
	}
	if h.page.presetAnimating || !spatialEqual(h.page.working, target) {
		t.Fatalf("preset glide landed at %+v, want %+v", h.page.working, target)
	}
	// an edit made after the switch survives its Undo
	h.page.working.X = .2
	h.page.working.Preset = ""
	undo()
	got := h.page.working
	if got.X != .2 || got.Preset != "" {
		t.Fatalf("undo wiped the later edit: %+v", got)
	}
	if got.Depth != before.Depth {
		t.Fatalf("undo left depth %.2f, want %.2f", got.Depth, before.Depth)
	}
}

func TestPresetGlideInterpolatesBandsAndBehind(t *testing.T) {
	h := newHarness(t)
	for range 30 {
		h.pageFrame()
	}
	target := presetSpatial(model.SpatialPreset{
		Name: "Mineral stage", X: 0, Depth: -.2, Split: true,
		Low:  model.SpatialPoint{X: -.6, Depth: -.4},
		Mid:  model.SpatialPoint{X: 0, Depth: .2},
		High: model.SpatialPoint{X: .6, Depth: .5},
	}, true)
	before := h.page.working
	h.frame(func(gtx layout.Context) layout.Dimensions {
		h.page.animateTo(gtx, h.env, target)
		return layout.Dimensions{}
	})
	// advance a few frames, before the 240 ms glide lands
	for range 4 {
		h.pageFrame()
	}
	early := h.page.working
	if !h.page.presetAnimating {
		t.Fatal("glide finished before the motion duration")
	}
	if !early.Split {
		t.Fatalf("split target not applied while gliding: %#v", early)
	}
	if early.Low.Depth >= before.Low.Depth || early.Low.Depth <= target.Low.Depth {
		t.Fatalf("low depth %.3f is not between %.3f and %.3f", early.Low.Depth, target.Low.Depth, before.Low.Depth)
	}
	if early.High.X <= before.High.X || early.High.X >= target.High.X {
		t.Fatalf("high x %.3f is not between %.3f and %.3f", early.High.X, before.High.X, target.High.X)
	}
	for range 30 {
		h.pageFrame()
	}
	if h.page.presetAnimating || !spatialEqual(h.page.working, target) {
		t.Fatalf("preset glide landed at %+v, want %+v", h.page.working, target)
	}
}

func TestUndoRestoresSplitAndCompletedBandsOnly(t *testing.T) {
	before := model.Spatial{
		Enabled: true, X: .1, Depth: .1,
		Low:  model.SpatialPoint{X: .1, Depth: .1},
		Mid:  model.SpatialPoint{X: .1, Depth: .1},
		High: model.SpatialPoint{X: .1, Depth: .1},
	}
	after := before
	after.Split = true
	after.Preset = "Mineral stage"
	after.Low = model.SpatialPoint{X: -.4, Depth: -.2}
	after.Mid = model.SpatialPoint{X: 0, Depth: .3}
	after.High = model.SpatialPoint{X: .5, Depth: .6}
	current := after
	current.High.X = .8
	current.Preset = ""
	got := revertChange(current, spatialChange{before: before, after: after})
	if got.Split != before.Split {
		t.Fatalf("undo left split %v, want %v", got.Split, before.Split)
	}
	if got.Low != before.Low || got.Mid != before.Mid {
		t.Fatalf("undo did not restore low/mid: %#v %#v, want %#v %#v", got.Low, got.Mid, before.Low, before.Mid)
	}
	if got.High.X != .8 || got.High.Depth != before.High.Depth {
		t.Fatalf("undo wiped the later high edit or kept the change: %#v", got.High)
	}
	if got.Preset != "" {
		t.Fatalf("undo restored a preset over a later edit: %q", got.Preset)
	}
	if got.Enabled != before.Enabled || got.X != before.X || got.Depth != before.Depth {
		t.Fatalf("undo left mix fields: %#v", got)
	}
	behind := model.Spatial{Split: true, Low: model.SpatialPoint{Depth: -.5}}
	text := describeSpatial(behind)
	if !strings.Contains(text, "Split bands") || !strings.Contains(text, "Low L") && !strings.Contains(text, "Low center") ||
		!strings.Contains(text, "0.50 behind") {
		t.Fatalf("describeSpatial(split behind) = %q", text)
	}
	if plain := describeSpatial(model.Spatial{X: -.2, Depth: -.3}); !strings.Contains(plain, "0.30 behind") {
		t.Fatalf("describeSpatial(behind) = %q", plain)
	}
}

func TestEnableSplitCopiesMixAndBandSelection(t *testing.T) {
	h := newHarness(t)
	p := h.page
	p.working = model.Spatial{Enabled: true, X: .3, Depth: -.4}
	p.band = model.BandMix
	p.enableSplit()
	want := model.SpatialPoint{X: .3, Depth: -.4}
	if p.working.Low != want || p.working.Mid != want || p.working.High != want {
		t.Fatalf("split bands = %#v %#v %#v", p.working.Low, p.working.Mid, p.working.High)
	}
	if p.band != model.BandLow || p.rootBand() != model.BandLow {
		t.Fatalf("band after split = %v", p.band)
	}
	if p.activeBand() != model.BandMix {
		t.Fatalf("unsplit active band = %v", p.activeBand())
	}
	p.working.Split = true
	if p.activeBand() != model.BandLow {
		t.Fatalf("split active band = %v, want low", p.activeBand())
	}
	custom := model.SpatialPoint{X: -.8, Depth: .7}
	p.working.Low = custom
	p.working.Mid = model.SpatialPoint{X: 0, Depth: .1}
	p.working.High = model.SpatialPoint{X: .9, Depth: .9}
	p.band = model.BandHigh
	p.enableSplit()
	if p.working.Low != custom || p.rootBand() != model.BandHigh || p.activeBand() != model.BandHigh {
		t.Fatalf("enableSplit overwrote existing bands or selection: %#v band %v", p.working, p.band)
	}
	if target := p.resetTarget(); target.Depth != spatial.Default().Depth || !target.Enabled || target.Split {
		t.Fatalf("reset target = %#v", target)
	}
}

func TestDialogsSpeakTheHubsDialogLanguage(t *testing.T) {
	h := newHarness(t)
	h.page.saveDialog.Open()
	h.page.deleteDialog.Open("Mineral stage")
	h.pageFrame()
	if h.page.saveDialog.save.Kind != kit.PlaqueGold {
		t.Fatalf("Save is plaque kind %d, want gold", h.page.saveDialog.save.Kind)
	}
	if h.page.deleteDialog.remove.Kind != kit.PlaqueDanger {
		t.Fatalf("Remove is plaque kind %d, want danger", h.page.deleteDialog.remove.Kind)
	}
	if h.page.saveDialog.cancel.Kind != kit.PlaqueQuiet || h.page.deleteDialog.cancel.Kind != kit.PlaqueQuiet {
		t.Fatal("dialog Cancel is not quiet")
	}
	if h.page.saveDialog.dialog.Width != 520 || h.page.deleteDialog.dialog.Width != 520 {
		t.Fatal("dialogs are not the Hub's 520")
	}
}
