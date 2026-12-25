package spatialpage

import (
	"fmt"
	"image"
	"math"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/sheet"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/spatial"
)

// The sheet's geometry, from the Hub's settings page, in dp: the page's top
// padding under the masthead, the column's measure, the title (sentence at
// 32/40), the lead's measure, the space under the head, the spacing of the
// head's plaques, and the room at the page's foot.
const (
	pageTop     unit.Dp = 8
	pageMeasure unit.Dp = 960
	pageTitle           = 32
	pageTitleLn         = 40
	leadMeasure unit.Dp = 720
	headBelow   unit.Dp = 26
	plaqueGap   unit.Dp = 6
	pageFoot    unit.Dp = 34
	cardInset   unit.Dp = 13
	spatialKan          = "音場"
	columnWidth unit.Dp = 96
)

// The sections of the sheet, numbered as the Hub numbers a page's parts.
var (
	stageMark     = kit.Ordinal(1, 2)
	placementMark = kit.Ordinal(2, 2)
)

const pageLead = "Place the music around you: left or right, in front or behind. Drag the source or use the arrow keys; depth lowers the level, rolls off the air and adds early reflections. Split bands to place low, mid and high frequencies apart."

// Layout draws the complete Spatial page and its deferred dialogs.
func (p *Page) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.reconcile(e)
	p.loadPresets(e)
	p.advancePreset(gtx, e)
	p.flushDrag(gtx, e)
	p.handleTitleActions(gtx, e)

	p.mapHeight = unit.Dp(float32(gtx.Constraints.Max.Y) * .32 / gtx.Metric.PxPerDp)
	p.mapHeight = min(max(p.mapHeight, unit.Dp(184)), unit.Dp(320))
	inset := look.ContentInset(e.Th.Class)
	dimensions := p.scroll.Layout(gtx, e.Th, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		return layout.Inset{Top: pageTop, Right: inset, Bottom: pageFoot, Left: inset}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			width := min(gtx.Constraints.Max.X, gtx.Dp(pageMeasure))
			left := (gtx.Constraints.Max.X - width) / 2
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = width, width
			offset := op.Offset(image.Pt(left, 0)).Push(gtx.Ops)
			dimensions := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.reveal.Group(gtx, e.Th, 0, func(gtx layout.Context) layout.Dimensions { return p.layoutHead(gtx, e) })
				}),
				layout.Rigid(layout.Spacer{Height: headBelow}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.reveal.Group(gtx, e.Th, 1, func(gtx layout.Context) layout.Dimensions {
						return kit.SectionStyle{Title: i18n.T("Stage"), Ruled: true, Mark: stageMark}.Layout(gtx, e.Th.Theme, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutMap(gtx, e) }),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutCaption(gtx, e) }),
							)
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.reveal.Group(gtx, e.Th, 2, func(gtx layout.Context) layout.Dimensions {
						return kit.SectionStyle{Title: i18n.T("Placement"), Ruled: true, Mark: placementMark}.Layout(gtx, e.Th.Theme, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutFadersCard(gtx, e) }),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutPlacementNote(gtx, e) }),
							)
						})
					})
				}),
			)
			offset.Pop()
			dimensions.Size.X += left
			return dimensions
		})
	})
	p.saveDialog.Layout(gtx, e, p)
	p.deleteDialog.Layout(gtx, e, p)
	return dimensions
}

func (p *Page) handleTitleActions(gtx layout.Context, e *env.Env) {
	if p.back.Clicked(gtx) {
		p.Leave(e)
	}
	if p.presetButton.Clicked(gtx) {
		p.openPresetMenu(gtx, e)
	}
	if p.reset.Clicked(gtx) || p.resetIcon.Clicked(gtx) {
		before, target := p.settledSpatial(), p.resetTarget()
		p.animateTo(gtx, e, target)
		p.offerUndo(e, i18n.T("Reset to the studio placement."), spatialChange{before: before, after: target})
	}
}

// layoutHead draws the page head as the Hub's PageHeader: the title in
// sentence at 32/40 with the page's plaques at the line's end, the lead in
// body fg2, the spec strip 16 below, and the tategaki at the right while
// glosses are on.
func (p *Page) layoutHead(gtx layout.Context, e *env.Env) layout.Dimensions {
	words := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutTitle(gtx, e) }),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(leadMeasure))
				gtx.Constraints.Min.X = 0
				return kit.Label{Style: e.Th.T.Body, Color: e.Th.R.Fg2, MaxLines: 3}.Layout(gtx, e.Th.Theme, i18n.Word(pageLead))
			}),
			layout.Rigid(layout.Spacer{Height: sheet.SpecStripAbove}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return sheet.SpecStrip(gtx, e.Th, p.specStrip(e.Th))
			}),
		)
	}
	if !e.Gloss() {
		return words(gtx)
	}
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Flexed(1, words),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			width := gtx.Dp(sheet.TategakiRoom)
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = width, width
			return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return p.tategaki.Layout(gtx, e.Th, spatialKan, spatialKan)
			})
		}),
	)
}

