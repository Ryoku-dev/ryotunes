package library

import (
	"slices"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestLibraryFolders(t *testing.T) {
	a := model.FolderRef{ID: "spotify:folder:a", Title: "Alpha"}
	b := model.FolderRef{ID: "spotify:folder:b", Title: "Beta"}
	library := []model.BrowseItem{
		{Kind: "playlist", ID: "spotify:playlist:top", Title: "Top"},
		{Kind: "playlist", ID: "spotify:playlist:one", Title: "Rain", Folders: []model.FolderRef{a}},
		{Kind: "playlist", ID: "spotify:playlist:two", Title: "Rain too", Folders: []model.FolderRef{a, b}},
		{Kind: model.FolderKind, ID: "spotify:folder:e", Title: "Empty"},
	}
	open := func(route env.Route) *Page {
		p := New(route).(*Page)
		p.provider, p.playlists = model.ProviderSpotify, library
		p.rebuildPlaylists()
		return p
	}
	titles := func(items []model.BrowseItem) []string {
		out := []string{}
		for _, item := range items {
			out = append(out, item.Title)
		}
		return out
	}
	check := func(p *Page, query string, want ...string) {
		t.Helper()
		if got := titles(p.visiblePlaylists(query)); !slices.Equal(got, want) {
			t.Fatalf("folder %q query %q = %q, want %q", p.folder, query, got, want)
		}
	}

	top := open(env.Route{Kind: env.RouteLibrary})
	check(top, "", "Top", "Alpha", "Empty")
	if got := top.playlistCount(); got != 3 {
		t.Fatalf("playlist count = %d, want 3", got)
	}
	if got := value(top.playlistItems[1].Subtitle); got != "Folder · 2 playlists" {
		t.Fatalf("Alpha's caption = %q", got)
	}

	inside := open(env.FolderRoute(a.ID, ""))
	check(inside, "", "Rain", "Beta")
	// a title the route did not carry comes from the library
	if inside.folderTitle != "Alpha" {
		t.Fatalf("title = %q, want Alpha", inside.folderTitle)
	}
	// a query reaches every depth of the open folder and nothing outside it
	inside.rebuildFilter("rain")
	if got := titles(inside.filteredCards); !slices.Equal(got, []string{"Rain", "Rain too"}) {
		t.Fatalf("filtered = %q", got)
	}
	check(open(env.FolderRoute("spotify:folder:e", "Empty")), "")

	// until the library arrives a folder page knows nothing
	if !New(env.FolderRoute(a.ID, "Alpha")).(*Page).waitsForFolder() {
		t.Fatal("a fresh folder page must wait for its playlists")
	}
	// a folder the library lacks, deleted or another provider's, gives way
	for _, list := range [][]model.BrowseItem{library, {{Kind: "playlist", ID: "PL1", Title: "Mine"}}} {
		p := New(env.FolderRoute("spotify:folder:gone", "Gone")).(*Page)
		p.showPlaylists(list)
		if p.folder != "" || p.waitsForFolder() || len(p.visiblePlaylists("")) == 0 {
			t.Fatalf("folder = %q, cards %q; want the top level", p.folder, titles(p.visiblePlaylists("")))
		}
	}
}
