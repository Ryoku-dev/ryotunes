package settings

import (
	"os"
	"runtime/debug"

	"gioui.org/layout"
	"gioui.org/unit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/version"
)

const (
	copyrightLine        = "Copyright (C) 2026 Ryoku-dev and contributors"
	installedLicensesURL = "file:///usr/share/licenses/ryotunes/"
	repositoryNoticeURL  = "https://github.com/ryoku-dev/ryotunes/blob/hyperion/NOTICE"
)

var aboutLinks = []struct {
	label string
	url   string
}{
	{label: "Website", url: "https://github.com/ryoku-dev/ryotunes"},
	{label: "Issues", url: "https://github.com/ryoku-dev/ryotunes/issues"},
	{label: "Ryoku", url: "https://github.com/ryoku-dev/ryoku"},
}

func (p *page) layoutAbout(gtx layout.Context, e *env.Env) layout.Dimensions {
	daemon := p.daemonVersion
	if daemon == "" {
		daemon = i18n.T("Not connected")
	}
	engine := p.diagnostics.EngineVersion
	if engine == "" {
		engine = i18n.T("Unavailable")
	}
	rows := []layout.Widget{
		p.settingRow(e.Th, "Ryotunes", i18n.T("A focused Ryoku desktop music instrument: your library, local media, queue, lyrics and playback engine in one surface that wears the desktop's look."), func(gtx layout.Context) layout.Dimensions {
			return look.RyokuMark(unit.Dp(40), e.Th.R.Fg)(gtx)
		}),
		p.versionRow(e, i18n.T("App"), version.Version),
		p.versionRow(e, i18n.T("Daemon"), daemon),
		p.versionRow(e, i18n.T("Client"), clientVersion()),
		p.versionRow(e, i18n.T("Engine"), engine),
		p.licenseRow(e),
		p.updateRow(e),
	}
	for i, link := range aboutLinks {
		button := &p.about.links[i]
		rows = append(rows, p.row(e.Th, rowSpec{
			title: i18n.Word(link.label), detail: link.url,
			activate: func() { openExternal(e, link.url) },
			control: func(gtx layout.Context) layout.Dimensions {
				button.Kind, button.Small, button.Icon, button.Label = kit.PlaqueQuiet, true, look.Icon.OpenInNew, i18n.T("Open")
				if button.Clicked(gtx) {
					openExternal(e, link.url)
				}
				return button.Layout(gtx, e.Th.Theme)
			},
		}))
	}
	if p.update != nil && p.update.Notes != "" {
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			return p.about.notes.layout(gtx, e.Th, i18n.T("Release notes"), func(gtx layout.Context) layout.Dimensions {
				if !e.Th.Engraved() {
					return p.foldRows(gtx, p.settingRow(e.Th, i18n.T("What changed"), p.update.Notes, nil))
				}
				return layout.Inset{Top: e.Th.Sp.S2, Bottom: e.Th.Sp.S2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: e.Th.T.Detail, Color: e.Th.R.Fg2}.Layout(gtx, e.Th.Theme, p.update.Notes)
				})
			})
		})
	}
	return p.settingRows(gtx, rows...)
}

func (p *page) licenseRow(e *env.Env) layout.Widget {
	return p.settingRow(e.Th, i18n.T("License"), copyrightLine, func(gtx layout.Context) layout.Dimensions {
		p.about.licenses.Kind, p.about.licenses.Small, p.about.licenses.Label = kit.PlaqueQuiet, true, i18n.T("Licenses")
		if p.about.licenses.Clicked(gtx) {
			act.OpenURL(e, licensesURL())
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
			layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Mono, e.Th.R.Fg, "GPL-3.0-or-later")),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.about.licenses.Layout(gtx, e.Th.Theme)
			}),
		)
	})
}

func licensesURL() string {
	if info, err := os.Stat("/usr/share/licenses/ryotunes"); err == nil && info.IsDir() {
		return installedLicensesURL
	}
	return repositoryNoticeURL
}

