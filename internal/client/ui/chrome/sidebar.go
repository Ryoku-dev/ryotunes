package chrome

import (
	"fmt"
	"image"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/widgets"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// sidebarCollectionRow is one collection leaf's state: its line, cover and menu.
type sidebarCollectionRow struct {
	row        treeRow
	captionTip look.Tip
	art        look.ArtView
	contextTag struct{}
	menu       widgets.ItemMenu
}

type sidebarCollection struct {
	card  model.BrowseItem
	route env.Route
	liked bool
	// a folder line: unfolded or not, the playlists in it, and, folded, their ids
	open   bool
	size   int
	hidden []string
}

// hides reports whether the page at route is one this folded folder holds.
func (item sidebarCollection) hides(route env.Route) bool {
	id := route.ID
	if route.Kind == env.RouteLibrary {
		id = strings.TrimPrefix(route.Params, env.FolderParams)
	} else if route.Kind != env.RoutePlaylist {
		return false
	}
	return slices.Contains(item.hidden, id)
}

// depth is how many folders the line sits in.
func (item sidebarCollection) depth() int { return len(item.card.Folders) }

// Sidebar is the Hub's tree for Ryotunes: the numbered places, the Playlists folder with
// the collections, and Settings at the foot with the open page's outline. It folds to the
// rail in a wide window and stands alone in the medium class's drawer.
type Sidebar struct {
	tree                 tree
	newPlaylist          widgets.NewPlaylistDialog
	newPlaylistRequested bool
	scroll               look.Scroller
	rows                 map[string]*sidebarCollectionRow
	// expanded is the library folders unfolded this session; folded is the rest
	expanded map[string]bool

	navigated             bool
	playlists             []model.BrowseItem
	likedCount            int
	likedCountFromLibrary bool
	loaded                bool
	loading               bool
	loadedProvider        model.Provider
	loadedSignedIn        bool
	libraryRev            uint64
	request               uint64

	// listed is collections' last answer, listedFrom what it was made from
	listed       []sidebarCollection
	listedFrom   sidebarListKey
	playlistsRev uint64
}

// sidebarListKey is everything the collections are made from; built tells a
// made list from the zero value.
type sidebarListKey struct {
	built                      bool
	provider                   model.Provider
	personal, playlists, folds uint64
}

// sidebarFolds counts folders opened and closed. It is not a field: the docked
// and drawer sidebars share which are open.
var sidebarFolds uint64

// listedCollections is collections, made again only when its sources change: it
// is asked for on every frame and walks every playlist.
func (sidebar *Sidebar) listedCollections(snapshot state.State) []sidebarCollection {
	key := sidebarListKey{true, snapshot.Provider, snapshot.PersonalRevision, sidebar.playlistsRev, sidebarFolds}
	if key != sidebar.listedFrom {
		sidebar.listed, sidebar.listedFrom = sidebar.collections(snapshot), key
	}
	return sidebar.listed
}

// sidebarLoadFailed is the notice for a library that did not load.
const sidebarLoadFailed = "Your playlists did not load. Ryotunes tries again when the library changes."

func (sidebar *Sidebar) initialize() {
	if sidebar.rows == nil {
		sidebar.rows = make(map[string]*sidebarCollectionRow)
		sidebar.expanded = make(map[string]bool)
	}
}

// LibraryPlaylists is the playlist list the sidebar already loaded, or nil when
// it belongs to another provider or the library changed since.
func (sidebar *Sidebar) LibraryPlaylists(snapshot state.State) []model.BrowseItem {
	if sidebar.loading || sidebar.loadedProvider != snapshot.Provider || sidebar.libraryRev != snapshot.LibraryRevision {
		return nil
	}
	return sidebar.playlists
}

func (sidebar *Sidebar) finishLoad(e *env.Env, request uint64, err error) {
	if request != sidebar.request {
		return
	}
	sidebar.loading = false
	if err != nil && e.Toast != nil {
		e.Toast(i18n.Word(sidebarLoadFailed), env.ToastError)
	}
}

func (sidebar *Sidebar) refresh(e *env.Env, snapshot state.State) {
	if sidebar.loading {
		return
	}
	if snapshot.Provider == "" {
		// no snapshot has named a provider yet: there is no library to ask for, and
		// the layout asks again on the frame the snapshot lands
		return
	}
	signedIn := providerSignedIn(snapshot, snapshot.Provider)
	sidebar.loaded = true
	sidebar.loadedProvider = snapshot.Provider
	sidebar.loadedSignedIn = signedIn
	sidebar.libraryRev = snapshot.LibraryRevision
	sidebar.request++
	sidebar.likedCountFromLibrary = false
	// unknown until the provider says; a device's liked list is not the provider's
	sidebar.likedCount = likedCountUnknown
	if !signedIn {
		// signed out there is no library to load, and Home already offers sign in
		sidebar.playlists = sidebar.playlists[:0]
		sidebar.playlistsRev++
		sidebar.likedCount = 0
		return
	}
	sidebar.loading = true
	request := sidebar.request
	pending := 1
	likedID := model.LikedPlaylistID(snapshot.Provider)
	if likedID != "" {
		pending++
	}
	done := func(err error) {
		pending--
		if pending == 0 {
			sidebar.finishLoad(e, request, err)
		} else if err != nil && e.Toast != nil {
			e.Toast(i18n.Word(sidebarLoadFailed), env.ToastError)
		}
	}
	act.Call[[]model.BrowseItem](e, protocol.MethodGetLibrary, protocol.Null{}, func(items []model.BrowseItem, err error) {
		if request != sidebar.request {
			return
		}
		if err == nil {
			sidebar.playlists = append(sidebar.playlists[:0], items...)
			sidebar.playlistsRev++
			for _, item := range items {
				if !widgets.IsLikedCollection(item, snapshot.Provider) || !sameLikedCollection(item.ID, likedID) {
					continue
				}
				if count, ok := sidebarCollectionCount(item.Subtitle); ok {
					sidebar.likedCount = count
					sidebar.likedCountFromLibrary = true
					break
				}
			}
		}
		done(err)
	})
	if likedID == "" {
		sidebar.likedCount = 0
		return
	}
	act.Call[model.PlaylistPage](e, protocol.MethodGetPlaylist, protocol.PlaylistParams{ID: likedID, CountOnly: true}, func(page model.PlaylistPage, err error) {
		if request != sidebar.request {
			return
		}
		if err == nil && !sidebar.likedCountFromLibrary {
			// a first page with more to come is not the count: say none rather than a wrong one
			sidebar.likedCount = likedCountUnknown
			switch {
			// Subsonic answers with the count alone; other services keep to what they list
			case likedID == model.SubsonicLikedPlaylistID && page.Total != nil:
				sidebar.likedCount = *page.Total
			case page.Continuation == nil || strings.TrimSpace(*page.Continuation) == "":
				sidebar.likedCount = len(page.Items)
			}
		}
		done(err)
	})
}

// likedCountUnknown is a liked count the provider has not given: the leaf shows no count.
const likedCountUnknown = -1

// sameLikedCollection reports whether a library card is the provider's own liked list the
// leaf opens (YouTube's VLLM is also LM), not the device's liked list beside it.
func sameLikedCollection(id, likedID string) bool {
	id = strings.TrimSpace(id)
	if strings.EqualFold(id, likedID) {
		return true
	}
	return likedID == "VLLM" && strings.EqualFold(id, "LM")
}

func sidebarCollectionKind(item model.BrowseItem) string {
	switch strings.ToLower(strings.TrimSpace(item.Kind)) {
	case "album", "single", "ep":
		return "Album"
	case "artist", "channel", "user":
		return "Artist"
	case model.FolderKind:
		return "Folder"
	default:
		return "Playlist"
	}
}

func sidebarCollectionRoute(item model.BrowseItem) env.Route {
	switch strings.ToLower(strings.TrimSpace(item.Kind)) {
	case "album", "single", "ep":
		return env.Route{Kind: env.RouteAlbum, ID: item.ID, Title: item.Title}
	case "artist", "channel", "user":
		return env.Route{Kind: env.RouteArtist, ID: item.ID, Title: item.Title}
	default:
		return env.Route{Kind: env.RoutePlaylist, ID: item.ID, Title: item.Title}
	}
}

func sidebarPinned(personal state.Personal, library []model.BrowseItem) []model.BrowseItem {
	byID := make(map[string]model.BrowseItem)
	for _, item := range library {
		byID[item.ID] = item
	}
	for _, item := range personal.Picks {
		byID[item.ID] = item.BrowseItem
	}
	for _, item := range personal.Saved {
		byID[item.ID] = item
	}
	for _, item := range personal.Recent {
		byID[item.ID] = item.BrowseItem
	}
	out := make([]model.BrowseItem, 0, len(personal.Pins))
	for _, id := range personal.Pins {
		if item, ok := byID[id]; ok {
			out = append(out, item)
		}
	}
	return out
}

func sidebarCollectionCount(caption *string) (int, bool) {
	if caption == nil {
		return 0, false
	}
	for _, field := range strings.Fields(*caption) {
		value := strings.ReplaceAll(strings.Trim(field, "(),"), ",", "")
		if count, err := strconv.Atoi(value); err == nil && count >= 0 {
			return count, true
		}
	}
	return 0, false
}

func (sidebar *Sidebar) collections(snapshot state.State) []sidebarCollection {
	likedID := model.LikedPlaylistID(snapshot.Provider)
	likedRoute := env.Route{Kind: env.RouteLibrary, Params: "songs", Title: "Liked songs"}
	if likedID != "" {
		likedRoute = env.Route{Kind: env.RoutePlaylist, ID: likedID, Title: "Liked songs"}
	}
	liked := model.BrowseItem{Kind: "playlist", ID: likedID, Title: "Liked songs"}
	items := []sidebarCollection{{card: liked, route: likedRoute, liked: true}}
	seen := map[string]struct{}{likedID: {}}
	for _, item := range sidebarPinned(snapshot.Personal, sidebar.playlists) {
		if item.ID == "" || widgets.IsLikedCollection(item, snapshot.Provider) {
			continue
		}
		if _, exists := seen[item.ID]; exists {
			continue
		}
		seen[item.ID] = struct{}{}
		// a pin stands at the top, outside whatever folder holds it
		item.Folders = nil
		items = append(items, sidebarCollection{card: item, route: sidebarCollectionRoute(item)})
	}
	tree := model.FolderTree(sidebar.playlists)
	folded := make(map[string]int) // folded folder id -> its line
	for _, item := range tree {
		if item.ID == "" || widgets.IsLikedCollection(item, snapshot.Provider) {
			continue
		}
		if _, exists := seen[item.ID]; exists {
			continue
		}
		seen[item.ID] = struct{}{}
		if at := slices.IndexFunc(item.Folders, func(folder model.FolderRef) bool { return !sidebar.expanded[folder.ID] }); at >= 0 {
			line := folded[item.Folders[at].ID]
			items[line].hidden = append(items[line].hidden, item.ID)
			continue
		}
		entry := sidebarCollection{card: item, route: sidebarCollectionRoute(item)}
		if item.IsFolder() {
			entry.route = env.FolderRoute(item.ID, item.Title)
			entry.open = sidebar.expanded[item.ID]
			for _, child := range tree {
				// a pinned playlist stands at the top, not in here
				if _, pinned := seen[child.ID]; !pinned && !child.IsFolder() && child.InFolder(item.ID) {
					entry.size++
				}
			}
			if !entry.open {
				folded[item.ID] = len(items)
			}
		}
		items = append(items, entry)
	}
	return items
}

// playlistLines is the collections the Playlists folder counts: every playlist,
// folded away or not, and no folder.
func (sidebar *Sidebar) playlistLines(collections []sidebarCollection) int {
	count := 0
	for _, item := range collections {
		if !item.card.IsFolder() {
			count++
		}
		for _, id := range item.hidden {
			if !strings.HasPrefix(id, "spotify:folder:") {
				count++
			}
		}
	}
	return count
}

func sidebarRouteMatches(current, candidate env.Route) bool {
	if candidate.ID != "" {
		return current.Kind == candidate.Kind && current.ID == candidate.ID
	}
	return current.Kind == candidate.Kind && current.Params == candidate.Params
}

func (sidebar *Sidebar) collectionRow(key string) *sidebarCollectionRow {
	row := sidebar.rows[key]
	if row == nil {
		row = new(sidebarCollectionRow)
		sidebar.rows[key] = row
	}
	return row
}

func sidebarNavigate(e *env.Env, route env.Route) {
	if e.Nav.NowPlaying() {
		// a rail press leaves the sheet instead of stacking a page over it:
		// the page it was opened over is still below, so asking for that page
		// closes the sheet and anything else replaces it
		stack := e.Nav.Stack()
		if len(stack) >= 2 && stack[len(stack)-2] == route {
			e.Nav.Back()
		} else {
			e.Nav.Replace(route)
		}
		return
	}
	if e.Nav.Current() == route {
		return
	}
	e.Nav.Push(route)
}

func sidebarItemKey(item sidebarCollection, index int) string {
	if item.card.ID != "" {
		return item.card.ID
	}
	return fmt.Sprintf("%s:%d", item.card.Title, index)
}

func sidebarPlaying(snapshot state.State, item sidebarCollection) bool {
	return !item.card.IsFolder() && snapshot.Queue.SourceName != nil && strings.EqualFold(strings.TrimSpace(*snapshot.Queue.SourceName), strings.TrimSpace(item.card.Title))
}

func sidebarCardCount(item model.BrowseItem) (int, bool) {
	if count, ok := sidebarCollectionCount(item.Subtitle); ok {
		return count, true
	}
	return sidebarCollectionCount(item.PlayCount)
}

func sidebarAlbumArtist(item model.BrowseItem) string {
	for _, artist := range item.ArtistRuns {
		name := strings.TrimSpace(artist.Text)
		if name != "" && !strings.EqualFold(name, strings.TrimSpace(item.Title)) {
			return name
		}
	}
	if item.Subtitle == nil {
		return ""
	}
	name := strings.TrimSpace(*item.Subtitle)
	if name == "" || strings.EqualFold(name, strings.TrimSpace(item.Title)) || strings.EqualFold(name, "Album") {
		return ""
	}
	return name
}

// sidebarSongs is the translated song count as spans, so the number keeps its face.
func sidebarSongs(e *env.Env, count int) []kit.Span {
	sentence := i18n.T("%s songs")
	if count == 1 {
		sentence = i18n.T("%s song")
	}
	before, after, _ := strings.Cut(sentence, "%s")
	return []kit.Span{{Text: before}, {Text: widgets.Count(count), Mono: e.Th.Engraved()}, {Text: after}}
}

// sidebarCaption is a leaf's second line in caption, fg3 (fg2 on the open page's line).
// A sentence too long for its line is drawn as one, ending in an ellipsis.
func sidebarCaption(e *env.Env, item sidebarCollection, likedCount int, selected bool) layout.Widget {
	ink := e.Th.R.Fg3
	if selected {
		ink = e.Th.R.Fg2
	}
	spans := sidebarCaptionSpans(e, item, likedCount)
	return func(gtx layout.Context) layout.Dimensions {
		if len(spans) == 0 {
			return layout.Dimensions{}
		}
		sentence := func(gtx layout.Context) layout.Dimensions {
			return kit.Sentence(gtx, e.Th.Theme, e.Th.T.Caption, ink, spans)
		}
		if len(spans) > 1 && wide(gtx, sentence) <= gtx.Constraints.Max.X {
			return sentence(gtx)
		}
		return kit.Text(e.Th.Theme, e.Th.T.Caption, ink, sidebarCaptionText(spans))(gtx)
	}
}

// sidebarCaptionText is the caption's words as one string.
func sidebarCaptionText(spans []kit.Span) string {
	var words strings.Builder
	for _, span := range spans {
		words.WriteString(span.Text)
	}
	return words.String()
}

// sidebarCaptionSpans is what a leaf's second line says; a sentence with a figure is
// more than one span.
func sidebarCaptionSpans(e *env.Env, item sidebarCollection, likedCount int) []kit.Span {
	one := func(words string) []kit.Span { return []kit.Span{{Text: words}} }
	if item.liked {
		if likedCount < 0 {
			return nil
		}
		if likedCount == 0 {
			return one(i18n.T("No songs yet"))
		}
		return sidebarSongs(e, likedCount)
	}
	kind := sidebarCollectionKind(item.card)
	switch kind {
	case "Folder":
		if item.size == 1 {
			return one(i18n.T("Folder · 1 playlist"))
		}
		return one(i18n.Tf("Folder · %d playlists", item.size))
	case "Playlist":
		if count, ok := sidebarCardCount(item.card); ok {
			return append(one(i18n.T("Playlist · ")), sidebarSongs(e, count)...)
		}
	case "Album":
		if artist := sidebarAlbumArtist(item.card); artist != "" {
			return one(i18n.Tf("Album · %s", artist))
		}
	}
	return one(i18n.Word(kind))
}

// layoutCollectionArt draws a leaf's cover size pixels square; Liked songs is the
// music's field with its heart.
func (sidebar *Sidebar) layoutCollectionArt(gtx layout.Context, e *env.Env, row *sidebarCollectionRow, item sidebarCollection, size int) layout.Dimensions {
	gtx.Constraints = layout.Exact(image.Pt(size, size))
	if item.liked {
		bounds := image.Rectangle{Max: image.Pt(size, size)}
		look.FillArt(gtx, e.Th, bounds.Size(), look.Shape{Cut: 3}, e.Th.Accent.Field)
		glyph(gtx, e.Th, look.Icon.Heart, e.Th.Accent.Ink, gtx.Dp(18), size/2, size/2, 0, 1)
		return layout.Dimensions{Size: bounds.Size()}
	}
	thumbnail := ""
	if item.card.Thumbnail != nil {
		thumbnail = *item.card.Thumbnail
	}
	if item.card.IsFolder() {
		return widgets.EmptyCover(gtx, e.Th, image.Pt(size, size), look.Shape{Cut: 3}, look.Icon.Folder)
	}
	if strings.TrimSpace(thumbnail) == "" {
		// a playlist with nothing to show wears the empty plate, not the loading hatch
		return widgets.EmptyCover(gtx, e.Th, image.Pt(size, size), look.Shape{Cut: 3}, look.Icon.Playlist)
	}
	return row.art.Layout(gtx, e.Th, e.Art, thumbnail, image.Pt(size, size), look.Shape{Cut: 3}, e.Th.Motion.Field)
}

func (sidebar *Sidebar) openCollectionMenu(e *env.Env, row *sidebarCollectionRow, item sidebarCollection) {
	if item.liked && item.card.ID == "" || item.card.IsFolder() {
		return
	}
	card := item.card
	row.menu.OpenAt(e, env.MenuTarget{Card: &card}, e.Overlays.Press())
}

// ShareFolders makes other unfold the same library folders as sidebar.
func (sidebar *Sidebar) ShareFolders(other *Sidebar) {
	sidebar.initialize()
	other.initialize()
	other.expanded = sidebar.expanded
}

// ConsumeNavigation reports and clears a destination activation from this view.
func (sidebar *Sidebar) ConsumeNavigation() bool {
	navigated := sidebar.navigated
	sidebar.navigated = false
	return navigated
}

// ConsumeNewPlaylistRequest reports and clears a New playlist activation.
func (sidebar *Sidebar) ConsumeNewPlaylistRequest() bool {
	requested := sidebar.newPlaylistRequested
	sidebar.newPlaylistRequested = false
	return requested
}

// OpenNewPlaylistDialog opens the sidebar-owned dialog for window-level layout.
func (sidebar *Sidebar) OpenNewPlaylistDialog() {
	sidebar.newPlaylist.Open = true
}

// LayoutDialogs draws sidebar dialogs once with the window's constraints.
func (sidebar *Sidebar) LayoutDialogs(gtx layout.Context, e *env.Env) layout.Dimensions {
	return sidebar.newPlaylist.Layout(gtx, e)
}

// Layout draws the tree across gtx.Constraints.Max on the window's paper: rail is the
// fold, 0 the tree at 272, 1 the 72 dp rail.
func (sidebar *Sidebar) Layout(gtx layout.Context, e *env.Env, class look.Class, rail float32) layout.Dimensions {
	if e == nil || e.Th == nil || e.Nav == nil || e.Store == nil || class == look.Compact {
		return layout.Dimensions{}
	}
	sidebar.initialize()
	snapshot := e.Store.Snapshot()
	if !sidebar.loaded || sidebar.loadedProvider != snapshot.Provider || sidebar.libraryRev != snapshot.LibraryRevision ||
		sidebar.loadedSignedIn != providerSignedIn(snapshot, snapshot.Provider) {
		sidebar.refresh(e, snapshot)
	}
	return sidebar.layoutTree(look.On(gtx, e.Th, e.Th.Planes().Side), e, rail, snapshot)
}
