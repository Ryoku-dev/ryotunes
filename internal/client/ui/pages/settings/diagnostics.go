package settings

import (
	"gioui.org/layout"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
)

func (p *page) layoutDiagnostics(gtx layout.Context, e *env.Env) layout.Dimensions {
	state := i18n.T("Disconnected")
	if e.Conn != nil && e.Conn.Connected() {
		state = i18n.T("Connected")
	}
	detail := state
	if p.daemonVersion != "" {
		detail += i18n.Tf(" · daemon %s", p.daemonVersion)
	}
	if p.protocol > 0 {
		detail += i18n.Tf(" · protocol %d", p.protocol)
	}
	if p.diagnostics.EngineVersion != "" {
		detail += " · " + p.diagnostics.EngineVersion
	}
	return p.settingRows(gtx, p.row(e.Th, rowSpec{
		title: i18n.T("Daemon summary"), detail: detail,
		activate: func() { e.Nav.Push(env.Route{Kind: env.RouteDiagnostics}) },
		control: func(gtx layout.Context) layout.Dimensions {
			p.diagnosticsUI.open.Kind, p.diagnosticsUI.open.Small, p.diagnosticsUI.open.Icon, p.diagnosticsUI.open.Label = kit.PlaqueQuiet, true, look.Icon.Forward, i18n.T("Open diagnostics")
			if p.diagnosticsUI.open.Clicked(gtx) {
				e.Nav.Push(env.Route{Kind: env.RouteDiagnostics})
			}
			return p.diagnosticsUI.open.Layout(gtx, e.Th.Theme)
		},
	}))
}