func (p *page) versionRow(e *env.Env, label, value string) layout.Widget {
	return p.settingRow(e.Th, label, i18n.T("Version"), func(gtx layout.Context) layout.Dimensions {
		return kit.Text(e.Th.Theme, e.Th.T.Mono, e.Th.R.Fg, value)(gtx)
	})
}

func clientVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dependency := range info.Deps {
			if dependency.Path == "gioui.org" && dependency.Version != "" {
				return "Gio " + dependency.Version
			}
		}
	}
	return "Gio"
}

func (p *page) updateRow(e *env.Env) layout.Widget {
	detail := i18n.T("Updates are checked only when you ask.")
	if p.update != nil {
		switch {
		case p.update.RestartPending:
			detail = i18n.T("Restart to finish the update.")
		case p.update.Available && p.update.LatestVersion != nil:
			detail = i18n.Tf("Ryotunes %s is available.", *p.update.LatestVersion)
		case p.update.UnsupportedReason != nil && *p.update.UnsupportedReason != "":
			detail = *p.update.UnsupportedReason
		default:
			detail = i18n.T("Ryotunes is up to date.")
		}
	}
	if p.installing {
		detail = i18n.T("Downloading and verifying the update, then asking for administrator approval. Keep Ryotunes open until it finishes.")
	}
	return p.settingRow(e.Th, i18n.T("Updates"), detail, func(gtx layout.Context) layout.Dimensions {
		p.about.check.Kind, p.about.check.Small, p.about.check.Busy, p.about.check.Label = kit.PlaqueQuiet, true, p.checking, i18n.T("Check")
		if p.checking {
			p.about.check.Label = i18n.T("Checking…")
		}
		p.about.install.Kind, p.about.install.Small, p.about.install.Busy, p.about.install.Label = kit.PlaqueQuiet, true, p.installing, i18n.T("Install")
		if p.installing {
			p.about.install.Label = i18n.T("Installing…")
		}
		p.about.changelog.Kind, p.about.changelog.Small, p.about.changelog.Icon, p.about.changelog.Label = kit.PlaqueQuiet, true, look.Icon.OpenInNew, i18n.T("View changelog")
		if p.about.check.Clicked(gtx) && !p.checking {
			p.checking = true
			e.Toast(i18n.T("Checking for a new version…"), env.ToastInfo)
			act.Call[model.UpdateInfo](e, protocol.MethodCheckForUpdates, protocol.Null{}, func(update model.UpdateInfo, err error) {
				p.checking = false
				if err != nil {
					toastError(e, err, i18n.T("Could not check for updates"))
					return
				}
				p.update = &update
			})
		}
		if p.about.install.Clicked(gtx) && p.update != nil && p.update.Available && p.update.CanInstall && p.update.LatestVersion != nil && !p.installing {
			p.installing = true
			latest := *p.update.LatestVersion
			act.Call[model.UpdateResult](e, protocol.MethodInstallUpdate, protocol.InstallUpdateParams{Version: latest}, func(result model.UpdateResult, err error) {
				p.installing = false
				if err != nil {
					toastError(e, err, i18n.T("Could not install update"))
					return
				}
				updated := *p.update
				updated.Available, updated.CurrentVersion, updated.RestartPending = false, result.Version, result.RestartRequired
				p.update = &updated
				e.Toast(i18n.Tf("Ryotunes %s is installed. Restart Ryotunes to finish.", result.Version), env.ToastSuccess)
			})
		}
		if p.about.changelog.Clicked(gtx) {
			openExternal(e, "https://github.com/ryoku-dev/ryotunes/blob/gio/CHANGELOG.md")
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.about.check.Layout(gtx, e.Th.Theme) }),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		}
		if p.update != nil && p.update.Available && p.update.CanInstall {
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.about.install.Layout(gtx, e.Th.Theme) }),
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			)
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.about.changelog.Layout(gtx, e.Th.Theme) }))
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx, children...)
	})
}

func openExternal(e *env.Env, url string) {
	callNull(e, protocol.MethodOpenExternal, protocol.URLParams{URL: url}, i18n.T("Could not open link"), nil)
}
