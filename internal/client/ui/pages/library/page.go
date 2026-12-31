// Package library implements the retained Library page.
package library

import (
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/pages/pagesheet"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/sheet"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/widgets"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

var libraryTabs = []string{"Playlists", "Songs", "Albums", "Artists", "Local"}

// libraryTabGlosses are the tabs' kanji for the masthead and the tategaki ([INFERENCE]
// proposals, as sheet's numbering): song collections, songs, records, performers, at hand.
var libraryTabGlosses = []string{"曲集", "曲", "盤", "演者", "手元"}

type folderActions struct {
	rescan kit.Plaque
	remove kit.Plaque

	countLabel string
}

// Page is the retained Library surface.
type Page struct {
	tabs     kit.Tabs
	selected int
	// folder is the library folder the page shows, "" the top level
	folder      string
	folderTitle string
	// listed reports that this request has brought the playlists
	listed        bool
	scroll        look.Scroller
	header        widgets.Header
	filter        kit.Search
	filterOpen    bool
	focusNext     bool
	playlistsGrid widgets.Grid
	albumsGrid    widgets.Grid
	artistsGrid   widgets.Grid
	tracks        widgets.TrackTable
	localTracks   widgets.TrackTable
	reveal        sheet.Reveal
	strip         pagesheet.Strip

	filterButton kit.IconPlaque
	newButton    kit.Plaque
	importButton kit.IconPlaque
	addFolder    kit.Plaque
	retry        kit.Plaque
	folders      map[string]*folderActions

	newDialog    newPlaylistDialog
	importDialog importPlaylistDialog
	folderDialog folderDialog

	playlists       []model.BrowseItem
	playlistItems   []model.BrowseItem
	liked           []model.Track
	likedTotal      int // how many there are, where the list shows only the first
	likedID         string
	albums          []model.BrowseItem
	artists         []model.BrowseItem
	local           model.LocalLibrary
	filteredCards   []model.BrowseItem
	filteredTracks  []model.Track
	filteredIndices []int
	filteredFolders []string
	filterKey       string

	loaded          bool
	loading         bool
	likedLoading    bool
	likedAnswered   string // the liked list last read, so a reload of an empty one stays put
	localLoaded     bool
	localLoading    bool
	rescanRequested bool
	errText         string
	localError      string
	request         uint64
	localRequest    uint64
	pending         int
	provider        model.Provider
	libraryRev      uint64
	localRev        uint64
}

// New constructs a retained Library page.
func New(r env.Route) env.Page {
	selected := 0
	switch strings.ToLower(strings.TrimSpace(r.Params)) {
	case "songs":
		selected = 1
	case "albums":
		selected = 2
	case "artists":
		selected = 3
	case "local", "local music":
		selected = 4
	}
	p := &Page{selected: selected, folders: make(map[string]*folderActions)}
	if folder, ok := strings.CutPrefix(r.Params, env.FolderParams); ok {
		p.folder, p.folderTitle = folder, r.Title
	}
	return p
}

// Title returns the page title.
func (p *Page) Title() string { return i18n.T("Library") }

// Masthead names the tab shown on the frame's masthead and says how far the page is read.
func (p *Page) Masthead() (part, partGloss string, progress float32) {
	return libraryTabs[p.selected], libraryTabGlosses[p.selected], p.scroll.Progress()
}

// FocusFilter opens and focuses the current-tab filter for Ctrl F.
func (p *Page) FocusFilter(gtx layout.Context) {
	p.filterOpen = true
	p.filter.Focus(gtx)
}

// firstLikedLoad reports liked songs on their way that have not been read yet.
func (p *Page) firstLikedLoad() bool {
	return p.likedLoading && len(p.liked) == 0 && p.likedAnswered != p.likedID
}

// Refresh reloads all provider library collections.
func (p *Page) Refresh(e *env.Env) {
	state := e.Store.Snapshot()
	if state.ChangedLibraryID == "" && state.LibraryRevision != p.libraryRev {
		// perhaps another account or server, whose liked list has the same id
		p.likedAnswered = ""
	}
	p.loaded = true
	p.loading = true
	p.listed = false
	p.errText = ""
	p.request++
	p.pending = 4
	p.provider = state.Provider
	p.likedID = model.LikedPlaylistID(state.Provider)
	p.libraryRev = state.LibraryRevision
	p.invalidateFilter()
	req := p.request

	act.Call[[]model.BrowseItem](e, protocol.MethodGetLibrary, protocol.Null{}, func(items []model.BrowseItem, err error) {
		if req != p.request {
			return
		}
		if err == nil {
			p.showPlaylists(items)
		}
		p.finishRequest(err)
	})
	act.Call[[]model.BrowseItem](e, protocol.MethodGetLibraryAlbums, protocol.Null{}, func(items []model.BrowseItem, err error) {
		if req != p.request {
			return
		}
		if err == nil {
			p.albums = items
			p.invalidateFilter()
		}
		p.finishRequest(err)
	})
	act.Call[[]model.BrowseItem](e, protocol.MethodGetLibraryArtists, protocol.Null{}, func(items []model.BrowseItem, err error) {
		if req != p.request {
			return
		}
		if err == nil {
			p.artists = items
			p.invalidateFilter()
		}
		p.finishRequest(err)
	})
	p.likedLoading = p.likedID != ""
	if p.likedID == "" {
		p.liked, p.likedTotal = nil, 0
		p.rebuildPlaylists()
		p.finishRequest(nil)
	} else {
		act.Call[model.PlaylistPage](e, protocol.MethodGetPlaylist, protocol.PlaylistParams{ID: p.likedID}, func(page model.PlaylistPage, err error) {
			if req != p.request {
				return
			}
			p.likedLoading = false
			if err == nil {
				p.liked, p.likedTotal = page.Items, 0
				p.likedAnswered = p.likedID
				if p.likedID == model.SubsonicLikedPlaylistID && page.Total != nil {
					p.likedTotal = *page.Total
				}
				p.rebuildPlaylists()
			}
			p.finishRequest(err)
		})
	}
	if p.selected == 4 {
		p.refreshLocal(e)
	}
}

func (p *Page) finishRequest(err error) {
	if err != nil && p.errText == "" {
		p.errText = err.Error()
	}
	p.pending--
	if p.pending == 0 {
		p.loading = false
	}
}

func playlistOrigin(id string) string {
	if model.IsRyotunesOwn(id) || model.ProviderOf(id) == model.ProviderLocal {
		return i18n.T("This PC")
	}
	return i18n.T("Online")
}

func (p *Page) rebuildPlaylists() {
	// Keep device likes separate from an online provider's synthetic Likes card.
	isLiked := func(item model.BrowseItem) bool {
		return p.likedID != "" && widgets.IsLikedCollection(item, p.provider) && playlistOrigin(item.ID) == playlistOrigin(p.likedID)
	}
	p.playlistItems = p.playlistItems[:0]
	if p.likedID != "" {
		subtitle := pluralSongs(max(p.likedTotal, len(p.liked)))
		for _, item := range p.playlists {
			if !isLiked(item) {
				continue
			}
			if candidate := value(item.Subtitle); candidate != "" {
				subtitle = candidate
				break
			}
		}
		p.playlistItems = append(p.playlistItems, model.BrowseItem{Kind: "playlist", ID: p.likedID, Title: "Liked songs", Subtitle: &subtitle})
	}
	for _, item := range model.FolderTree(p.playlists) {
		if !isLiked(item) {
			p.playlistItems = append(p.playlistItems, item)
		}
	}
	for i := range p.playlistItems {
		item := &p.playlistItems[i]
		if item.IsFolder() {
			if item.ID == p.folder {
				p.folderTitle = item.Title
			}
			subtitle := folderPlaylists(p.playlistItems, item.ID)
			item.Subtitle = &subtitle
			continue
		}
		label := playlistOrigin(item.ID)
		if sub := value(item.Subtitle); sub != "" {
			label += " · " + sub
		}
		item.Subtitle = &label
	}
	p.invalidateFilter()
}

// showPlaylists takes a fresh library list. A folder it no longer has (deleted
// in Spotify, or another provider's) gives way to the top level.
func (p *Page) showPlaylists(items []model.BrowseItem) {
	p.playlists, p.listed = items, true
	p.rebuildPlaylists()
	if !slices.ContainsFunc(p.playlistItems, func(item model.BrowseItem) bool { return item.IsFolder() && item.ID == p.folder }) {
		p.folder, p.folderTitle = "", ""
		p.invalidateFilter()
	}
}

// waitsForFolder reports a folder page that does not know its content yet.
func (p *Page) waitsForFolder() bool { return p.selected == 0 && p.folder != "" && !p.listed }

// folderPlaylists is a folder card's caption: the playlists in it at any depth.
func folderPlaylists(tree []model.BrowseItem, id string) string {
	count := 0
	for _, item := range tree {
		if !item.IsFolder() && item.InFolder(id) {
			count++
		}
	}
	if count == 1 {
		return i18n.T("Folder · 1 playlist")
	}
	return i18n.Tf("Folder · %d playlists", count)
}

// playlistCount is how many playlists the library holds, folders aside.
func (p *Page) playlistCount() int {
	count := 0
	for _, item := range p.playlistItems {
		if !item.IsFolder() {
			count++
		}
	}
	return count
}

// visiblePlaylists is the Playlists tab's cards: the open folder's own items,
// or with a query every match in it at any depth.
func (p *Page) visiblePlaylists(query string) []model.BrowseItem {
	var out []model.BrowseItem
	for _, item := range p.playlistItems {
		if query == "" && item.ParentFolder() == p.folder || query != "" && (p.folder == "" || item.InFolder(p.folder)) {
			out = append(out, item)
		}
	}
	return out
}

func (p *Page) refreshLocal(e *env.Env) {
	state := e.Store.Snapshot()
	p.localLoaded = true
	p.localLoading = true
	p.localError = ""
	p.localRequest++
	p.localRev = state.LocalRevision
	p.invalidateFilter()
	req := p.localRequest
	act.Call[model.LocalLibrary](e, protocol.MethodGetLocalLibrary, protocol.Null{}, func(local model.LocalLibrary, err error) {
		if req != p.localRequest {
			return
		}
		p.localLoading = false
		if err != nil {
			p.localError = err.Error()
			if p.rescanRequested {
				e.Toast(err.Error(), env.ToastError)
				p.rescanRequested = false
			}
			return
		}
		p.local = local
		p.syncFolderButtons()
		p.invalidateFilter()
		if p.rescanRequested {
			e.Toast(i18n.T("Local music rescanned"), env.ToastSuccess)
			p.rescanRequested = false
		}
	})
}

func (p *Page) syncFolderButtons() {
	keep := make(map[string]struct{}, len(p.local.Folders))
	for _, folder := range p.local.Folders {
		keep[folder] = struct{}{}
		if p.folders[folder] == nil {
			p.folders[folder] = new(folderActions)
		}
	}
	for folder := range p.folders {
		if _, ok := keep[folder]; !ok {
			delete(p.folders, folder)
		}
	}
}

// Layout renders Library through one virtualised scroller and protected dialogs.
func (p *Page) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	state := e.Store.Snapshot()
	if !p.loaded || p.provider != state.Provider || p.libraryRev != state.LibraryRevision {
		p.Refresh(e)
	}
	if p.selected == 4 && (!p.localLoaded || p.localRev != state.LocalRevision) && !p.localLoading {
		p.refreshLocal(e)
	}
	p.handleActions(gtx, e)
	if index, ok := p.tabs.Changed(); ok && index >= 0 && index < len(libraryTabs) {
		p.selected = index
		p.invalidateFilter()
		if index == 4 && !p.localLoaded {
			p.refreshLocal(e)
		}
	}

	var dims layout.Dimensions
	if p.selected != 4 && p.loading && (p.waitsForFolder() || len(p.playlistItems)+len(p.liked)+len(p.albums)+len(p.artists) == 0) {
		dims = widgets.Loading(e, widgets.LoadingGrid)(gtx)
	} else if p.selected != 4 && p.errText != "" && (p.waitsForFolder() || len(p.playlistItems)+len(p.liked)+len(p.albums)+len(p.artists) == 0) && !p.libraryNeedsSignIn(e) {
		dims = widgets.Failed(e, p.errText, &p.retry)(gtx)
	} else {
		dims = p.layoutPage(gtx, e)
	}
	p.newDialog.Layout(gtx, e, p)
	p.importDialog.Layout(gtx, e, p)
	p.folderDialog.Layout(gtx, e, p)
	return dims
}

