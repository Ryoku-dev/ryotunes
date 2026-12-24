package settings

import (
	"path/filepath"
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
	localprovider "github.com/ryoku-dev/ryotunes/internal/provider/local"
)

func (p *page) layoutLocal(gtx layout.Context, e *env.Env) layout.Dimensions {
	rows := make([]layout.Widget, 0, len(p.local.library.Folders)+len(p.local.library.Excluded)+2)
	if p.local.errorMessage != "" {
		rows = append(rows, p.settingRow(e.Th, i18n.T("Local music"), p.local.errorMessage, nil))
	}
	if p.local.loaded && len(p.local.library.Folders) == 0 {
		rows = append(rows, p.settingRow(e.Th, i18n.T("Watched folders"), i18n.T("No folders yet. Add the one your music sits in."), nil))
	}
	for _, folder := range p.local.library.Folders {
		folder := folder
		button := p.local.remove[folder]
		if button == nil {
			button = new(kit.Plaque)
			p.local.remove[folder] = button
		}
		roll := p.local.counts[folder]
		if roll == nil {
			roll = new(look.CountRoll)
			p.local.counts[folder] = roll
		}
		rows = append(rows, p.settingRow(e.Th, filepath.Base(folder), folder, func(gtx layout.Context) layout.Dimensions {
			button.Kind, button.Label, button.Small = kit.PlaqueQuiet, i18n.T("Remove"), true
			if button.Clicked(gtx) && !p.local.busy {
				confirm(e, i18n.Tf("Stop watching %s?", filepath.Base(folder)), i18n.T("Its tracks leave your local library; the files stay on disk."), i18n.T("Remove"), func() {
					p.changeLocalFolder(e, protocol.MethodRemoveLocalFolder, folder)
				})
			}
			count := localTrackCount(folder, p.local.library.Songs)
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return roll.Layout(gtx, e.Th, e.Th.Num(), e.Th.R.Fg2, trackCount(count))
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return button.Layout(gtx, e.Th.Theme) }),
			)
		}))
	}
	for _, folder := range p.local.library.Excluded {
		rows = append(rows, p.settingRow(e.Th, i18n.T("Excluded: use Add folder to restore"), folder, nil))
	}
	rows = append(rows,
		p.settingRow(e.Th, i18n.T("Rescan watched folders"), i18n.T("Refresh every watched folder and update the local library."), func(gtx layout.Context) layout.Dimensions {
			p.local.rescan.Kind, p.local.rescan.Small, p.local.rescan.Label, p.local.rescan.Busy = kit.PlaqueQuiet, true, i18n.T("Rescan"), p.local.busy
			if p.local.rescan.Clicked(gtx) && !p.local.busy {
				p.local.loaded = false
				p.loadLocal(e, p.generation)
			}
			return p.local.rescan.Layout(gtx, e.Th.Theme)
		}),
		p.settingRow(e.Th, i18n.T("Manage music folders"), i18n.T("Add a watched folder or exclude a subfolder. Add an excluded folder again to restore it."), func(gtx layout.Context) layout.Dimensions {
			p.local.path.field.Mono = true
			p.local.path.field.Placeholder = "/home/you/Music"
			p.local.add.Kind, p.local.add.Small, p.local.add.Label, p.local.add.Busy = kit.PlaqueQuiet, true, i18n.T("Add folder"), p.local.busy
			p.local.exclude.Kind, p.local.exclude.Small, p.local.exclude.Label, p.local.exclude.Busy = kit.PlaqueQuiet, true, i18n.T("Exclude"), p.local.busy
			path := strings.TrimSpace(p.local.path.field.Text())
			if p.local.add.Clicked(gtx) && !p.local.busy {
				if path == "" {
					toastError(e, nil, i18n.T("Choose a music folder"))
				} else {
					p.changeLocalFolder(e, protocol.MethodAddLocalFolder, path)
				}
			}
			if p.local.exclude.Clicked(gtx) && !p.local.busy {
				p.excludeLocalFolder(e, path)
			}
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					look.EditKeys(gtx, &p.local.path.field.Editor)
					return p.local.path.field.Layout(gtx, e.Th.Theme)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.local.add.Layout(gtx, e.Th.Theme) }),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.local.exclude.Layout(gtx, e.Th.Theme) }),
					)
				}),
			)
		}),
	)
	return p.settingRows(gtx, rows...)
}

func (p *page) excludeLocalFolder(e *env.Env, path string) {
	absolute, err := filepath.Abs(path)
	if err == nil && path != "" {
		for _, root := range p.local.library.Folders {
			if rel, err := filepath.Rel(root, absolute); err == nil && rel != "." && filepath.IsLocal(rel) {
				confirm(e, i18n.Tf("Exclude %s?", filepath.Base(absolute)), i18n.T("Its tracks will be hidden. Files stay on disk; add the folder again to restore it."), i18n.T("Exclude"), func() {
					p.changeLocalFolder(e, protocol.MethodExcludeLocalFolder, absolute)
				})
				return
			}
		}
	}
	toastError(e, nil, i18n.T("Choose a subfolder of a watched music folder"))
}

func (p *page) changeLocalFolder(e *env.Env, method, path string) {
	if p.local.busy {
		return
	}
	p.local.busy = true
	act.Call[model.LocalLibrary](e, method, protocol.PathParams{Path: path}, func(local model.LocalLibrary, err error) {
		p.local.busy = false
		if err != nil {
			toastError(e, err, i18n.T("Could not update local folders"))
			return
		}
		p.local.library, p.local.loaded = local, true
		if method != protocol.MethodRemoveLocalFolder {
			p.local.path.field.SetText("")
		}
	})
}

func localTrackCount(folder string, tracks []model.Track) int {
	folder = filepath.Clean(folder)
	count := 0
	for _, track := range tracks {
		path, ok := localprovider.PathFromID(track.VideoID)
		if !ok {
			continue
		}
		relative, err := filepath.Rel(folder, filepath.Clean(path))
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			count++
		}
	}
	return count
}

func trackCount(count int) string {
	if count == 1 {
		return i18n.T("1 track")
	}
	return i18n.Tf("%d tracks", count)
}
