package chrome

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
)

// stackNav is a minimal Nav with a real stack so sidebarNavigate can be
// exercised the way the rail presses Home while Now Playing is open.
type stackNav struct {
	topBarTestNav
	stack []env.Route
	panel env.Panel
}

func newStackNav(root env.Route) *stackNav {
	return &stackNav{topBarTestNav: topBarTestNav{current: root}, stack: []env.Route{root}}
}

func (nav *stackNav) Push(route env.Route) {
	nav.stack = append(nav.stack, route)
	nav.current = route
}

func (nav *stackNav) Replace(route env.Route) {
	if len(nav.stack) == 0 {
		nav.stack = []env.Route{route}
	} else {
		nav.stack[len(nav.stack)-1] = route
	}
	nav.current = route
}

func (nav *stackNav) Back() bool {
	if len(nav.stack) <= 1 {
		return false
	}
	nav.stack = nav.stack[:len(nav.stack)-1]
	nav.current = nav.stack[len(nav.stack)-1]
	return true
}

func (nav *stackNav) Current() env.Route { return nav.current }

func (nav *stackNav) Stack() []env.Route {
	return append([]env.Route(nil), nav.stack...)
}

func (nav *stackNav) NowPlaying() bool {
	return len(nav.stack) > 0 && nav.stack[len(nav.stack)-1].Kind == env.RouteNowPlaying
}

func (nav *stackNav) OpenNowPlaying(panel env.Panel) {
	nav.panel = panel
	if nav.NowPlaying() {
		return
	}
	nav.Push(env.Route{Kind: env.RouteNowPlaying, Title: "Now playing"})
}

func (nav *stackNav) Panel() env.Panel { return nav.panel }

func TestSidebarNavigateLeavesNowPlaying(t *testing.T) {
	nav := newStackNav(env.Route{Kind: env.RouteHome})
	nav.OpenNowPlaying(env.PanelQueue)
	e := &env.Env{Nav: nav}

	sidebarNavigate(e, env.Route{Kind: env.RouteHome})
	if nav.NowPlaying() || nav.Current().Kind != env.RouteHome {
		t.Fatalf("Home from Now Playing: nowPlaying=%v current=%#v stack=%#v", nav.NowPlaying(), nav.Current(), nav.Stack())
	}

	nav.OpenNowPlaying(env.PanelQueue)
	library := env.Route{Kind: env.RouteLibrary}
	sidebarNavigate(e, library)
	if nav.NowPlaying() || nav.Current() != library {
		t.Fatalf("Library from Now Playing: nowPlaying=%v current=%#v stack=%#v", nav.NowPlaying(), nav.Current(), nav.Stack())
	}
}
