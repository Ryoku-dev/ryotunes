package settings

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

func (p *page) layoutData(gtx layout.Context, e *env.Env) layout.Dimensions {
	snapshot := e.Store.Snapshot()
	p.data.proxy.sync(settingString(snapshot.Settings, model.SettingProxy, ""))
	clearCaches := func() {
		if p.clearing {
			return
		}
		p.clearing = true
		if e.Art != nil {
			e.Art.Clear()
		}
		act.Call[protocol.ClearCachesResult](e, protocol.MethodClearCaches, protocol.ClearCachesParams{Rotate: new(p.data.rotate.Value)}, func(result protocol.ClearCachesResult, err error) {
			p.clearing = false
			if err != nil {
				toastError(e, err, i18n.T("Could not clear caches"))
				return
			}
			if !result.VisitorDataRefreshed && p.data.rotate.Value {
				e.Toast(i18n.T("Caches cleared. Offline, so a new playback ID waits for the next play."), env.ToastInfo)
			} else {
				e.Toast(i18n.T("Caches cleared."), env.ToastSuccess)
			}
		})
	}
	return p.settingRows(gtx,
		p.toggleRow(e.Th, &p.data.rotate, p.data.rotate.Value, false, rowSpec{
			title: i18n.T("Rotate playback identity"), detail: i18n.T("Ask the daemon to establish a fresh YouTube playback identity after clearing caches."),
		}, func(on bool) { p.data.rotate.Value = on }),
		p.settingRow(e.Th, i18n.T("Caches"), i18n.T("Clear cached stream URLs, downloaded audio bytes and cover art, and reset the YouTube playback identity."), func(gtx layout.Context) layout.Dimensions {
			p.data.clear.Kind, p.data.clear.Small, p.data.clear.Busy = kit.PlaqueQuiet, true, p.clearing
			p.data.clear.Label = i18n.T("Force clear caches")
			if p.clearing {
				p.data.clear.Label = i18n.T("Clearing…")
			}
			if p.data.clear.Clicked(gtx) && !p.clearing {
				confirm(e, i18n.T("Clear every cache?"), i18n.T("Cached stream links, downloaded audio bytes and cover art go; music streams and covers load again as they play."), i18n.T("Clear caches"), clearCaches)
			}
			return p.data.clear.Layout(gtx, e.Th.Theme)
		}),
		p.settingRow(e.Th, i18n.T("Playlist index"), i18n.T("Refresh saved-state checks and the track-to-playlist index."), func(gtx layout.Context) layout.Dimensions {
			p.data.sync.Kind, p.data.sync.Small, p.data.sync.Busy, p.data.sync.Label = kit.PlaqueQuiet, true, p.syncing, i18n.T("Sync now")
			if p.syncing {
				p.data.sync.Label = i18n.T("Syncing…")
			}
			if p.data.sync.Clicked(gtx) && !p.syncing {
				p.syncing = true
				act.Call[model.PlaylistIndex](e, protocol.MethodSyncPlaylistIndex, protocol.Null{}, func(_ model.PlaylistIndex, err error) {
					p.syncing = false
					if err != nil {
						toastError(e, err, i18n.T("Could not sync playlist index"))
						return
					}
					e.Toast(i18n.T("Playlist index synced."), env.ToastSuccess)
				})
			}
			return p.data.sync.Layout(gtx, e.Th.Theme)
		}),
		func(gtx layout.Context) layout.Dimensions {
			return p.data.more.layout(gtx, e.Th, i18n.T("More options"), func(gtx layout.Context) layout.Dimensions {
				return p.foldRows(gtx, p.proxyRow(e))
			})
		})
}

// proxyRow is the proxy every YouTube request goes through.
func (p *page) proxyRow(e *env.Env) layout.Widget {
	return p.savedFieldRow(e, i18n.T("Proxy"), i18n.T("Route HTTP and HTTPS YouTube traffic through this proxy. Restart Ryotunes after saving."),
		&p.data.proxy, &p.data.saveProxy, i18n.T("http://host:port (blank = none)"), i18n.T("Save proxy"),
		model.SettingProxy, i18n.T("Proxy saved. Restart Ryotunes to use it."))
}

// savedFieldRow is a text setting written by its own button.
func (p *page) savedFieldRow(e *env.Env, title, detail string, value *fieldValue, save *kit.Plaque, placeholder, button string, key model.SettingKey, saved string) layout.Widget {
	return p.settingRow(e.Th, title, detail, func(gtx layout.Context) layout.Dimensions {
		value.field.Mono = true
		value.field.Placeholder = placeholder
		save.Kind, save.Small, save.Label = kit.PlaqueQuiet, true, button
		// only the Subsonic address saves on Enter for now; the rest keep their behaviour
		enter := key == model.SettingSubsonicAltURL && entered(gtx, &value.field)
		if save.Clicked(gtx) || enter {
			p.write(e, key, strings.TrimSpace(value.field.Text()), saved, nil)
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				look.EditKeys(gtx, &value.field.Editor)
				return value.field.Layout(gtx, e.Th.Theme)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return save.Layout(gtx, e.Th.Theme) }),
		)
	})
}