func (p *Page) handleActions(gtx layout.Context, e *env.Env) {
	if p.retry.Clicked(gtx) {
		if p.selected == 4 {
			p.refreshLocal(e)
		} else {
			p.Refresh(e)
		}
	}
	if p.filterButton.Clicked(gtx) {
		p.filterOpen = !p.filterOpen
		if p.filterOpen {
			p.focusNext = true
		} else {
			p.filter.SetText("")
			p.invalidateFilter()
		}
	}
	if p.newButton.Clicked(gtx) {
		p.newDialog.Open()
	}
	if p.importButton.Clicked(gtx) {
		p.importDialog.Open()
	}
	if p.addFolder.Clicked(gtx) {
		p.folderDialog.Open()
	}
	for _, folder := range p.local.Folders {
		actions := p.folders[folder]
		if actions == nil {
			continue
		}
		if actions.rescan.Clicked(gtx) && !p.localLoading {
			p.rescanRequested = true
			e.Toast(i18n.T("Rescanning local music"), env.ToastInfo)
			p.refreshLocal(e)
		}
		if actions.remove.Clicked(gtx) {
			path := folder
			act.Call[model.LocalLibrary](e, protocol.MethodRemoveLocalFolder, protocol.PathParams{Path: path}, func(local model.LocalLibrary, err error) {
				if err != nil {
					e.Toast(err.Error(), env.ToastError)
					return
				}
				p.local = local
				p.syncFolderButtons()
				p.invalidateFilter()
				pagesheet.OfferUndo(e, i18n.Tf("Stopped watching %s.", filepath.Base(path)), func() { p.watchFolder(e, path) })
			})
		}
	}
}

