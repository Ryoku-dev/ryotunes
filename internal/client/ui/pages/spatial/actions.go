package spatialpage

import (
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/spatial"
)

const spatialDragInterval = 80 * time.Millisecond

// Leave goes back to where the spatial page was opened, or to Settings,
// Sound when it is the first page the window shows and there is no way back.
func (p *Page) Leave(e *env.Env) {
	if e.Nav.CanBack() {
		e.Nav.Back()
		return
	}
	e.Nav.Replace(env.Route{Kind: env.RouteSettings, Title: "Settings", Params: "sound"})
}

func (p *Page) reconcile(e *env.Env) {
	current := e.Store.Snapshot().Spatial
	if !p.initialized {
		p.working = current
		p.initialized = true
		return
	}
	if p.dragging || p.presetAnimating {
		return
	}
	if p.pending {
		if spatialEqual(current, p.submitted) {
			p.pending = false
			p.working = current
		}
		return
	}
	if !p.dirty && !spatialEqual(current, p.working) {
		p.working = current
	}
}

func (p *Page) loadPresets(e *env.Env) {
	if p.presetsLoaded || p.presetsLoading {
		return
	}
	p.presetsLoading = true
	act.Call[[]model.SpatialPreset](e, protocol.MethodListSpatialPresets, protocol.Null{}, func(presets []model.SpatialPreset, err error) {
		p.presetsLoading = false
		if err != nil {
			if e.Toast != nil {
				e.Toast(i18n.T("Could not load spatial presets"), env.ToastError)
			}
			return
		}
		p.presets = append(p.presets[:0], presets...)
		p.presetsLoaded = true
	})
}

func (p *Page) submit(e *env.Env) {
	p.dirty = false
	p.pending = true
	p.submitted = p.working
	if p.requestInFlight {
		p.requestQueued = true
		return
	}
	p.dispatchSubmit(e)
}

func (p *Page) dispatchSubmit(e *env.Env) {
	value := p.submitted
	p.requestInFlight = true
	p.requestSeq++
	sequence := p.requestSeq
	act.Call[model.Spatial](e, protocol.MethodSetSpatial, value, func(accepted model.Spatial, err error) {
		if sequence != p.requestSeq {
			return
		}
		p.requestInFlight = false
		if err != nil {
			if e.Toast != nil {
				e.Toast(err.Error(), env.ToastError)
			}
			if p.requestQueued {
				p.requestQueued = false
				p.dispatchSubmit(e)
				return
			}
			p.pending = false
			if !p.dragging && !p.dirty {
				p.working = e.Store.Snapshot().Spatial
			}
			return
		}
		if p.requestQueued {
			p.requestQueued = false
			p.dispatchSubmit(e)
			return
		}
		p.submitted = accepted
		if !p.dragging && !p.dirty && !p.presetAnimating {
			p.working = accepted
		}
	})
}

