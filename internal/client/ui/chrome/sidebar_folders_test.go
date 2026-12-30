package chrome

import (
	"slices"
	"testing"
	"time"

	"gioui.org/f32"

	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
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

// The open page stays marked on the folded folder that holds it, and a pinned
// playlist is not counted among a folder's lines.
func TestSidebarFoldedFolderHoldsThePage(t *testing.T) {
	h := newTreeHarness(t)
	a := model.FolderRef{ID: "spotify:folder:a", Title: "A"}
	h.sidebar.initialize()
	h.sidebar.playlists = []model.BrowseItem{
		{Kind: "playlist", ID: "one", Folders: []model.FolderRef{a}},
		{Kind: "playlist", ID: "two", Folders: []model.FolderRef{a}},
	}
	snapshot := h.e.Store.Snapshot()
	current := env.Route{Kind: env.RoutePlaylist, ID: "two"}
	if got := treeSelected(current, h.sidebar.collections(snapshot)).leaf; got != 1 {
		t.Fatalf("selected line = %d, want the folder's", got)
	}
	snapshot.Personal.Pins = []string{"one"}
	lines := h.sidebar.collections(snapshot)
	if folder := lines[len(lines)-1]; folder.card.ID != a.ID || folder.size != 1 {
		t.Fatalf("folder = %+v, want one playlist left in it", folder)
	}
}

// Pressing a folder line unfolds it without leaving the page, and the other
// sidebar sharing its folders sees it.
func TestSidebarFolderClick(t *testing.T) {
	h := newTreeHarness(t)
	var drawer Sidebar
	h.sidebar.ShareFolders(&drawer)
	h.frame(0)
	h.sidebar.playlists = []model.BrowseItem{{Kind: "playlist", ID: "one", Folders: []model.FolderRef{{ID: "spotify:folder:a", Title: "A"}}}}
	h.sidebar.playlistsRev++ // as a library load does
	h.frame(time.Millisecond)
	h.settle(2 * time.Second)
	// the last line of the body: the places, the folder, New playlist, Liked songs
	top := int(treeBodyTop) + (len(h.sidebar.tree.places)+1)*int(treeLine) + int(treeLeaf) + int(treeCoverLeaf)
	h.click(f32.Pt(100, float32(top+int(treeCoverLeaf)/2)))
	h.frame(time.Millisecond)
	if !drawer.expanded["spotify:folder:a"] {
		t.Fatalf("expanded = %v, want the pressed folder open in both", drawer.expanded)
	}
	if h.nav.current.Kind != env.RouteHome {
		t.Fatalf("pressing a folder went to %+v", h.nav.current)
	}
}

// The list is made again when a source changes, and only then.
func TestTheListedCollectionsFollowTheirSources(t *testing.T) {
	var sidebar Sidebar
	sidebar.initialize()
	sidebar.playlists = []model.BrowseItem{{Kind: "playlist", ID: "one", Title: "One"}}
	snapshot := state.State{Provider: model.ProviderYouTube}
	first := sidebar.listedCollections(snapshot)
	if again := sidebar.listedCollections(snapshot); &again[0] != &first[0] {
		t.Fatal("made again with nothing changed")
	}
	sidebar.playlists = append(sidebar.playlists, model.BrowseItem{Kind: "playlist", ID: "two", Title: "Two"})
	for name, change := range map[string]func(){
		"a reload": func() { sidebar.playlistsRev++ },
		"a pin":    func() { snapshot.PersonalRevision++ },
		"a folder": func() { sidebarFolds++ },
		"a source": func() { snapshot.Provider = model.ProviderSubsonic },
	} {
		sidebar.listed = nil
		change()
		if got := sidebar.listedCollections(snapshot); len(got) != 3 {
			t.Errorf("after %s the list has %d lines, want 3", name, len(got))
		}
	}
}
