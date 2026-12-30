package chrome

import (
	"slices"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// A folder lists folded; unfolding it shows what it holds, and the folders
// inside it stay folded until opened themselves.
func TestSidebarFoldersUnfold(t *testing.T) {
	h := newTreeHarness(t)
	a := model.FolderRef{ID: "spotify:folder:a", Title: "A"}
	b := model.FolderRef{ID: "spotify:folder:b", Title: "B"}
	h.sidebar.initialize()
	h.sidebar.playlists = []model.BrowseItem{
		{Kind: "playlist", ID: "one", Folders: []model.FolderRef{a}},
		{Kind: "playlist", ID: "two", Folders: []model.FolderRef{a, b}},
		{Kind: "playlist", ID: "three"},
		{Kind: model.FolderKind, ID: "spotify:folder:empty", Title: "Empty"},
	}
	lines := func() (ids []string, collections []sidebarCollection) {
		collections = h.sidebar.collections(h.e.Store.Snapshot())
		for _, item := range collections[1:] { // Liked songs first
			ids = append(ids, item.card.ID)
		}
		return ids, collections
	}
	check := func(want ...string) []sidebarCollection {
		t.Helper()
		ids, collections := lines()
		if !slices.Equal(ids, want) {
			t.Fatalf("lines = %q, want %q", ids, want)
		}
		if got := h.sidebar.playlistLines(collections); got != 4 {
			t.Fatalf("playlist count = %d, want 4 (liked and three)", got)
		}
		return collections
	}
	folded := check("spotify:folder:a", "three", "spotify:folder:empty")
	if folder := folded[1]; folder.size != 2 || folder.open || !slices.Contains(folder.hidden, "two") {
		t.Fatalf("folded folder = %+v", folder)
	}
	h.sidebar.expanded[a.ID] = true
	check("spotify:folder:a", "one", "spotify:folder:b", "three", "spotify:folder:empty")
	h.sidebar.expanded[b.ID] = true
	open := check("spotify:folder:a", "one", "spotify:folder:b", "two", "three", "spotify:folder:empty")
	if open[4].depth() != 2 {
		t.Fatalf("depth = %d, want 2", open[4].depth())
	}
}