func levelText(depth float64) string {
	value := spatial.Attenuation(depth)
	if math.Abs(value) < .05 {
		return "0.0 dB"
	}
	return fmt.Sprintf("%+.1f dB", value)
}

func airText(depth float64) string {
	cutoff := spatial.AirCutoff(depth)
	if cutoff >= 1000 {
		return fmt.Sprintf("%.1f kHz", cutoff/1000)
	}
	return fmt.Sprintf("%.0f Hz", cutoff)
}

// rootBand returns the band the page is editing, never BandMix.
func (p *Page) rootBand() model.SpatialBand {
	switch p.band {
	case model.BandMid, model.BandHigh:
		return p.band
	default:
		return model.BandLow
	}
}

// activeBand returns the placement the stage and faders edit: the whole mix
// unless the stage is split, then the selected band.
func (p *Page) activeBand() model.SpatialBand {
	if !p.working.Split {
		return model.BandMix
	}
	return p.rootBand()
}

func placementText(point model.SpatialPoint) string {
	if math.Abs(point.X) < .005 {
		return i18n.Tf("center, %s", strings.ToLower(look.FormatDepth(point.Depth)))
	}
	return look.FormatPan(point.X) + ", " + strings.ToLower(look.FormatDepth(point.Depth))
}

func (p *Page) updateFigures(th *look.Theme) {
	band := p.activeBand()
	point := p.working.Point(band)
	now := figures{
		ready: true, engraved: th.Engraved(), enabled: p.working.Enabled,
		preset: presetName(p.working), x: point.X, depth: point.Depth,
		split: p.working.Split, band: band,
		low: p.working.Low, mid: p.working.Mid, high: p.working.High,
	}
	if now == p.figures {
		return
	}
	p.figures = now
	state := i18n.T("Bypassed")
	if now.enabled {
		state = i18n.T("On")
	}
	p.specs = append(p.specs[:0],
		sheet.Spec{Label: i18n.T("State"), Value: state, Lit: now.enabled},
		sheet.Spec{Label: i18n.T("Preset"), Value: now.preset},
		sheet.Spec{Label: i18n.T("Pan"), Value: look.FormatPan(now.x)},
		sheet.Spec{Label: i18n.T("Depth"), Value: look.FormatDepth(now.depth)},
	)
	if now.split {
		p.specs = append(p.specs, sheet.Spec{Label: i18n.T("Band"), Value: look.SpatialBandLabel(now.band)})
	}
	p.specs = append(p.specs, sheet.Spec{Label: i18n.T("Level"), Value: levelText(now.depth)})
	if !now.enabled {
		p.caption = i18n.T("Bypassed. The stage leaves the signal untouched.")
	} else if now.split {
		p.caption = i18n.Tf("Split bands: Low %s · Mid %s · High %s. %s air rolls off at %s, level %s.",
			placementText(p.working.Low), placementText(p.working.Mid), placementText(p.working.High),
			look.SpatialBandLabel(now.band), airText(now.depth), levelText(now.depth))
	} else if now.x == 0 {
		p.caption = i18n.Tf("Placed center, %s: air rolls off at %s, level %s.",
			strings.ToLower(look.FormatDepth(now.depth)), airText(now.depth), levelText(now.depth))
	} else {
		p.caption = i18n.Tf("Placed %s, %s: air rolls off at %s, level %s.",
			look.FormatPan(now.x), strings.ToLower(look.FormatDepth(now.depth)), airText(now.depth), levelText(now.depth))
	}
}

func (p *Page) specStrip(th *look.Theme) []sheet.Spec {
	p.updateFigures(th)
	return p.specs
}

