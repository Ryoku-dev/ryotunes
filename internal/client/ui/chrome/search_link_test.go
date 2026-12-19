package chrome

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
)

// Watch-only radio mixes (RD... but not RDCLAK curated lists) have no
// browseable playlist page, so a pasted radio link must fall through to
// search instead of opening an empty playlist route.
func TestOpenLinkSearchesWatchOnlyRadio(t *testing.T) {
	for _, query := range []string{
		"https://music.youtube.com/watch?v=abc&list=RDAMVMabc",
		"https://music.youtube.com/watch?v=abc&list=RDMMabc",
		"https://www.youtube.com/watch?v=abc&list=RDEMabc",
		"https://music.youtube.com/watch?v=abc&list=RDTMAK5uy_abc",
		"https://youtu.be/abc?list=RDAMVMabc",
	} {
		nav := &topBarTestNav{current: env.Route{Kind: env.RouteHome}}
		search := &topSearch{}
		if search.openLink(&env.Env{Nav: nav}, query) {
			t.Fatalf("openLink(%q) opened a route, want a search fall-through", query)
		}
		if nav.current.Kind != env.RouteHome {
			t.Fatalf("openLink(%q) pushed %+v, want no navigation", query, nav.current)
		}
	}
	for _, test := range []struct{ query, id string }{
		{"https://music.youtube.com/playlist?list=RDCLAK5uy_abc", "VLRDCLAK5uy_abc"},
		{"https://music.youtube.com/playlist?list=RDTMAK5uy_abc", "VLRDTMAK5uy_abc"},
		{"https://music.youtube.com/watch?v=abc&list=PLabc123", "VLPLabc123"},
		{"https://music.youtube.com/playlist?list=PLabc123", "VLPLabc123"},
	} {
		nav := &topBarTestNav{current: env.Route{Kind: env.RouteHome}}
		search := &topSearch{}
		if !search.openLink(&env.Env{Nav: nav}, test.query) {
			t.Fatalf("openLink(%q) fell through, want the playlist route", test.query)
		}
		if nav.current.Kind != env.RoutePlaylist || nav.current.ID != test.id {
			t.Fatalf("openLink(%q) pushed %+v, want playlist %s", test.query, nav.current, test.id)
		}
	}
}