func (p *Page) markEdit(gtx layout.Context, e *env.Env, dragging, release bool) {
	p.working.Preset = ""
	p.dirty = true
	p.dragging = dragging
	if release {
		p.dragging = false
		p.applyAt = time.Time{}
		p.submit(e)
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	if !dragging {
		p.submit(e)
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	if p.applyAt.IsZero() || !gtx.Now.Before(p.applyAt) {
		p.submit(e)
		p.applyAt = gtx.Now.Add(spatialDragInterval)
	}
	gtx.Execute(op.InvalidateCmd{At: p.applyAt})
}

func (p *Page) flushDrag(gtx layout.Context, e *env.Env) {
	if !p.dragging || !p.dirty || p.applyAt.IsZero() {
		return
	}
	if gtx.Now.Before(p.applyAt) {
		gtx.Execute(op.InvalidateCmd{At: p.applyAt})
		return
	}
	p.submit(e)
	p.applyAt = gtx.Now.Add(spatialDragInterval)
	gtx.Execute(op.InvalidateCmd{At: p.applyAt})
}

func presetSpatial(preset model.SpatialPreset, enabled bool) model.Spatial {
	return spatial.PresetStage(preset, enabled)
}

func lerp(from, to, progress float64) float64 {
	return from + (to-from)*progress
}

func interpolatePoint(from, to model.SpatialPoint, progress float64) model.SpatialPoint {
	return model.SpatialPoint{
		X:     lerp(from.X, to.X, progress),
		Depth: lerp(from.Depth, to.Depth, progress),
	}
}

func interpolateSpatial(from, target model.Spatial, progress float64) model.Spatial {
	if progress >= 1 {
		return target
	}
	work := target
	work.X = lerp(from.X, target.X, progress)
	work.Depth = lerp(from.Depth, target.Depth, progress)
	work.Low = interpolatePoint(from.Low, target.Low, progress)
	work.Mid = interpolatePoint(from.Mid, target.Mid, progress)
	work.High = interpolatePoint(from.High, target.High, progress)
	if progress < .5 {
		work.Preset = from.Preset
	}
	return work
}

// animateTo moves the placement to target as the Hub moves a value it sets:
// 240 ms (th.Motion.Move) on OutCubic, the readouts rolling once to the
// values it lands on.
func (p *Page) animateTo(gtx layout.Context, e *env.Env, target model.Spatial) {
	p.presetFrom = p.working
	p.presetTarget = target
	p.presetTween = anim.Tween{Duration: e.Th.Motion.Move, Ease: e.Th.Ease}
	p.presetTween.Set(gtx, 0)
	p.presetTween.Set(gtx, 1)
	p.presetAnimating = true
	p.pending = false
}

// settledSpatial is the placement once any preset still gliding has landed:
// what an action changes from.
func (p *Page) settledSpatial() model.Spatial {
	if p.presetAnimating {
		return p.presetTarget
	}
	return p.working
}

func (p *Page) advancePreset(gtx layout.Context, e *env.Env) {
	if !p.presetAnimating {
		return
	}
	progress := float64(p.presetTween.Value(gtx))
	if progress >= 1 {
		p.working = p.presetTarget
		p.presetAnimating = false
		p.submit(e)
		return
	}
	p.working = interpolateSpatial(p.presetFrom, p.presetTarget, progress)
}

func (p *Page) resetTarget() model.Spatial {
	stage := spatial.Default()
	stage.Enabled = p.working.Enabled
	return stage
}

// spatialChange is one action an Undo can take back: the placement before
// and after it.
type spatialChange struct {
	before, after model.Spatial
}

func revertPoint(current, after, before model.SpatialPoint) model.SpatialPoint {
	out := current
	if out.X == after.X {
		out.X = before.X
	}
	if out.Depth == after.Depth {
		out.Depth = before.Depth
	}
	return out
}

// revertChange takes back only what change did to current, leaving every
// edit made since: each value that still reads as the change left it goes
// back where it was.
func revertChange(current model.Spatial, change spatialChange) model.Spatial {
	out := current
	before, after := change.before, change.after
	if out.Enabled == after.Enabled {
		out.Enabled = before.Enabled
	}
	if out.X == after.X {
		out.X = before.X
	}
	if out.Depth == after.Depth {
		out.Depth = before.Depth
	}
	if out.Preset == after.Preset {
		out.Preset = before.Preset
	}
	if out.Split == after.Split {
		out.Split = before.Split
	}
	out.Low = revertPoint(out.Low, after.Low, before.Low)
	out.Mid = revertPoint(out.Mid, after.Mid, before.Mid)
	out.High = revertPoint(out.High, after.High, before.High)
	return out
}

// offerUndo shows the change as a Hub notice whose Undo takes it back at
// once, whether or not the page is showing. Without the notice host it says
// what happened as a plain toast.
func (p *Page) offerUndo(e *env.Env, message string, change spatialChange) {
	if e.Undoable == nil {
		if e.Toast != nil {
			e.Toast(message, env.ToastSuccess)
		}
		return
	}
	e.Undoable(message, func() { p.undoChange(e, change) })
}

func (p *Page) undoChange(e *env.Env, change spatialChange) {
	p.reconcile(e)
	if p.presetAnimating {
		p.working = p.presetTarget
		p.presetAnimating = false
	}
	p.working = revertChange(p.working, change)
	p.submit(e)
}

// describeSpatial writes a placement for a notice sentence.
func describeSpatial(stage model.Spatial) string {
	if stage.Split {
		return i18n.Tf("Split bands · Low %s · Mid %s · High %s",
			placementText(stage.Low), placementText(stage.Mid), placementText(stage.High))
	}
	return i18n.Tf("%s · %s", look.FormatPan(stage.X), look.FormatDepth(stage.Depth))
}
