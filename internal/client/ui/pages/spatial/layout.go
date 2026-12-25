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

const pageLead = "Place the music around you. Drag the source across the stage, or use the arrow keys; distance lowers the level, rolls off the air and adds early reflections."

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
						return kit.SectionStyle{Title: "Stage", Ruled: true, Mark: stageMark}.Layout(gtx, e.Th.Theme, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutMap(gtx, e) }),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.layoutCaption(gtx, e) }),
							)
						})
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.reveal.Group(gtx, e.Th, 2, func(gtx layout.Context) layout.Dimensions {
						return kit.SectionStyle{Title: "Placement", Ruled: true, Mark: placementMark}.Layout(gtx, e.Th.Theme, func(gtx layout.Context) layout.Dimensions {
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
		p.offerUndo(e, "Reset to the studio placement.", spatialChange{before: before, after: target})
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
				return kit.Label{Style: e.Th.T.Body, Color: e.Th.R.Fg2, MaxLines: 3}.Layout(gtx, e.Th.Theme, pageLead)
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

func levelText(distance float64) string {
	value := spatial.Attenuation(distance)
	if math.Abs(value) < .05 {
		return "0.0 dB"
	}
	return fmt.Sprintf("%+.1f dB", value)
}

func airText(distance float64) string {
	cutoff := spatial.AirCutoff(distance)
	if cutoff >= 1000 {
		return fmt.Sprintf("%.1f kHz", cutoff/1000)
	}
	return fmt.Sprintf("%.0f Hz", cutoff)
}

func (p *Page) updateFigures(th *look.Theme) {
	now := figures{
		ready: true, engraved: th.Engraved(), enabled: p.working.Enabled,
		preset: presetName(p.working), x: p.working.X, distance: p.working.Distance,
	}
	if now == p.figures {
		return
	}
	p.figures = now
	state := "Bypassed"
	if now.enabled {
		state = "On"
	}
	p.specs = append(p.specs[:0],
		sheet.Spec{Label: "State", Value: state, Lit: now.enabled},
		sheet.Spec{Label: "Preset", Value: now.preset},
		sheet.Spec{Label: "Pan", Value: look.FormatPan(now.x)},
		sheet.Spec{Label: "Distance", Value: look.FormatDistance(now.distance)},
		sheet.Spec{Label: "Level", Value: levelText(now.distance)},
	)
	if !now.enabled {
		p.caption = "Bypassed. The stage leaves the signal untouched."
	} else {
		p.caption = "Placed " + strings.ToLower(look.FormatPan(now.x)) + ", " + look.FormatDistance(now.distance) +
			" back: air rolls off at " + airText(now.distance) + ", level " + levelText(now.distance) + "."
		if now.x == 0 {
			p.caption = "Placed center, " + look.FormatDistance(now.distance) +
				" back: air rolls off at " + airText(now.distance) + ", level " + levelText(now.distance) + "."
		}
	}
}

func (p *Page) specStrip(th *look.Theme) []sheet.Spec {
	p.updateFigures(th)
	return p.specs
}

func (p *Page) layoutTitle(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.toggle.Value = p.working.Enabled
	if p.working.Enabled {
		p.toggle.Label = "On"
	} else {
		p.toggle.Label = "Bypassed"
	}
	p.presetButton.Kind, p.presetButton.Small = kit.PlaqueLine, true
	p.presetButton.Icon, p.presetButton.Label = look.Icon.ChevronDown, presetName(p.working)
	p.reset.Kind, p.reset.Small, p.reset.Icon, p.reset.Label = kit.PlaqueQuiet, true, look.Icon.Refresh, "Reset"
	p.resetIcon.Kind, p.resetIcon.Small, p.resetIcon.Icon, p.resetIcon.Description = kit.PlaqueQuiet, true, look.Icon.Refresh, "Reset"
	p.back.Kind, p.back.Small, p.back.Icon, p.back.Description = kit.PlaqueQuiet, true, look.Icon.Back, "Back"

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
			layout.Rigid(kit.Text(e.Th.Theme, titleStyle, e.Th.R.Fg, "Spatial")),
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
	dimensions, result := p.mapView.Layout(gtx, e.Th, &p.working, p.mapHeight)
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
					return kit.Claim(e.Th.Theme, palette.Alive, "Spatial on")(gtx)
				}
				return kit.Claim(e.Th.Theme, palette.Paused, "Bypassed")(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(13)}.Layout),
			layout.Flexed(1, kit.Text(e.Th.Theme, e.Th.T.Detail, e.Th.R.Fg2, p.caption)),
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

func (p *Page) layoutFaders(gtx layout.Context, e *env.Env) layout.Dimensions {
	shown := p.working
	if p.presetAnimating {
		shown = p.presetTarget
	}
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
					return fader.Layout(gtx, e.Th, live, look.FaderStyle{Min: minValue, Max: maxValue, Reset: reset, Step: step, Height: faderHeight, Label: label})
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(centered(look.CapsLabel(e.Th, e.Th.NumSm(), e.Th.R.Fg3, 1.2, caps))),
			)
		}
	}
	dimensions := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceEvenly}.Layout(gtx,
		layout.Rigid(column(&p.panFader, &p.panRoll, p.working.X, shown.X, model.SpatialMinX, model.SpatialMaxX, 0, .05, look.FormatPan, "Pan", "Pan")),
		layout.Rigid(column(&p.distFader, &p.distRoll, p.working.Distance, shown.Distance, model.SpatialMinDistance, model.SpatialMaxDistance, 0, .01, look.FormatDistance, "Distance", "Distance")),
	)
	p.consumeFaders(gtx, e)
	return dimensions
}

func (p *Page) consumeFaders(gtx layout.Context, e *env.Env) {
	if value, dragging := p.panFader.Dragging(); dragging && value != p.working.X {
		p.working.X = value
		p.markEdit(gtx, e, true, false)
	}
	if value, ok := p.panFader.Committed(); ok {
		changed := value != p.working.X
		p.working.X = value
		if changed || p.dragging {
			p.markEdit(gtx, e, false, true)
		}
	}
	if value, dragging := p.distFader.Dragging(); dragging && value != p.working.Distance {
		p.working.Distance = value
		p.markEdit(gtx, e, true, false)
	}
	if value, ok := p.distFader.Committed(); ok {
		changed := value != p.working.Distance
		p.working.Distance = value
		if changed || p.dragging {
			p.markEdit(gtx, e, false, true)
		}
	}
}

func (p *Page) layoutPlacementNote(gtx layout.Context, e *env.Env) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(13)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, kit.Text(e.Th.Theme, e.Th.T.Detail, e.Th.R.Fg2,
				"Pan is equal-power left to right; distance lowers the level, rolls off the air and adds early reflections from 0.20 back.")),
		)
	})
}

// presetName names the active placement, "Custom" when edited.
func presetName(stage model.Spatial) string {
	if strings.TrimSpace(stage.Preset) != "" {
		return stage.Preset
	}
	return "Custom"
}
