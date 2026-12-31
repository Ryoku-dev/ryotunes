package chrome

import (
	"image"
	"slices"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// switcherSlots is how many sources the switcher shows while it can.
const switcherSlots = 4

var topProviders = [...]model.Provider{
	model.ProviderYouTube,
	model.ProviderSpotify,
	model.ProviderSoundCloud,
	model.ProviderTidal,
	model.ProviderSubsonic,
}

type providerCell struct {
	click kit.Click
	wash  look.RowWash
	plane kit.PressPlane
	tip   look.Tip
}

type providerSwitcher struct {
	cells   [len(topProviders)]providerCell
	compact providerCell
	menu    kit.Menu
	menuTag struct{}
	plate   anim.Tween

	display     model.Provider
	previous    model.Provider
	pending     bool
	acknowledge bool
	generation  uint64
}

func providerIndex(provider model.Provider) int {
	for index, candidate := range topProviders {
		if provider == candidate {
			return index
		}
	}
	return -1
}

// dropOrder is which signed-out source makes room for Subsonic first: those
// that play nothing without an account go before those that do.
var dropOrder = []model.Provider{
	model.ProviderTidal,
	model.ProviderSpotify,
	model.ProviderSoundCloud,
	model.ProviderYouTube,
}

// shownProviders lists the switcher's sources. Subsonic appears only once it is
// signed in or chosen, in the place of a source that is neither. With all of
// the others signed in there is no place to give up, so it is added.
func shownProviders(snapshot state.State, active model.Provider) []model.Provider {
	shown := slices.Clone(topProviders[:])
	if !snapshot.Subsonic.SignedIn && active != model.ProviderSubsonic {
		return slices.DeleteFunc(shown, func(p model.Provider) bool { return p == model.ProviderSubsonic })
	}
	for _, drop := range dropOrder {
		if len(shown) > switcherSlots && drop != active && !providerSignedIn(snapshot, drop) {
			shown = slices.DeleteFunc(shown, func(p model.Provider) bool { return p == drop })
		}
	}
	return shown
}

// switcherWidth is 40 per cell, with 4 between cells and at each end.
func switcherWidth(cells int) unit.Dp { return unit.Dp(44*cells + 4) }

func providerSignedIn(snapshot state.State, provider model.Provider) bool {
	switch provider {
	case model.ProviderYouTube:
		return snapshot.Auth.SignedIn
	case model.ProviderSpotify:
		return snapshot.Spotify.SignedIn
	case model.ProviderSoundCloud:
		return snapshot.SoundCloud.SignedIn
	case model.ProviderTidal:
		return snapshot.Tidal.SignedIn
	case model.ProviderSubsonic:
		return snapshot.Subsonic.SignedIn
	default:
		return true
	}
}

func providerTip(snapshot state.State, provider model.Provider) string {
	status := i18n.T("Not signed in")
	if providerSignedIn(snapshot, provider) {
		status = i18n.T("Signed in")
	}
	return look.ProviderName(provider) + " · " + status
}

func (switcher *providerSwitcher) active(gtx layout.Context, e *env.Env, snapshot state.State) model.Provider {
	if switcher.display == "" {
		switcher.display = snapshot.Provider
	}
	if switcher.pending && switcher.acknowledge && snapshot.Provider == switcher.display {
		switcher.pending = false
		switcher.acknowledge = false
	}
	if !switcher.pending {
		switcher.display = snapshot.Provider
	}
	if switcher.display == "" {
		switcher.display = model.ProviderYouTube
	}
	e.Th.SetProvider(gtx, switcher.display)
	return switcher.display
}

func (switcher *providerSwitcher) choose(gtx layout.Context, e *env.Env, snapshot state.State, provider model.Provider) {
	if provider == switcher.display || e == nil {
		return
	}
	switcher.generation++
	generation := switcher.generation
	switcher.previous = snapshot.Provider
	if switcher.pending {
		switcher.previous = switcher.display
	}
	switcher.display = provider
	switcher.pending = true
	switcher.acknowledge = false
	e.Th.SetProvider(gtx, provider)
	act.Call[protocol.ProviderResult](e, protocol.MethodSetProvider, protocol.ProviderParams{Provider: provider}, func(result protocol.ProviderResult, err error) {
		if generation != switcher.generation {
			return
		}
		if err != nil {
			switcher.display = switcher.previous
			switcher.pending = false
			switcher.acknowledge = false
			if e.Toast != nil {
				e.Toast(i18n.Tf("Could not switch to %s: %v", look.ProviderName(provider), err), env.ToastError)
			}
			return
		}
		switcher.acknowledge = true
		if result.Provider != "" {
			switcher.display = result.Provider
		}
	})
}

// providerGlyphCell draws one provider's mark: the provider's own ink while chosen, the
// Hub's row wash under the pointer, the glyph at .86 while pressed.
func providerGlyphCell(gtx layout.Context, e *env.Env, cell *providerCell, provider model.Provider, active bool, size image.Point) layout.Dimensions {
	gtx.Constraints = layout.Exact(size)
	return cell.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		enabled := gtx.Source.Enabled()
		hover, _ := cell.wash.Update(gtx, e.Th, enabled && cell.click.Hovered() && !active, enabled && cell.click.Pressed())
		bounds := image.Rectangle{Max: size}
		cut := gtx.Dp(e.Th.PlateCut())
		corner := e.Th.Spec().Corner.IconButton
		if e.Th.Engraved() {
			cell.wash.Paint(gtx, e.Th, bounds, cut)
		} else if !active {
			cell.plane.Wash(gtx, e.Th.Theme, &cell.click, bounds, corner, false)
		}
		ink := palette.Mix(e.Th.R.Fg3, e.Th.R.Fg2, hover)
		if active {
			ink = e.Th.Src.Ink
		}
		glyphSize := gtx.Dp(20)
		scale := cell.wash.GlyphScale()
		at := op.Offset(image.Pt((size.X-glyphSize)/2, (size.Y-glyphSize)/2)).Push(gtx.Ops)
		glyphGtx := gtx
		glyphGtx.Constraints = layout.Exact(image.Pt(glyphSize, glyphSize))
		if scale != 1 {
			centre := f32.Pt(float32(glyphSize)/2, float32(glyphSize)/2)
			stack := op.Affine(f32.AffineId().Scale(centre, f32.Pt(scale, scale))).Push(gtx.Ops)
			look.ProviderGlyph(e.Th, provider, 20, ink)(glyphGtx)
			stack.Pop()
		} else {
			look.ProviderGlyph(e.Th, provider, 20, ink)(glyphGtx)
		}
		at.Pop()
		if !e.Th.Engraved() {
			cell.plane.Ring(gtx, e.Th.Theme, &cell.click, bounds, corner)
		} else if gtx.Focused(&cell.click.Clickable) {
			kit.FocusRing(gtx, e.Th.Theme, bounds, cut)
		}
		return layout.Dimensions{Size: size}
	})
}