// watchFolder adds path back to the watched folders (an Undo of Remove).
func (p *Page) watchFolder(e *env.Env, path string) {
	act.Call[model.LocalLibrary](e, protocol.MethodAddLocalFolder, protocol.PathParams{Path: path}, func(local model.LocalLibrary, err error) {
		if err != nil {
			e.Toast(err.Error(), env.ToastError)
			return
		}
		p.local = local
		p.localLoaded = true
		p.syncFolderButtons()
		p.invalidateFilter()
	})
}

func (p *Page) layoutPage(gtx layout.Context, e *env.Env) layout.Dimensions {
	query := strings.TrimSpace(p.filter.Text())
	key := fmt.Sprintf("%d\x00%s", p.selected, strings.ToLower(query))
	if key != p.filterKey {
		p.rebuildFilter(query)
	}
	count := p.elementCount(gtx, e)
	return p.scroll.Layout(gtx, e.Th, count, func(gtx layout.Context, index int) layout.Dimensions {
		return p.reveal.Group(gtx, e.Th, index, func(gtx layout.Context) layout.Dimensions {
			switch index {
			case 0:
				return layout.Inset{Top: e.Th.Sp.S2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.layoutHeader(gtx, e)
				})
			case 1:
				return p.layoutTabs(gtx, e)
			default:
				return p.layoutTabElement(gtx, e, index-2)
			}
		})
	})
}

