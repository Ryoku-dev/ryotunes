package spatialpage

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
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
			dialog.err = "Name the preset first."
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
					e.Toast("Preset saved", env.ToastSuccess)
				}
			})
		}
	}
	dialog.name.Label, dialog.name.Placeholder, dialog.name.Error = "Preset name", "My listening chair", dialog.err
	dialog.cancel.Kind, dialog.cancel.Label = kit.PlaqueQuiet, "Cancel"
	dialog.save.Kind, dialog.save.Label, dialog.save.Busy = kit.PlaqueGold, "Save", dialog.busy
	dialog.dialog.Width = dialogWidth
	return dialog.dialog.Layout(gtx, e.Th.Theme, "Save as preset",
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Body, e.Th.R.Fg2, "Keep this placement in the preset list, under a name you choose.")),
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
	dialog.body = "“" + name + "” leaves the preset list. The placement you hear now stays as it is."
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
				e.Toast("Preset removed", env.ToastSuccess)
			}
		})
	}
	dialog.cancel.Kind, dialog.cancel.Label = kit.PlaqueQuiet, "Cancel"
	dialog.remove.Kind, dialog.remove.Label, dialog.remove.Busy = kit.PlaqueDanger, "Remove", dialog.busy
	dialog.dialog.Width = dialogWidth
	return dialog.dialog.Layout(gtx, e.Th.Theme, "Remove saved preset?",
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Body, e.Th.R.Fg2, dialog.body)),
				layout.Rigid(dialogError(e, dialog.err)),
			)
		},
		look.DialogActions(func(gtx layout.Context) layout.Dimensions { return dialog.cancel.Layout(gtx, e.Th.Theme) }, func(gtx layout.Context) layout.Dimensions { return dialog.remove.Layout(gtx, e.Th.Theme) }))
}