func (switcher *providerSwitcher) handleExpanded(gtx layout.Context, e *env.Env, snapshot state.State) {
	// cells follow their provider, not their position
	for index := range switcher.cells {
		if switcher.cells[index].click.Clicked(gtx) {
			switcher.choose(gtx, e, snapshot, topProviders[index])
			gtx.Execute(op.InvalidateCmd{})
		}
	}
}

func (switcher *providerSwitcher) layoutExpanded(gtx layout.Context, e *env.Env) layout.Dimensions {
	snapshot := e.Store.Snapshot()
	active := switcher.active(gtx, e, snapshot)

	shown := shownProviders(snapshot, active)
	width, height := gtx.Dp(switcherWidth(len(shown))), gtx.Dp(40)
	size := image.Pt(width, height)
	gtx.Constraints = layout.Exact(size)
	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	// in Lithic the switcher is a tray, and the chosen provider its plate
	if e.Th.Engraved() {
		kit.FillPart(gtx, e.Th.Theme, image.Rectangle{Max: size}, e.Th.Spec().Corner.Button, e.Th.R.Slab)
	}

	cellWidth, cellHeight, gap := gtx.Dp(40), gtx.Dp(32), gtx.Dp(4)
	activeIndex := slices.Index(shown, active)
	if activeIndex >= 0 {
		switcher.plate.Duration = e.Th.Motion.Move
		switcher.plate.Ease = e.Th.Ease
		switcher.plate.Set(gtx, float32(activeIndex))
		plateAt := switcher.plate.Value(gtx)
		plateX := gtx.Dp(4) + int(plateAt*float32(cellWidth+gap)+.5)
		plateRect := image.Rect(plateX, gtx.Dp(4), plateX+cellWidth, gtx.Dp(4)+cellHeight)
		look.FillPart(gtx, e.Th, plateRect, gtx.Dp(e.Th.PlateCut()), e.Th.Spec().Corner.IconButton, palette.Mix(e.Th.Planes().Side, e.Th.Src.Fill, .22))
	}

	for index, provider := range shown {
		x := gtx.Dp(4) + index*(cellWidth+gap)
		offset := op.Offset(image.Pt(x, gtx.Dp(4))).Push(gtx.Ops)
		cell := &switcher.cells[providerIndex(provider)]
		cell.tip.Layout(gtx, e.Th, e.Overlays, providerTip(snapshot, provider), func(gtx layout.Context) layout.Dimensions {
			return providerGlyphCell(gtx, e, cell, provider, provider == active, image.Pt(cellWidth, cellHeight))
		})
		offset.Pop()
	}
	switcher.handleExpanded(gtx, e, snapshot)
	area.Pop()
	return layout.Dimensions{Size: size}
}

