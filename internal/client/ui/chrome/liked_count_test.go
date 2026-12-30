package chrome

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

// On YouTube the Liked songs leaf counts YouTube's liked list, never the device's liked
// list that the library also carries.
func TestLikedLeafCountsTheProvidersList(t *testing.T) {
	for _, test := range []struct {
		id, liked string
		want      bool
	}{
		{"VLLM", "VLLM", true},
		{"LM", "VLLM", true},
		{model.LocalLikedPlaylistID, "VLLM", false},
		{"RYOTUNES_LIKED", "VLLM", false},
		{model.LocalLikedPlaylistID, model.LocalLikedPlaylistID, true},
		{"spotify:playlist:liked", "spotify:playlist:liked", true},
		{"tidal:playlist:liked", "tidal:playlist:liked", true},
		{"tidal:playlist:liked", "spotify:playlist:liked", false},
	} {
		if got := sameLikedCollection(test.id, test.liked); got != test.want {
			t.Errorf("sameLikedCollection(%q, %q) = %v, want %v", test.id, test.liked, got, test.want)
		}
	}
}

// TIDAL's Liked songs leaf opens the account's favorites list, the way
// Spotify's opens its own.
func TestTidalLikedLeafOpensFavorites(t *testing.T) {
	if got := sidebarLikedPlaylist(model.ProviderTidal); got != "tidal:playlist:liked" {
		t.Fatalf("sidebarLikedPlaylist(tidal) = %q", got)
	}
}

// A provider the first frame has not learned yet is not YouTube: the sidebar asks for
// no liked list, so a signed-out YouTube cannot fail the load at launch.
func TestSidebarAsksForNoLikedListBeforeTheProviderIsKnown(t *testing.T) {
	if got := sidebarLikedPlaylist(""); got != "" {
		t.Fatalf("sidebarLikedPlaylist(\"\") = %q, want none", got)
	}
	if got := sidebarLikedPlaylist(model.ProviderYouTube); got != "VLLM" {
		t.Fatalf("sidebarLikedPlaylist(youtube) = %q", got)
	}
}

// The sidebar waits for the snapshot that names the provider before it loads the
// library, instead of guessing YouTube from an empty provider.
func TestSidebarDoesNotLoadBeforeTheProviderIsKnown(t *testing.T) {
	var sidebar Sidebar
	sidebar.refresh(nil, state.State{})
	if sidebar.loaded || sidebar.request != 0 {
		t.Fatalf("sidebar loaded with no provider snapshot: loaded=%v request=%d", sidebar.loaded, sidebar.request)
	}
}

// A liked count the provider has not given shows no count at all, not "No songs yet".
func TestLikedLeafWithAnUnknownCountShowsNone(t *testing.T) {
	th := look.NewTheme(palette.Signature(true), libtheme.Comfortable)
	e := &env.Env{Th: th}
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(200, 40)}}
	item := sidebarCollection{liked: true}
	if size := sidebarCaption(e, item, likedCountUnknown, false)(gtx).Size; size != (image.Point{}) {
		t.Fatalf("unknown count caption takes %v", size)
	}
	if size := sidebarCaption(e, item, 0, false)(gtx).Size; size.Y == 0 {
		t.Fatal("a known empty list says nothing")
	}
}