func (p *Page) layoutTitle(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.toggle.Value = p.working.Enabled
	if p.working.Enabled {
		p.toggle.Label = i18n.T("On")
	} else {
		p.toggle.Label = i18n.T("Bypassed")
	}
	p.presetButton.Kind, p.presetButton.Small = kit.PlaqueLine, true
	p.presetButton.Icon, p.presetButton.Label = look.Icon.ChevronDown, presetName(p.working)
	p.reset.Kind, p.reset.Small, p.reset.Icon, p.reset.Label = kit.PlaqueQuiet, true, look.Icon.Refresh, i18n.T("Reset")
	p.resetIcon.Kind, p.resetIcon.Small, p.resetIcon.Icon, p.resetIcon.Description = kit.PlaqueQuiet, true, look.Icon.Refresh, i18n.T("Reset")
	p.back.Kind, p.back.Small, p.back.Icon, p.back.Description = kit.PlaqueQuiet, true, look.Icon.Back, i18n.T("Back")

	gap := layout.Rigid(layout.Spacer{Width: plaqueGap}.Layout)
	controls := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceEnd}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.toggle.Layout(gtx, e.Th.Theme) }),
			layout.Rigid(layout.Spacer{Width: unit.Dp(13)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.presetButton.Layout(gtx, e.Th.Theme) }),
			gap,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if e.Th.Class == look.Compact {
					return p.resetIcon.Layout(gtx, e.Th.Theme)
				}
				return p.reset.Layout(gtx, e.Th.Theme)
			}),
		)
	}
	titleStyle := e.Th.T.Sentence
	titleStyle.Size, titleStyle.Line = pageTitle, pageTitleLn
	title := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.back.Layout(gtx, e.Th.Theme) }),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(kit.Text(e.Th.Theme, titleStyle, e.Th.R.Fg, i18n.T("Spatial"))),
		)
	}
	var dimensions layout.Dimensions
	if gtx.Constraints.Max.X >= gtx.Dp(760) {
		dimensions = layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, title),
			layout.Rigid(controls),
		)
	} else {
		dimensions = layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(title),
			layout.Rigid(layout.Spacer{Height: unit.Dp(13)}.Layout),
			layout.Rigid(controls),
		)
	}
	if p.toggle.Changed() {
		p.working.Enabled = p.toggle.Value
		p.markEdit(gtx, e, false, true)
	}
	return dimensions
}

func (p *Page) layoutMap(gtx layout.Context, e *env.Env) layout.Dimensions {
	var result look.SpatialMapResult
	dimensions := layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		mapped, edit := p.mapView.Layout(gtx, e.Th, &p.working, &p.band, p.mapHeight)
		result = edit
		return mapped
	})
	if result.Changed {
		p.markEdit(gtx, e, result.Dragging, result.Released)
	} else if result.Released && p.dragging {
		p.markEdit(gtx, e, false, true)
	}
	return dimensions
}

func (p *Page) layoutCaption(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.updateFigures(e.Th)
	return layout.Inset{Top: unit.Dp(13)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.working.Enabled {
					return kit.Claim(e.Th.Theme, palette.Alive, i18n.T("Spatial on"))(gtx)
				}
				return kit.Claim(e.Th.Theme, palette.Paused, i18n.T("Bypassed"))(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(13)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return kit.Label{Style: e.Th.T.Detail, Color: e.Th.R.Fg2, MaxLines: 3}.Layout(gtx, e.Th.Theme, p.caption)
			}),
		)
	})
}

func (p *Page) layoutFadersCard(gtx layout.Context, e *env.Env) layout.Dimensions {
	gtx.Constraints.Min.Y = 0
	record := op.Record(gtx.Ops)
	dimensions := layout.UniformInset(cardInset).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return p.layoutFaders(gtx, e)
	})
	call := record.Stop()
	dimensions.Size.X = gtx.Constraints.Max.X
	look.EQCard(gtx, e.Th, image.Rectangle{Max: dimensions.Size}, gtx.Dp(e.Th.Cut.Mid))
	call.Add(gtx.Ops)
	return dimensions
}

func spatialFaderHeight(class look.Class) unit.Dp {
	switch class {
	case look.Compact:
		return 76
	case look.Medium:
		return 88
	default:
		return 104
	}
}

func centered(w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions { return layout.Center.Layout(gtx, w) }
}

func centeredWidth(width unit.Dp, w layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		wd := min(gtx.Constraints.Max.X, gtx.Dp(width))
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = wd, wd
		return layout.Center.Layout(gtx, w)
	}
}

func (p *Page) enableSplit() {
	main := model.SpatialPoint{X: p.working.X, Depth: p.working.Depth}
	zero := model.SpatialPoint{}
	if p.working.Low == zero && p.working.Mid == zero && p.working.High == zero && main != zero {
		p.working.Low, p.working.Mid, p.working.High = main, main, main
	}
	if p.band == model.BandMix {
		p.band = model.BandLow
	}
}

func hzText(hz float64) string {
	if hz >= 1000 {
		return fmt.Sprintf("%.0f kHz", hz/1000)
	}
	return fmt.Sprintf("%.0f Hz", hz)
}

func bandRangeText() string {
	return i18n.Tf("Low < %s · Mid %s–%s · High > %s",
		hzText(spatial.SplitLowHz), hzText(spatial.SplitLowHz), hzText(spatial.SplitHighHz), hzText(spatial.SplitHighHz))
}