func (switcher *providerSwitcher) openCompactMenu(gtx layout.Context, e *env.Env, anchor image.Rectangle, snapshot state.State) {
	shown := shownProviders(snapshot, switcher.display)
	items := make([]kit.MenuItem, len(shown))
	for index, provider := range shown {
		label := look.ProviderName(provider)
		if providerSignedIn(snapshot, provider) {
			label += i18n.T(" · Signed in")
		} else {
			label += i18n.T(" · Not signed in")
		}
		items[index] = kit.MenuItem{Label: label}
	}
	content := func(gtx layout.Context) layout.Dimensions {
		dimensions := switcher.menu.Layout(gtx, e.Th.Theme, items)
		if index, ok := switcher.menu.Clicked(gtx); ok && index >= 0 && index < len(shown) {
			switcher.choose(gtx, e, e.Store.Snapshot(), shown[index])
			e.Overlays.Close(&switcher.menuTag)
			gtx.Execute(op.InvalidateCmd{})
		}
		return dimensions
	}
	e.Overlays.Open(&switcher.menuTag, anchor, look.Placement{Menu: true, Prefer: look.Below, Align: look.End, Gap: 8, Width: unit.Dp(260)}, content)
}

func (switcher *providerSwitcher) layoutCompact(gtx layout.Context, e *env.Env, anchor image.Rectangle) layout.Dimensions {
	snapshot := e.Store.Snapshot()
	active := switcher.active(gtx, e, snapshot)
	size := image.Pt(gtx.Dp(40), gtx.Dp(40))
	dimensions := switcher.compact.tip.Layout(gtx, e.Th, e.Overlays, providerTip(snapshot, active), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		bounds := image.Rectangle{Max: size}
		if e.Th.Engraved() {
			kit.FillPart(gtx, e.Th.Theme, bounds, e.Th.Spec().Corner.Button, e.Th.R.Slab)
		}
		return providerGlyphCell(gtx, e, &switcher.compact, active, true, size)
	})
	if switcher.compact.click.Clicked(gtx) && e.Overlays != nil {
		if e.Overlays.IsOpen(&switcher.menuTag) {
			e.Overlays.Close(&switcher.menuTag)
		} else {
			switcher.openCompactMenu(gtx, e, anchor, snapshot)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	return dimensions
}
