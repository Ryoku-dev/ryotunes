// Package spatialpage implements the 2D spatial stage instrument.
package spatialpage

import (
	"reflect"
	"time"

	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/sheet"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

func bandLabels() []string {
	return []string{
		look.SpatialBandLabel(model.BandLow),
		look.SpatialBandLabel(model.BandMid),
		look.SpatialBandLabel(model.BandHigh),
	}
}

// Page is the retained 2D spatial page.
type Page struct {
	route           env.Route
	scroll          look.Scroller
	mapView         look.SpatialMap
	mapHeight       unit.Dp
	working         model.Spatial
	initialized     bool
	dragging        bool
	dirty           bool
	applyAt         time.Time
	pending         bool
	submitted       model.Spatial
	requestInFlight bool
	requestQueued   bool
	requestSeq      uint64

	presets        []model.SpatialPreset
	presetsLoaded  bool
	presetsLoading bool
	presetButton   kit.Plaque
	presetMenu     kit.Menu
	presetTag      struct{}
	presetCommands []int

	back                 kit.IconPlaque
	toggle               kit.Toggle
	splitToggle          kit.Toggle
	bandSeg              kit.Segmented
	band                 model.SpatialBand
	reset                kit.Plaque
	resetIcon            kit.IconPlaque
	panFader, depthFader look.Fader
	panRoll, depthRoll   look.ValueRoll

	presetTween     anim.Tween
	presetAnimating bool
	presetFrom      model.Spatial
	presetTarget    model.Spatial

	reveal   sheet.Reveal
	tategaki sheet.Tategaki
	figures  figures
	specs    []sheet.Spec
	caption  string

	saveDialog   savePresetDialog
	deleteDialog deletePresetDialog
}

// figures is what the page head's spec strip and caption say.
type figures struct {
	ready    bool
	engraved bool
	enabled  bool
	preset   string
	x        float64
	depth    float64
	split    bool
	band     model.SpatialBand
	low      model.SpatialPoint
	mid      model.SpatialPoint
	high     model.SpatialPoint
}

// New constructs the retained Spatial page.
func New(route env.Route) env.Page {
	return &Page{
		route:   route,
		band:    model.BandLow,
		bandSeg: kit.Segmented{Labels: bandLabels()},
	}
}

// Title returns the destination title.
func (p *Page) Title() string { return i18n.T("Spatial") }

// Masthead feeds the frame's running head: the spatial stage is one place
// with no parts.
func (p *Page) Masthead() (part, partGloss string, progress float32) {
	return "", "", scrollProgress(p.scroll.Position.Offset, p.scroll.Position.OffsetLast)
}

func scrollProgress(offset, last int) float32 {
	total := offset - last
	if total <= 0 {
		return -1
	}
	return min(max(float32(offset)/float32(total), 0), 1)
}

func spatialEqual(first, second model.Spatial) bool {
	return reflect.DeepEqual(first, second)
}
