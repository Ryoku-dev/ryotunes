package spatialpage

import (
	"context"
	"image"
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
	stage := model.Spatial{Enabled: true, X: -.35, Distance: .3, Preset: "Mineral stage"}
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

func TestSpatialPageFiguresFollowTheStage(t *testing.T) {
	h := newHarness(t)
	h.page.reconcile(h.env)
	h.page.updateFigures(h.env.Th)
	specs := make(map[string]string, len(h.page.specs))
	for _, spec := range h.page.specs {
		specs[spec.Label] = spec.Value
	}
	if specs["State"] != "On" || specs["Preset"] != "Mineral stage" || specs["Pan"] != "L 35" || specs["Distance"] != "0.30" || specs["Level"] != "-3.6 dB" {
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
}

func TestPresetGlideLandsAndUndoKeepsLaterEdits(t *testing.T) {
	h := newHarness(t)
	var undo func()
	h.env.Undoable = func(_ string, u func()) { undo = u }
	for range 30 {
		h.pageFrame()
	}
	before := h.page.working
	target := presetSpatial(model.SpatialPreset{Name: "Right stage", X: .55, Distance: .25}, true)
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
	if got.Distance != before.Distance {
		t.Fatalf("undo left distance %.2f, want %.2f", got.Distance, before.Distance)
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