// layoutHeader is the Library's page head: the title, a lead naming the provider, and the
// library's spec strip, counted up the first time it arrives.
func (p *Page) layoutHeader(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.header.Place = sheet.Library
	p.header.Part, p.header.PartGloss = libraryTabs[p.selected], libraryTabGlosses[p.selected]
	if p.selected == 4 {
		p.strip.Set(0, i18n.T("Playlists"), len(p.local.Playlists), false)
		p.strip.Set(1, i18n.T("Songs"), len(p.local.Songs), false)
		p.strip.Set(2, i18n.T("Albums"), len(p.local.Albums), false)
		p.strip.Set(3, i18n.T("Artists"), len(p.local.Artists), false)
		p.strip.Set(4, i18n.T("Folders"), len(p.local.Folders), false)
		p.strip.Len(5)
		p.header.Specs = p.strip.Specs(e.Th, !p.localLoading)
		return p.header.Layout(gtx, e, i18n.T("Library"), p.lead(), nil)
	}
	p.strip.Set(0, i18n.T("Playlists"), p.playlistCount(), false)
	p.strip.Set(1, i18n.T("Songs"), max(p.likedTotal, len(p.liked)), false)
	p.strip.Set(2, i18n.T("Albums"), len(p.albums), false)
	p.strip.Set(3, i18n.T("Artists"), len(p.artists), false)
	p.strip.Len(4)
	p.header.Specs = p.strip.Specs(e.Th, !p.loading || len(p.playlistItems)+len(p.liked)+len(p.albums)+len(p.artists) > 0)
	return p.header.Layout(gtx, e, i18n.T("Library"), p.lead(), nil)
}

func (p *Page) lead() string {
	if p.selected == 0 && p.folder != "" {
		return i18n.Tf("Folder · %s", p.folderTitle)
	}
	if p.selected == 4 {
		return i18n.T("Files on this computer · M3U, M3U8 and M3UP playlists in watched folders")
	}
	if p.selected == 1 && p.provider != model.ProviderLocal {
		return i18n.Tf("Songs liked on %s", look.ProviderName(p.provider))
	}
	if p.provider == model.ProviderLocal {
		return i18n.T("The music in your folders and the playlists you keep on this computer.")
	}
	return i18n.Tf("What you saved on %s, and the music in your folders.", look.ProviderName(p.provider))
}

