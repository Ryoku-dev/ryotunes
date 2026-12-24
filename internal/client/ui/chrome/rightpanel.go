package chrome

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/tokens"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/widgets"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
)

// panelHead is the panel's head: its tabs and close, 48 tall, over one vein
// rule.
const panelHead unit.Dp = 48

// rightPanelKeys name the bodies for the swap between them.
var rightPanelKeys = [3]string{"queue", "lyrics", "together"}

// RightPanel owns the queue, lyrics, and Listen Together panel surfaces: the
// interior the frame docks beside the page or slides in as a drawer. Its
// plane and hairline are the frame's.
type RightPanel struct {
	tabs       kit.Tabs
	close      kit.IconPlaque
	closeGlyph widgets.PressGlyph
	body       look.Swap
	queue      Queue
	lyrics     Lyrics
	together   Together
}

// Layout draws the panel head and the selected body; changing tabs
// crossfades the bodies with the Hub's short rise on OutCubic.
func (panel *RightPanel) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	current := e.Nav.Panel()
	selected := rightPanelIndex(current)
	panel.tabs.Labels = []string{i18n.T("Queue"), i18n.T("Lyrics"), i18n.T("Together")}
	panel.tabs.Selected = selected
	panel.close.Kind = kit.PlaqueQuiet
	panel.close.Description = i18n.T("Close panel")
	panel.close.Small = true
	panel.body.Ease = e.Th.Ease

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			height := gtx.Dp(panelHead)
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = height, height
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			// Tabs keep 13 left; close sits flush on the panel's trailing edge
			// (no right inset) so it reads as the panel's dismiss control.
			const closeRoom unit.Dp = 32 + 8
			dims := layout.Stack{Alignment: layout.NW}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: 13, Right: closeRoom}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						dims := panel.tabs.Layout(gtx, e.Th.Theme)
						if index, changed := panel.tabs.Changed(); changed {
							e.Nav.OpenPanel(rightPanelAt(index))
						}
						dims.Size.X = max(dims.Size.X, gtx.Constraints.Min.X)
						dims.Size.Y = max(dims.Size.Y, height)
						return dims
					})
				}),
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						size := gtx.Dp(32)
						gtx.Constraints.Min = image.Pt(size, size)
						gtx.Constraints.Max = image.Pt(size, size)
						dims := panel.closeGlyph.Layout(gtx, e.Th, &panel.close, look.Icon.Close)
						if panel.close.Clicked(gtx) {
							e.Nav.TogglePanel(current)
						}
						return dims
					})
				}),
			)
			dims.Size.X = max(dims.Size.X, gtx.Constraints.Max.X)
			dims.Size.Y = height
			if !e.Th.Engraved() {
				return dims
			}
			hair := max(1, gtx.Dp(unit.Dp(tokens.SizeHairline)))
			inset := gtx.Dp(13)
			rule := image.Rect(inset, height-hair, max(inset, dims.Size.X-inset), height)
			paint.FillShape(gtx.Ops, e.Th.R.Line(), clip.Rect(rule).Op())
			return dims
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return panel.body.Layout(gtx, e.Th, rightPanelKeys[selected], 8, e.Th.Motion.Move, func(gtx layout.Context, key string) layout.Dimensions {
				switch key {
				case rightPanelKeys[1]:
					return panel.lyrics.Layout(gtx, e, LyricsPanel, layout.Inset{})
				case rightPanelKeys[2]:
					return panel.together.Layout(gtx, e)
				default:
					return panel.queue.Layout(gtx, e)
				}
			})
		}),
	)
}

func rightPanelIndex(panel env.Panel) int {
	switch panel {
	case env.PanelLyrics:
		return 1
	case env.PanelListen:
		return 2
	default:
		return 0
	}
}

func rightPanelAt(index int) env.Panel {
	switch index {
	case 1:
		return env.PanelLyrics
	case 2:
		return env.PanelListen
	default:
		return env.PanelQueue
	}
}
