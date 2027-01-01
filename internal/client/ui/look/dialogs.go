package look

import (
	"gioui.org/layout"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/tokens"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
)

// Material 3 puts a dialog's actions bottom-right, cancel first, and keeps a
// bare confirmation narrow. The library's Dialog lays the actions it is given
// bottom-left at its full width, so the app wraps its own action rows here
// and owns its own Confirm.

// dialogActionGap is Material 3's spacing between dialog buttons.
const dialogActionGap unit.Dp = 8

// dialogConfirmWidth is the app's confirmation width, in dp: wide enough
// that a short title stands on one line.
const dialogConfirmWidth unit.Dp = 480

// dialogConfirmTitleGap and dialogConfirmActionsGap are the app's tightened
// vertical rhythm for confirmations: the library's 21 and 34 leave a bare
// confirmation two thirds air.
const (
	dialogConfirmTitleGap unit.Dp = 13
	dialogConfirmActions  unit.Dp = 24
)

// DialogActions lays a dialog's action plaques as Material 3 does: one row
// at the right edge of the dialog's inner width, cancel first. Pass it as
// the single action widget of kit.Dialog.Layout.
func DialogActions(actions ...layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(actions)*2-1)
		for index, action := range actions {
			if index > 0 {
				children = append(children, layout.Rigid(layout.Spacer{Width: dialogActionGap}.Layout))
			}
			children = append(children, layout.Rigid(action))
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceEnd}.Layout(gtx, children...)
	}
}

// Confirm is the app's confirmation dialog: the library's Dialog frame at a
// narrow width, the body text (plus optional typed proof) and the actions
// bottom-right. It keeps kit.Confirm's surface: Open and Dismiss through the
// exported Dialog, Layout reporting acceptance, Closed for one dismissal.
type Confirm struct {
	Dialog     kit.Dialog
	Danger     bool
	CancelText string
	Preview    kit.State

	confirmDialogWidth unit.Dp
	cancel             kit.Plaque
	accept             kit.Plaque
	field              kit.TextField
	closed             bool
}

// SetConfirmationText sets the typed proof value.
func (c *Confirm) SetConfirmationText(value string) { c.field.SetText(value) }

// ConfirmationText returns the typed proof value.
func (c *Confirm) ConfirmationText() string { return c.field.Text() }

// Layout draws the confirmation and reports an accepted action.
func (c *Confirm) Layout(gtx layout.Context, th *theme.Theme, title, body, action, typeToConfirm string) bool {
	if c.confirmDialogWidth == 0 {
		c.confirmDialogWidth = dialogConfirmWidth
	}
	c.Dialog.Width = c.confirmDialogWidth
	c.Dialog.Preview = c.Preview
	enabled := c.field.Text() == typeToConfirm || typeToConfirm == ""
	confirmed := false
	if c.cancel.Clicked(gtx) {
		c.Dialog.Dismiss(gtx)
		c.field.SetText("")
	} else if enabled && c.accept.Clicked(gtx) {
		confirmed = true
		c.Dialog.Dismiss(gtx)
		c.field.SetText("")
	}

	keep := func(gtx layout.Context) layout.Dimensions {
		c.cancel.Kind = kit.PlaqueQuiet
		c.cancel.Label = c.CancelText
		if c.cancel.Label == "" {
			c.cancel.Label = i18n.T("Cancel")
		}
		c.cancel.Preview = c.Preview
		return c.cancel.Layout(gtx, th)
	}
	accept := func(gtx layout.Context) layout.Dimensions {
		if !enabled {
			gtx = gtx.Disabled()
		}
		c.accept.Kind = kit.PlaqueGold
		if c.Danger {
			c.accept.Kind = kit.PlaqueDanger
		}
		c.accept.Label = action
		c.accept.Preview = c.Preview
		return c.accept.Layout(gtx, th)
	}
	layered := th.Spec().Look.Layer
	bodyWidget := func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return kit.Label{Style: th.T.Sentence, Color: th.R.Fg, MaxLines: 2}.Layout(gtx, th, title)
			}),
			layout.Rigid(layout.Spacer{Height: dialogConfirmTitleGap}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return kit.Label{Style: th.T.Body, Color: th.R.Fg2}.Layout(gtx, th, body)
			}),
		}
		if layered {
			// the kit sets the title and the actions where the style has them
			children = children[2:]
		}
		if typeToConfirm != "" {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(tokens.SizeDialogConfirmFieldGap)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					c.field.Label = i18n.Tf("Type %s to confirm", typeToConfirm)
					c.field.Placeholder = typeToConfirm
					c.field.Preview = c.Preview
					EditKeys(gtx, &c.field.Editor)
					return c.field.Layout(gtx, th)
				}),
			)
		}
		if !layered {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: dialogConfirmActions}.Layout),
				layout.Rigid(DialogActions(keep, accept)),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	if layered {
		c.Dialog.Layout(gtx, th, title, bodyWidget, keep, accept)
	} else {
		c.Dialog.Layout(gtx, th, "", bodyWidget)
	}

	if c.Dialog.Closed() {
		c.field.SetText("")
		c.closed = true
	}
	return confirmed
}

// Closed reports one completed dismissal.
func (c *Confirm) Closed() bool {
	closed := c.closed
	c.closed = false
	return closed
}