func (p *Page) layoutTabs(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.tabs.Labels, p.tabs.Selected = i18n.Words(libraryTabs), p.selected
	p.filterButton.Kind, p.filterButton.Icon, p.filterButton.Description = kit.PlaqueQuiet, look.Icon.Filter, i18n.T("Filter library")
	if p.filterOpen {
		p.filterButton.Kind, p.filterButton.Description = kit.PlaqueOn, i18n.T("Close library filter")
	}
	p.newButton.Kind, p.newButton.Icon, p.newButton.Label = kit.PlaqueLine, look.Icon.Add, i18n.T("New playlist")
	p.importButton.Kind, p.importButton.Icon, p.importButton.Description = kit.PlaqueQuiet, look.Icon.OpenInNew, i18n.T("Import playlist")
	p.filter.Placeholder = filterHint(libraryTabs[p.selected])
	if p.focusNext {
		p.filter.Focus(gtx)
		p.focusNext = false
	}
	actions := func(gtx layout.Context) layout.Dimensions {
		search := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = min(gtx.Constraints.Max.X, gtx.Dp(280))
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(280))
			look.EditKeys(gtx, &p.filter.Editor)
			return p.filter.Layout(gtx, e.Th.Theme)
		})
		filter := layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.filterButton.Layout(gtx, e.Th.Theme) })
		if p.filterOpen && p.selected == 0 {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				search,
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				filter,
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.importButton.Layout(gtx, e.Th.Theme) }),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.newButton.Layout(gtx, e.Th.Theme) }),
			)
		}
		if p.filterOpen {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				search,
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				filter,
			)
		}
		if p.selected == 0 {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				filter,
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.importButton.Layout(gtx, e.Th.Theme) }),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.newButton.Layout(gtx, e.Th.Theme) }),
			)
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, filter)
	}
	bottom := unit.Dp(13)
	if p.stateFollowsTabs() {
		bottom = 0
	}
	return p.inset(e, 13, bottom, func(gtx layout.Context) layout.Dimensions {
		if e.Th.Class == look.Compact {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.tabs.Layout(gtx, e.Th.Theme)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
				layout.Rigid(actions),
			)
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				dims := p.tabs.Layout(gtx, e.Th.Theme)
				if !e.Th.Engraved() {
					dims.Size.X = max(dims.Size.X, gtx.Constraints.Min.X)
				}
				return dims
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(13)}.Layout),
			layout.Rigid(actions),
		)
	})(gtx)
}

// stateFollowsTabs reports whether the tab's first element is a page state,
// which brings its own gap.
func (p *Page) stateFollowsTabs() bool {
	switch p.selected {
	case 0, 2, 3:
		return len(p.filteredCards) == 0
	case 1:
		return len(p.filteredTracks) == 0
	default:
		return !p.localLoading && p.localError != "" && len(p.local.Folders)+len(p.local.Songs) == 0
	}
}

func (p *Page) inset(e *env.Env, top, bottom unit.Dp, body layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		inset := look.ContentInset(e.Th.Class)
		return layout.Inset{Left: inset, Right: inset, Top: top, Bottom: bottom}.Layout(gtx, body)
	}
}

func (p *Page) elementCount(gtx layout.Context, e *env.Env) int {
	inner := max(1, gtx.Constraints.Max.X-2*gtx.Dp(look.ContentInset(e.Th.Class)))
	switch p.selected {
	case 0:
		if len(p.filteredCards) == 0 {
			return 3
		}
		return 2 + p.playlistsGrid.Rows(gtx, inner, len(p.filteredCards))
	case 1:
		if len(p.filteredTracks) == 0 {
			return 3
		}
		return 3 + len(p.filteredTracks)
	case 2:
		if len(p.filteredCards) == 0 {
			return 3
		}
		return 2 + p.albumsGrid.Rows(gtx, inner, len(p.filteredCards))
	case 3:
		if len(p.filteredCards) == 0 {
			return 3
		}
		return 2 + p.artistsGrid.Rows(gtx, inner, len(p.filteredCards))
	default:
		return 2 + p.localElementCount(gtx, inner)
	}
}

func (p *Page) layoutTabElement(gtx layout.Context, e *env.Env, index int) layout.Dimensions {
	switch p.selected {
	case 0:
		return p.layoutGridElement(gtx, e, &p.playlistsGrid, p.filteredCards, index)
	case 1:
		return p.layoutTrackElement(gtx, e, p.filteredTracks, p.filteredIndices, p.likedID, "Liked songs", &p.tracks, index)
	case 2:
		return p.layoutGridElement(gtx, e, &p.albumsGrid, p.filteredCards, index)
	case 3:
		return p.layoutGridElement(gtx, e, &p.artistsGrid, p.filteredCards, index)
	default:
		return p.layoutLocalElement(gtx, e, index)
	}
}

