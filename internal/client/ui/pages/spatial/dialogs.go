package spatialpage

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

const dialogWidth unit.Dp = 520

func dialogError(e *env.Env, message string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if message == "" {
			return layout.Dimensions{}
		}
		return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, kit.Text(e.Th.Theme, e.Th.T.Detail, e.Th.R.Jasper, message))
	}
}

type savePresetDialog struct {
	dialog kit.Dialog
	name   kit.TextField
	cancel kit.Plaque
	save   kit.Plaque
	busy   bool
	err    string
}

func (dialog *savePresetDialog) Open() {
	dialog.dialog.Open = true
	dialog.name.SetText("")
	dialog.err = ""
}

func (dialog *savePresetDialog) Layout(gtx layout.Context, e *env.Env, page *Page) layout.Dimensions {
	if dialog.cancel.Clicked(gtx) {
		dialog.dialog.Dismiss(gtx)
	}
	if dialog.save.Clicked(gtx) && !dialog.busy {
		name := strings.TrimSpace(dialog.name.Text())
		if name == "" {
			dialog.err = i18n.T("Name the preset first.")
		} else {
			dialog.busy, dialog.err = true, ""
			act.Call[[]model.SpatialPreset](e, protocol.MethodSaveSpatialPreset, protocol.SpatialPresetParams{Name: name}, func(presets []model.SpatialPreset, err error) {
				dialog.busy = false
				if err != nil {
					dialog.err = err.Error()
					return
				}
				page.presets = append(page.presets[:0], presets...)
				page.presetsLoaded = true
				page.working.Preset = name
				dialog.dialog.Open = false
				if e.Toast != nil {
					e.Toast(i18n.T("Preset saved"), env.ToastSuccess)
				}
			})
		}
	}
	dialog.name.Label, dialog.name.Placeholder, dialog.name.Error = i18n.T("Preset name"), i18n.T("My listening chair"), dialog.err
	dialog.cancel.Kind, dialog.cancel.Label = kit.PlaqueQuiet, i18n.T("Cancel")
	dialog.save.Kind, dialog.save.Label, dialog.save.Busy = kit.PlaqueGold, i18n.T("Save"), dialog.busy
	dialog.dialog.Width = dialogWidth
	return dialog.dialog.Layout(gtx, e.Th.Theme, i18n.T("Save as preset"),
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Body, e.Th.R.Fg2, i18n.T("Keep this placement in the preset list, under a name you choose."))),
				layout.Rigid(layout.Spacer{Height: unit.Dp(13)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					look.EditKeys(gtx, &dialog.name.Editor)
					return dialog.name.Layout(gtx, e.Th.Theme)
				}),
			)
		},
		look.DialogActions(func(gtx layout.Context) layout.Dimensions { return dialog.cancel.Layout(gtx, e.Th.Theme) }, func(gtx layout.Context) layout.Dimensions { return dialog.save.Layout(gtx, e.Th.Theme) }))
}

type deletePresetDialog struct {
	dialog kit.Dialog
	cancel kit.Plaque
	remove kit.Plaque
	name   string
	body   string
	busy   bool
	err    string
}

func (dialog *deletePresetDialog) Open(name string) {
	dialog.name = name
	dialog.body = i18n.Tf("“%s” leaves the preset list. The placement you hear now stays as it is.", name)
	dialog.err = ""
	dialog.dialog.Open = true
}

func (dialog *deletePresetDialog) Layout(gtx layout.Context, e *env.Env, page *Page) layout.Dimensions {
	if dialog.cancel.Clicked(gtx) {
		dialog.dialog.Dismiss(gtx)
	}
	if dialog.remove.Clicked(gtx) && !dialog.busy {
		dialog.busy, dialog.err = true, ""
		act.Call[[]model.SpatialPreset](e, protocol.MethodDeleteSpatialPreset, protocol.SpatialPresetParams{Name: dialog.name}, func(presets []model.SpatialPreset, err error) {
			dialog.busy = false
			if err != nil {
				dialog.err = err.Error()
				return
			}
			page.presets = append(page.presets[:0], presets...)
			page.presetsLoaded = true
			dialog.dialog.Open = false
			if e.Toast != nil {
				e.Toast(i18n.T("Preset removed"), env.ToastSuccess)
			}
		})
	}
	dialog.cancel.Kind, dialog.cancel.Label = kit.PlaqueQuiet, i18n.T("Cancel")
	dialog.remove.Kind, dialog.remove.Label, dialog.remove.Busy = kit.PlaqueDanger, i18n.T("Remove"), dialog.busy
	dialog.dialog.Width = dialogWidth
	return dialog.dialog.Layout(gtx, e.Th.Theme, i18n.T("Remove saved preset?"),
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Body, e.Th.R.Fg2, dialog.body)),
				layout.Rigid(dialogError(e, dialog.err)),
			)
		},
		look.DialogActions(func(gtx layout.Context) layout.Dimensions { return dialog.cancel.Layout(gtx, e.Th.Theme) }, func(gtx layout.Context) layout.Dimensions { return dialog.remove.Layout(gtx, e.Th.Theme) }))
}
