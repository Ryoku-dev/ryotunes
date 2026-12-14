package look

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/symbols"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/tokens"
)

var choiceChevron = kit.Icon(symbols.ExpandMore)

// Choice is a window-coordinate menu selector.
type Choice struct {
	click kit.Click
	wash  RowWash
	menu  kit.Menu
	size  image.Point
	value int
	ready bool
}

// Layout draws the choice plaque and manages its overlay menu.
func (choice *Choice) Layout(gtx layout.Context, theme *Theme, overlays *Overlays, options []string, selected int) layout.Dimensions {
	if selected >= 0 && selected < len(options) && !choice.ready {
		choice.value = selected
	}
	if choice.click.Clicked(gtx) && overlays != nil {
		if overlays.IsOpen(&choice.click.Clickable) {
			overlays.Close(&choice.click.Clickable)
		} else {
			anchor := overlays.AnchorOf(&choice.click.Clickable, choice.size)
			items := make([]kit.MenuItem, len(options))
			for index, option := range options {
				items[index] = kit.MenuItem{Label: option, Checked: theme.Spec().Look.Layer && index == selected}
			}
			content := func(gtx layout.Context) layout.Dimensions {
				dimensions := choice.menu.Layout(gtx, theme.Theme, items)
				if index, ok := choice.menu.Clicked(gtx); ok {
					choice.value, choice.ready = index, true
					overlays.Close(&choice.click.Clickable)
					gtx.Execute(op.InvalidateCmd{})
				}
				return dimensions
			}
			width := unit.Dp(float32(choice.size.X) / gtx.Metric.PxPerDp)
			overlays.Open(&choice.click.Clickable, anchor, Placement{Menu: true, Prefer: Below, Align: Start, MinWidth: width}, content)
		}
	}
	label := ""
	if selected >= 0 && selected < len(options) {
		label = options[selected]
	}
	if choice.ready && choice.value >= 0 && choice.value < len(options) {
		label = options[choice.value]
	}
	height, left, right, arrow := gtx.Dp(40), unit.Dp(13), unit.Dp(10), unit.Dp(tokens.SizePickerArrow)
	plain := !theme.Engraved()
	if plain {
		size := &theme.Spec().Size
		height, arrow = gtx.Dp(unit.Dp(size.PickerHeightRow)), unit.Dp(min(size.PickerArrow, 20))
		left, right = unit.Dp(size.PickerInset), unit.Dp(size.PickerInset)
	}
	body := func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = height, height
		return layout.Inset{Left: left, Right: right}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return choiceCenterY(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, kit.Text(theme.Theme, theme.T.Label, theme.R.Fg, label)),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return DrawIcon(gtx, theme, choiceChevron, theme.R.Fg2, arrow)
					}),
				)
			})
		})
	}
	record := op.Record(gtx.Ops)
	dimensions := choice.click.Layout(gtx, body)
	call := record.Stop()
	bounds, cut := image.Rectangle{Max: dimensions.Size}, gtx.Dp(theme.Cut.Small)
	hover, _ := choice.wash.Update(gtx, theme, choice.click.Hovered(), choice.click.Pressed())
	if plain {
		fill, focus := theme.R.Field, float32(0)
		if hover > .5 {
			fill = theme.R.Hover()
		}
		if gtx.Focused(&choice.click.Clickable) || overlays != nil && overlays.IsOpen(&choice.click.Clickable) {
			focus = 1
		}
		kit.FieldSurface(gtx, theme.Theme, bounds, cut, fill, focus, false)
	} else {
		kit.Fill(gtx, theme.Theme, bounds, cut, theme.R.Stone3)
		choice.wash.PaintOn(gtx, theme, &choice.click, bounds, cut)
	}
	call.Add(gtx.Ops)
	choice.size = dimensions.Size
	return dimensions
}

// Changed reports and clears the most recent menu selection.
func (choice *Choice) Changed() (int, bool) {
	value, ready := choice.value, choice.ready
	choice.ready = false
	return value, ready
}

func choiceCenterY(gtx layout.Context, widget layout.Widget) layout.Dimensions {
	original := gtx.Constraints
	gtx.Constraints.Min.Y = 0
	record := op.Record(gtx.Ops)
	dimensions := widget(gtx)
	call := record.Stop()
	size := original.Constrain(image.Pt(dimensions.Size.X, max(original.Min.Y, dimensions.Size.Y)))
	y := (size.Y - dimensions.Size.Y) / 2
	offset := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	offset.Pop()
	return layout.Dimensions{Size: size, Baseline: dimensions.Baseline + size.Y - dimensions.Size.Y - y}
}