func (p *Page) layoutGridElement(gtx layout.Context, e *env.Env, grid *widgets.Grid, items []model.BrowseItem, index int) layout.Dimensions {
	if len(items) == 0 {
		body := i18n.T("Save something and it will appear here.")
		if p.selected == 0 && p.folder != "" && strings.TrimSpace(p.filter.Text()) == "" {
			body = i18n.T("Add playlists to it in Spotify.")
		}
		return widgets.EmptyState(e, look.Icon.Library, p.emptyTitle(e), body)(gtx)
	}
	// a card's click area reaches up by its lift, so rows must not touch
	bottom := gtx.Metric.PxToDp(widgets.CardRise(gtx, e.Th))
	inner := max(1, gtx.Constraints.Max.X-2*gtx.Dp(look.ContentInset(e.Th.Class)))
	if index+1 == grid.Rows(gtx, inner, len(items)) {
		bottom = 34
	}
	return p.inset(e, 0, bottom, func(gtx layout.Context) layout.Dimensions { return grid.Row(gtx, e, items, index) })(gtx)
}

func (p *Page) layoutTrackElement(gtx layout.Context, e *env.Env, items []model.Track, indices []int, sourceID, sourceName string, table *widgets.TrackTable, index int) layout.Dimensions {
	if len(items) == 0 {
		if p.selected == 1 && p.firstLikedLoad() {
			return p.inset(e, 13, 34, widgets.Skeleton(e, widgets.LoadingTable))(gtx)
		}
		body := i18n.T("Like a song and it will appear here.")
		if strings.TrimSpace(p.filter.Text()) != "" {
			body = i18n.T("Clear the filter to see every song.")
		}
		return widgets.EmptyState(e, look.Icon.HeartOutline, p.emptyTitle(e), body)(gtx)
	}
	opts := widgets.TrackTableOpts{
		Columns:       widgets.ColArt | widgets.ColAlbum,
		Context:       "library",
		SourceID:      sourceID,
		SourceName:    sourceName,
		SourceItems:   p.trackSource(),
		DisplayItems:  items,
		SourceIndices: indices,
	}
	if index == 0 {
		return p.inset(e, 0, 0, func(gtx layout.Context) layout.Dimensions { return table.Header(gtx, e, opts) })(gtx)
	}
	row := index - 1
	bottom := unit.Dp(0)
	if row+1 == len(items) {
		bottom = 34
	}
	return p.inset(e, 0, bottom, func(gtx layout.Context) layout.Dimensions { return table.Row(gtx, e, items, row, opts) })(gtx)
}

func (p *Page) trackSource() []model.Track {
	if p.selected == 4 {
		return p.local.Songs
	}
	return p.liked
}

func (p *Page) localElementCount(gtx layout.Context, inner int) int {
	if p.localLoading && len(p.local.Folders)+len(p.local.Songs) == 0 || p.localError != "" && len(p.local.Folders)+len(p.local.Songs) == 0 {
		return 1
	}
	folders := p.visibleFolders()
	folderRows := len(folders)
	if folderRows == 0 {
		folderRows = 1
	}
	trackRows := 1
	if len(p.filteredTracks) > 0 {
		trackRows += len(p.filteredTracks)
	}
	count := 1 + folderRows + trackRows
	if len(p.filteredCards) > 0 {
		count += 1 + p.playlistsGrid.Rows(gtx, inner, len(p.filteredCards))
	}
	return count
}

