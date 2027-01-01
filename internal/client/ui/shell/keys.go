package shell

import (
	gioapp "gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/chrome"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

var globalKeyFilters = []event.Filter{
	key.Filter{Name: "K", Required: key.ModShortcut},
	key.Filter{Name: key.NameLeftArrow, Required: key.ModShortcut},
	key.Filter{Name: key.NameRightArrow, Required: key.ModShortcut},
	key.Filter{Name: key.NameLeftArrow, Required: key.ModAlt},
	key.Filter{Name: key.NameRightArrow, Required: key.ModAlt},
	key.Filter{Name: "F", Required: key.ModShortcut},
	key.Filter{Name: "L", Required: key.ModShortcut},
	key.Filter{Name: "R", Required: key.ModShortcut},
	key.Filter{Name: "B", Required: key.ModShortcut},
	key.Filter{Name: ",", Required: key.ModShortcut},
	key.Filter{Name: "Q", Required: key.ModShortcut},
	key.Filter{Name: "F11"},
	key.Filter{Name: key.NameEscape},
}

// typedKeyFilters are the shortcuts that are also plain typing.
var typedKeyFilters = []event.Filter{
	key.Filter{Name: "/"},
	key.Filter{Name: key.NameSpace},
}

// shareKeyFilters are the keys the window keeps while the share screen has
// the keyboard.
var shareKeyFilters = []event.Filter{
	key.Filter{Name: "Q", Required: key.ModShortcut},
	key.Filter{Name: "F11"},
}

func (s *uiShell) handleKeys(gtx layout.Context, e *env.Env) {
	filters := globalKeyFilters
	if sharing, _ := s.itemMenu.Sharing(); sharing {
		filters = shareKeyFilters
	}
	for {
		raw, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		pressed, ok := raw.(key.Event)
		if !ok || pressed.State != key.Press {
			continue
		}
		switch {
		case pressed.Name == "K" && pressed.Modifiers == key.ModShortcut:
			e.Nav.FocusSearch()
		case pressed.Name == key.NameLeftArrow && pressed.Modifiers == key.ModShortcut:
			s.callNull(e, protocol.MethodPrevTrack)
		case pressed.Name == key.NameRightArrow && pressed.Modifiers == key.ModShortcut:
			s.callNull(e, protocol.MethodNextTrack)
		case pressed.Name == key.NameLeftArrow && pressed.Modifiers == key.ModAlt:
			e.Nav.Back()
		case pressed.Name == key.NameRightArrow && pressed.Modifiers == key.ModAlt:
			e.Nav.Forward()
		case pressed.Name == "F" && pressed.Modifiers == key.ModShortcut:
			if page, ok := s.page(e.Nav.Current()).(env.Filterer); ok {
				page.FocusFilter(gtx)
			}
		case pressed.Name == "L" && pressed.Modifiers == key.ModShortcut:
			chrome.ToggleLikePlaying(e)
		case pressed.Name == "R" && pressed.Modifiers == key.ModShortcut:
			if page, ok := s.page(e.Nav.Current()).(env.Refresher); ok {
				page.Refresh(e)
			}
		case pressed.Name == "B" && pressed.Modifiers == key.ModShortcut:
			s.toggleSidebar(e)
		case pressed.Name == "," && pressed.Modifiers == key.ModShortcut:
			e.Nav.Push(env.Route{Kind: env.RouteSettings, Title: "Settings"})
		case pressed.Name == "Q" && pressed.Modifiers == key.ModShortcut:
			s.quitWindows()
		case pressed.Name == "F11" && pressed.Modifiers == 0:
			s.toggleFullscreen()
		case pressed.Name == key.NameEscape:
			s.escape(gtx, e)
		}
	}
}

// handleTypedKeys runs after the page and the dialogs, so a focused text field or button
// takes its key first.
func (s *uiShell) handleTypedKeys(gtx layout.Context, e *env.Env) {
	if sharing, _ := s.itemMenu.Sharing(); sharing {
		return
	}
	for {
		raw, ok := gtx.Event(typedKeyFilters...)
		if !ok {
			return
		}
		pressed, ok := raw.(key.Event)
		if !ok || pressed.State != key.Press {
			continue
		}
		switch pressed.Name {
		case "/":
			e.Nav.FocusSearch()
		case key.NameSpace:
			if !s.topBar.SearchFocused(gtx) && s.confirmReq == nil {
				s.callNull(e, protocol.MethodTogglePause)
			}
		}
	}
}

func (s *uiShell) toggleSidebar(e *env.Env) {
	if s.currentMini {
		return
	}
	e.Nav.ToggleSidebar()
}

func (s *uiShell) escape(gtx layout.Context, e *env.Env) {
	if s.confirmReq != nil {
		s.confirm.Dialog.Dismiss(gtx)
		s.confirmReq = nil
		return
	}
	if tag, ok := e.Overlays.Top(); ok {
		e.Overlays.Close(tag)
		return
	}
	if s.nav.CloseSidebarSheet() {
		return
	}
	if e.Nav.Panel() != env.PanelNone && !s.lastDocked {
		e.Nav.OpenPanel(env.PanelNone)
		return
	}
	if s.topBar.SearchFocused(gtx) {
		return
	}
	if e.Nav.NowPlaying() {
		e.Nav.ToggleNowPlaying()
		return
	}
	if page, ok := s.page(e.Nav.Current()).(env.Leaver); ok && !s.currentMini {
		page.Leave(e)
	}
}

func (s *uiShell) toggleFullscreen() {
	s.windowMu.Lock()
	window := s.window
	mode := s.config.Mode
	s.windowMu.Unlock()
	if window == nil {
		return
	}
	if mode == gioapp.Fullscreen {
		window.Option(gioapp.Windowed.Option())
	} else {
		window.Option(gioapp.Fullscreen.Option())
	}
}