func (p *Page) layoutFaders(gtx layout.Context, e *env.Env) layout.Dimensions {
	faderHeight := spatialFaderHeight(e.Th.Class)
	column := func(fader *look.Fader, roll *look.ValueRoll, live, shownValue, minValue, maxValue, reset, step float64, format func(float64) string, label, caps string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			width := gtx.Dp(columnWidth)
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = width, width
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(centered(func(gtx layout.Context) layout.Dimensions {
					return roll.Layout(gtx, e.Th, e.Th.NumSm(), e.Th.R.Fg2, shownValue, format, fader.Held())
				})),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return fader.Layout(gtx, e.Th, live, look.FaderStyle{Min: minValue, Max: maxValue, Reset: reset, Step: step, Tick: .5, Format: format, Height: faderHeight, Label: label})
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(centered(look.CapsLabel(e.Th, e.Th.NumSm(), e.Th.R.Fg3, 1.2, caps))),
			)
		}
	}
	controls := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		p.splitToggle.Value = p.working.Split
		p.splitToggle.Label = i18n.T("Split bands")
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.splitToggle.Layout(gtx, e.Th.Theme)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(13)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = 0
				return kit.Label{Style: e.Th.T.Caption, Color: e.Th.R.Fg3, MaxLines: 2}.Layout(gtx, e.Th.Theme, bandRangeText())
			}),
		)
	})
	bands := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		if !p.working.Split {
			return layout.Dimensions{}
		}
		return layout.Inset{Top: unit.Dp(13)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			p.bandSeg.Labels = i18n.Words(bandLabels)
			p.bandSeg.Selected = int(p.rootBand()) - int(model.BandLow)
			dimensions := centeredWidth(300, func(gtx layout.Context) layout.Dimensions {
				return p.bandSeg.Layout(gtx, e.Th.Theme)
			})(gtx)
			if selected, ok := p.bandSeg.Changed(); ok {
				p.band = model.SpatialBand(selected + int(model.BandLow))
				gtx.Execute(op.InvalidateCmd{})
			}
			return dimensions
		})
	})
	placement := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(13)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			shown := p.working
			if p.presetAnimating {
				shown = p.presetTarget
			}
			band := p.activeBand()
			live, target := p.working.Point(band), shown.Point(band)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceEvenly}.Layout(gtx,
				layout.Rigid(column(&p.panFader, &p.panRoll, live.X, target.X, model.SpatialMinX, model.SpatialMaxX, 0, .05, look.FormatPan, i18n.T("Pan"), i18n.T("Pan"))),
				layout.Rigid(column(&p.depthFader, &p.depthRoll, live.Depth, target.Depth, model.SpatialMinDepth, model.SpatialMaxDepth, 0, .01, look.FormatDepth, i18n.T("Depth"), i18n.T("Depth"))),
			)
		})
	})
	dimensions := layout.Flex{Axis: layout.Vertical}.Layout(gtx, controls, bands, placement)
	if p.splitToggle.Changed() {
		p.working.Split = p.splitToggle.Value
		if p.working.Split {
			p.enableSplit()
		}
		p.markEdit(gtx, e, false, true)
	}
	p.consumeFaders(gtx, e)
	return dimensions
}

func (p *Page) consumeFaders(gtx layout.Context, e *env.Env) {
	band := p.activeBand()
	point := p.working.Point(band)
	if value, dragging := p.panFader.Dragging(); dragging && value != point.X {
		point.X = value
		p.working.SetPoint(band, point)
		p.markEdit(gtx, e, true, false)
	}
	if value, ok := p.panFader.Committed(); ok {
		point = p.working.Point(band)
		changed := value != point.X
		point.X = value
		p.working.SetPoint(band, point)
		if changed || p.dragging {
			p.markEdit(gtx, e, false, true)
		}
	}
	point = p.working.Point(band)
	if value, dragging := p.depthFader.Dragging(); dragging && value != point.Depth {
		point.Depth = value
		p.working.SetPoint(band, point)
		p.markEdit(gtx, e, true, false)
	}
	if value, ok := p.depthFader.Committed(); ok {
		point = p.working.Point(band)
		changed := value != point.Depth
		point.Depth = value
		p.working.SetPoint(band, point)
		if changed || p.dragging {
			p.markEdit(gtx, e, false, true)
		}
	}
}

func (p *Page) layoutPlacementNote(gtx layout.Context, e *env.Env) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(13)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return kit.Label{Style: e.Th.T.Detail, Color: e.Th.R.Fg2, MaxLines: 5}.Layout(gtx, e.Th.Theme,
					i18n.T("Pan is equal-power left to right; depth places the source in front of or behind the listener, lowering the level, rolling off the air and adding early reflections from 0.20 front (0.08 behind). Split bands runs low under 220 Hz, mid 220 Hz to 4 kHz, high above 4 kHz, each with its own place."))
			}),
		)
	})
}

// presetName names the active placement, "Custom" when edited.
func presetName(stage model.Spatial) string {
	if strings.TrimSpace(stage.Preset) != "" {
		return i18n.Word(stage.Preset)
	}
	return i18n.T("Custom")
}