func (p *Page) layoutLocalElement(gtx layout.Context, e *env.Env, index int) layout.Dimensions {
	if p.localLoading && len(p.local.Folders)+len(p.local.Songs) == 0 {
		return p.inset(e, 13, 34, widgets.Skeleton(e, widgets.LoadingTable))(gtx)
	}
	if p.localError != "" && len(p.local.Folders)+len(p.local.Songs) == 0 {
		return widgets.Failed(e, p.localError, &p.retry)(gtx)
	}
	if index == 0 {
		p.addFolder.Kind, p.addFolder.Icon, p.addFolder.Label, p.addFolder.Small = kit.PlaqueQuiet, look.Icon.Add, i18n.T("Add folder"), true
		return p.inset(e, 13, 13, func(gtx layout.Context) layout.Dimensions {
			return widgets.RuledHead(gtx, e, i18n.T("Watched folders"), look.Count(e.Th, len(p.local.Folders)), func(gtx layout.Context) layout.Dimensions {
				return p.addFolder.Layout(gtx, e.Th.Theme)
			})
		})(gtx)
	}
	index--
	folders := p.visibleFolders()
	folderRows := len(folders)
	if folderRows == 0 {
		folderRows = 1
	}
	if index < folderRows {
		// The local empty state below brings its own gap.
		stateNext := index+1 == folderRows && len(p.filteredTracks) == 0 && len(p.filteredCards) == 0
		if len(folders) == 0 {
			if len(p.local.Folders) > 0 {
				return layout.Dimensions{}
			}
			bottom := unit.Dp(21)
			if stateNext {
				bottom = 0
			}
			return p.inset(e, 0, bottom, kit.Text(e.Th.Theme, e.Th.T.Body, e.Th.R.Fg2, i18n.T("No folders yet. Add the one your music sits in.")))(gtx)
		}
		bottom := unit.Dp(0)
		if index+1 == folderRows && !stateNext {
			bottom = 21
		}
		return p.layoutFolder(gtx, e, folders[index], index == 0, index+1 == folderRows, bottom)
	}
	index -= folderRows
	if len(p.filteredCards) > 0 {
		if index == 0 {
			return p.inset(e, 0, 13, func(gtx layout.Context) layout.Dimensions {
				return widgets.RuledHead(gtx, e, i18n.T("Local playlists"), look.Count(e.Th, len(p.filteredCards)), nil)
			})(gtx)
		}
		index--
		inner := max(1, gtx.Constraints.Max.X-2*gtx.Dp(look.ContentInset(e.Th.Class)))
		rows := p.playlistsGrid.Rows(gtx, inner, len(p.filteredCards))
		if index < rows {
			return p.layoutGridElement(gtx, e, &p.playlistsGrid, p.filteredCards, index)
		}
		index -= rows
	}
	if len(p.filteredTracks) == 0 {
		if len(p.filteredCards) > 0 {
			return layout.Dimensions{}
		}
		if strings.TrimSpace(p.filter.Text()) != "" {
			return widgets.EmptyState(e, look.Icon.Folder, i18n.T("No local matches"), i18n.T("Clear the filter to see all files and playlists."))(gtx)
		}
		return widgets.EmptyState(e, look.Icon.Folder, i18n.T("No local music yet"), i18n.T("Add or rescan a folder that contains music."))(gtx)
	}
	return p.layoutTrackElement(gtx, e, p.filteredTracks, p.filteredIndices, "local", "Local files", &p.localTracks, index)
}

// layoutFolder is one watched folder as a setting row: hairlines between the rows (and
// closing the list), the path in mono, its song count in the small mono, padded, and the
// row's quiet actions, as the Hub lays its resource rows.
func (p *Page) layoutFolder(gtx layout.Context, e *env.Env, folder string, first, last bool, bottom unit.Dp) layout.Dimensions {
	actions := p.folders[folder]
	actions.rescan.Kind, actions.rescan.Icon, actions.rescan.Label, actions.rescan.Small = kit.PlaqueQuiet, look.Icon.Refresh, i18n.T("Rescan"), true
	actions.rescan.Busy = p.localLoading
	actions.remove.Kind, actions.remove.Icon, actions.remove.Label, actions.remove.Small = kit.PlaqueQuiet, look.Icon.Remove, i18n.T("Remove"), true
	actions.countLabel = folderSongs(e.Th, folderTrackCount(folder, p.local.Songs))
	return p.inset(e, 0, bottom, func(gtx layout.Context) layout.Dimensions {
		th := e.Th
		hair := max(1, gtx.Dp(1))
		dimensions := layout.Inset{Top: th.Sp.S2, Bottom: th.Sp.S2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Mono, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, folder)
				}),
				layout.Rigid(layout.Spacer{Width: th.Sp.S3}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return look.Caps(gtx, th, th.NumSm(), th.R.Fg3, 1.2, actions.countLabel)
				}),
				layout.Rigid(layout.Spacer{Width: th.Sp.S3}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return actions.rescan.Layout(gtx, th.Theme) }),
				layout.Rigid(layout.Spacer{Width: th.Sp.S1}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return actions.remove.Layout(gtx, th.Theme) }),
			)
		})
		width := dimensions.Size.X
		if first && th.Engraved() {
			paint.FillShape(gtx.Ops, th.R.Vein, clip.Rect(image.Rect(0, 0, width, hair)).Op())
		}
		if last && th.Engraved() {
			paint.FillShape(gtx.Ops, th.R.Vein, clip.Rect(image.Rect(0, dimensions.Size.Y-hair, width, dimensions.Size.Y)).Op())
		} else if !last {
			paint.FillShape(gtx.Ops, th.R.Line(), clip.Rect(image.Rect(0, dimensions.Size.Y-hair, width, dimensions.Size.Y)).Op())
		}
		return dimensions
	})(gtx)
}

// folderSongs is a folder's count for its row, "03 songs" in Lithic.
func folderSongs(th *look.Theme, n int) string {
	if n == 1 {
		return i18n.Tf("%s song", look.Count(th, n))
	}
	return i18n.Tf("%s songs", look.Count(th, n))
}

func (p *Page) visibleFolders() []string {
	if strings.TrimSpace(p.filter.Text()) == "" {
		return p.local.Folders
	}
	return p.filteredFolders
}

func (p *Page) rebuildFilter(query string) {
	p.filterKey = fmt.Sprintf("%d\x00%s", p.selected, strings.ToLower(strings.TrimSpace(query)))
	p.filteredCards = nil
	p.filteredTracks = nil
	p.filteredIndices = p.filteredIndices[:0]
	p.filteredFolders = p.filteredFolders[:0]
	lower := strings.ToLower(strings.TrimSpace(query))
	var cards []model.BrowseItem
	var tracks []model.Track
	switch p.selected {
	case 0:
		cards = p.visiblePlaylists(lower)
	case 1:
		tracks = p.liked
	case 2:
		cards = p.albums
	case 3:
		cards = p.artists
	default:
		tracks = p.local.Songs
		cards = p.local.Playlists
	}
	if p.selected == 4 && lower != "" {
		for _, folder := range p.local.Folders {
			if strings.Contains(strings.ToLower(folder), lower) {
				p.filteredFolders = append(p.filteredFolders, folder)
			}
		}
	}
	if lower == "" {
		p.filteredCards = cards
		p.filteredTracks = tracks
		p.filteredIndices = p.filteredIndices[:0]
		for index := range tracks {
			p.filteredIndices = append(p.filteredIndices, index)
		}
		return
	}
	for _, item := range cards {
		if strings.Contains(strings.ToLower(item.Title), lower) || strings.Contains(strings.ToLower(value(item.Subtitle)), lower) {
			p.filteredCards = append(p.filteredCards, item)
		}
	}
	for index, track := range tracks {
		if strings.Contains(strings.ToLower(track.Title), lower) || strings.Contains(strings.ToLower(track.Artists), lower) || strings.Contains(strings.ToLower(value(track.Album)), lower) {
			p.filteredTracks = append(p.filteredTracks, track)
			p.filteredIndices = append(p.filteredIndices, index)
		}
	}
}

func (p *Page) invalidateFilter() { p.filterKey = "\x00invalid" }

func folderTrackCount(folder string, tracks []model.Track) int {
	clean := filepath.Clean(folder)
	prefix := clean + string(filepath.Separator)
	count := 0
	for _, track := range tracks {
		path, ok := strings.CutPrefix(track.VideoID, "LOCAL:")
		if !ok {
			continue
		}
		path = filepath.Clean(path)
		if path == clean || strings.HasPrefix(path, prefix) {
			count++
		}
	}
	return count
}

func pluralSongs(n int) string {
	if n == 1 {
		return i18n.T("1 song")
	}
	return i18n.Tf("%d songs", n)
}

func isDevicePlaylist(id string) bool { return strings.HasPrefix(id, model.LocalPlaylistPrefix) }

func (p *Page) libraryNeedsSignIn(e *env.Env) bool {
	state := e.Store.Snapshot()
	switch p.provider {
	case model.ProviderSpotify:
		return !state.Spotify.SignedIn
	case model.ProviderYouTube:
		return !state.Auth.SignedIn
	case model.ProviderSubsonic:
		return !state.Subsonic.SignedIn
	default:
		return false
	}
}

func (p *Page) emptyTitle(e *env.Env) string {
	if p.libraryNeedsSignIn(e) {
		return i18n.T("Sign in to see your library")
	}
	if strings.TrimSpace(p.filter.Text()) != "" {
		return i18n.T("No matches")
	}
	if p.selected == 0 && p.folder != "" {
		return i18n.T("This folder is empty")
	}
	return i18n.T("Nothing saved yet")
}

func value(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}

func filterHint(tab string) string {
	switch tab {
	case "Playlists":
		return i18n.T("Filter playlists")
	case "Songs":
		return i18n.T("Filter songs")
	case "Albums":
		return i18n.T("Filter albums")
	case "Artists":
		return i18n.T("Filter artists")
	}
	return i18n.T("Filter local")
}
