// Package playlist implements the retained playlist detail page.
package playlist

import (
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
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

var sortLabels = []string{"Default", "Newest first", "Oldest first", "Title", "Artist", "Album"}
var playlistMoreItems = []kit.MenuItem{
	{Icon: look.Icon.More, Label: "Playlist actions"},
	{Icon: look.Icon.Download, Label: "Export to file"},
}
var playlistMoreEditableItems = []kit.MenuItem{
	{Icon: look.Icon.More, Label: "Playlist actions"},
	{Icon: look.Icon.Download, Label: "Export to file"},
	{Icon: look.Icon.Settings, Label: "Edit playlist"},
}

var sortValues = []model.PlaylistSort{model.PlaylistSortDefault, model.PlaylistSortNewest, model.PlaylistSortOldest, model.PlaylistSortTitle, model.PlaylistSortArtist, model.PlaylistSortAlbum}

// Page is a retained playlist detail surface.
type Page struct {
	route       env.Route
	hero        widgets.Hero
	heroActions widgets.HeroActions
	scroll      look.Scroller
	heroHeight  int
	table       widgets.TrackTable
	sortChoice  look.Choice
	play        kit.Plaque
	shuffle     kit.IconPlaque
	save        kit.IconPlaque
	download    kit.IconPlaque
	more        kit.IconPlaque
	retry       kit.Plaque
	moreRetry   kit.Plaque

	moreMenu     kit.Menu
	moreTag      int
	itemMenu     widgets.ItemMenu
	editDialog   widgets.EditPlaylistDialog
	exportDialog exportDialog

	page        model.PlaylistPage
	loaded      bool
	loading     bool
	loadingMore bool
	sortPending bool
	errText     string
	moreError   string
	request     uint64
	seenTokens  map[string]struct{}
	libraryRev  uint64
	meta        []kit.Span
	trackIDs    map[string]struct{}
	reveal      sheet.Reveal
	moreLine    pagesheet.More
	session     playlistSession
	lastFrame   time.Time
	reload      kit.Plaque
}

// revisitGap is how long the page goes undrawn before a frame counts as a new visit: a page
// whose last answer failed or came back empty asks the daemon again then, so an answer
// caught mid-launch (YouTube still adopting the session) does not stick.
const revisitGap = 2 * time.Second

// playlistSession is who the providers say is signed in when the page was asked for. A page
// asked for before the daemon adopted the browser's session (a route restored at launch)
// comes back empty, so the page asks again once the session it was read with changes.
type playlistSession struct {
	youtube, spotify, soundcloud, tidal bool
	subsonic                            bool
	channel                             string
}

func sessionOf(snapshot state.State) playlistSession {
	return playlistSession{
		youtube: snapshot.Auth.SignedIn, spotify: snapshot.Spotify.SignedIn,
		soundcloud: snapshot.SoundCloud.SignedIn, tidal: snapshot.Tidal.SignedIn,
		subsonic: snapshot.Subsonic.SignedIn,
		channel:  value(snapshot.Auth.ChannelID),
	}
}

// New constructs a playlist detail page for r.ID.
func New(r env.Route) env.Page {
	return &Page{route: r, seenTokens: make(map[string]struct{}), trackIDs: make(map[string]struct{})}
}

// unanswered reports a page with nothing to show from its last ask: an error, or an answer
// with no title, no songs, no cover and no continuation (what YouTube sends Liked music
// while the session is still being adopted).
func (p *Page) unanswered() bool {
	if p.errText != "" {
		return true
	}
	page := p.page
	return p.loaded && page.Title == nil && len(page.Items) == 0 && value(page.Continuation) == "" &&
		value(page.Thumbnail) == "" && value(page.Cover) == ""
}

// Title returns the loaded playlist title, the route's, or the liked songs' own name: the
// daemon sends no title for YouTube's Liked music, and a route restored at launch has none.
func (p *Page) Title() string {
	if title := value(p.page.Title); title != "" {
		return title
	}
	if p.route.Title != "" {
		return p.route.Title
	}
	if isLiked(p.route.ID) {
		return "Liked songs"
	}
	return "Playlist"
}

func isLiked(id string) bool {
	return id == "VLLM" || id == "spotify:playlist:liked" || id == "liked" || id == model.LocalLikedPlaylistID || id == model.SubsonicLikedPlaylistID
}

// Masthead leaves the part to the route (the frame reads "Playlist") and says how far the
// page is read.
func (p *Page) Masthead() (part, partGloss string, progress float32) {
	return "", "", p.scroll.Progress()
}

// Refresh reloads playlist metadata and tracks.
func (p *Page) Refresh(e *env.Env) {
	p.loaded = true
	p.loading = true
	p.errText = ""
	p.moreError = ""
	p.request++
	p.seenTokens = make(map[string]struct{})
	snapshot := e.Store.Snapshot()
	p.libraryRev = snapshot.LibraryRevision
	p.session = sessionOf(snapshot)
	req := p.request
	params := protocol.PlaylistParams{ID: p.route.ID}
	if selected := p.selectedSort(); selected != model.PlaylistSortDefault {
		params.Sort = &selected
	}
	act.Call[model.PlaylistPage](e, protocol.MethodGetPlaylist, params, func(page model.PlaylistPage, err error) {
		if req != p.request {
			return
		}
		p.loading = false
		if err != nil {
			p.errText = err.Error()
			return
		}
		p.page = page
		p.refreshDerived()
	})
}

// Layout renders one virtualised scroller containing the hero and table.
func (p *Page) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	stateSnapshot := e.Store.Snapshot()
	if !p.loaded {
		p.Refresh(e)
	} else if p.libraryRev != stateSnapshot.LibraryRevision {
		if stateSnapshot.ChangedLibraryID == "" || stateSnapshot.ChangedLibraryID == p.route.ID {
			if !p.loading {
				p.Refresh(e)
			}
		} else {
			p.libraryRev = stateSnapshot.LibraryRevision
		}
	} else if !p.loading && sessionOf(stateSnapshot) != p.session {
		p.Refresh(e)
	} else if !p.loading && (p.unanswered() || model.ProviderOf(p.route.ID) == model.ProviderLocal) && !p.lastFrame.IsZero() && gtx.Now.Sub(p.lastFrame) > revisitGap {
		p.Refresh(e)
	}
	p.lastFrame = gtx.Now
	p.handleActions(gtx, e)
	if selected, ok := p.sortChoice.Changed(); ok && !p.sortPending && selected >= 0 && selected < len(sortValues) {
		p.setSort(e, sortValues[selected])
	}
	if p.loading && p.page.Title == nil {
		return widgets.Loading(e, widgets.LoadingHero)(gtx)
	}
	if p.errText != "" && p.page.Title == nil {
		return widgets.Failed(e, p.errText, &p.retry)(gtx)
	}

	items := p.page.Items
	sortInHero := gtx.Constraints.Max.X >= gtx.Dp(800) || len(items) == 0
	if len(items) == 0 {
		viewport := gtx.Constraints.Max.Y
		dims := p.scroll.Layout(gtx, e.Th, 2, func(gtx layout.Context, index int) layout.Dimensions {
			return p.reveal.Group(gtx, e.Th, index, func(gtx layout.Context) layout.Dimensions {
				if index == 0 {
					dims := p.layoutHero(gtx, e, sortInHero)
					p.heroHeight = dims.Size.Y
					return dims
				}
				// Centred in the room under the hero, scrolling when there is none.
				gtx.Constraints.Min.Y = max(0, viewport-p.heroHeight)
				if model.ProviderOf(p.route.ID) == model.ProviderLocal {
					return widgets.EmptyState(e, look.Icon.Folder, i18n.T("No playable local tracks"), i18n.T("Check the paths in the playlist and rescan your music folders."))(gtx)
				}
				if p.unanswered() {
					// the daemon answered with nothing at all: say so and offer to ask again
					p.reload.Kind, p.reload.Icon, p.reload.Label = kit.PlaqueQuiet, look.Icon.Refresh, i18n.T("Reload")
					return widgets.EmptyState(e, look.Icon.Playlist, i18n.T("No songs came back"),
						i18n.T("The provider sent this playlist without its songs. Reload, or open it again later."), &p.reload)(gtx)
				}
				return widgets.EmptyState(e, look.Icon.Playlist, i18n.T("No tracks in this playlist"), i18n.T("Add a song and it will appear here."))(gtx)
			})
		})
		p.editDialog.Layout(gtx, e)
		p.exportDialog.Layout(gtx, e, p)
		return dims
	}

	opts := widgets.TrackTableOpts{
		Columns:      widgets.ColArt | widgets.ColAlbum,
		Context:      p.route.ID,
		SourceID:     p.route.ID,
		SourceName:   p.Title(),
		SourceItems:  p.page.Items,
		DisplayItems: items,
		Continuation: p.page.Continuation,
	}
	count := len(items) + 3
	dims := p.scroll.Layout(gtx, e.Th, count, func(gtx layout.Context, index int) layout.Dimensions {
		return p.reveal.Group(gtx, e.Th, index, func(gtx layout.Context) layout.Dimensions {
			switch {
			case index == 0:
				return p.layoutHero(gtx, e, sortInHero)
			case index == 1:
				return p.inset(e, 0, 0, func(gtx layout.Context) layout.Dimensions {
					return p.layoutTableHeader(gtx, e, opts, sortInHero)
				})(gtx)
			case index < len(items)+2:
				row := index - 2
				return p.inset(e, 0, 0, func(gtx layout.Context) layout.Dimensions { return p.table.Row(gtx, e, items, row, opts) })(gtx)
			default:
				return p.inset(e, 13, 34, p.layoutFooter(e))(gtx)
			}
		})
	})
	p.editDialog.Layout(gtx, e)
	p.exportDialog.Layout(gtx, e, p)
	return dims
}

func (p *Page) inset(e *env.Env, top, bottom unit.Dp, body layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		inset := look.ContentInset(e.Th.Class)
		return layout.Inset{Left: inset, Right: inset, Top: top, Bottom: bottom}.Layout(gtx, body)
	}
}

func (p *Page) layoutHero(gtx layout.Context, e *env.Env, sortInHero bool) layout.Dimensions {
	gtx.Constraints.Min.Y = 0
	return layout.Inset{Top: e.Th.Sp.S2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return p.layoutHeroField(gtx, e, sortInHero)
	})
}

func (p *Page) layoutHeroField(gtx layout.Context, e *env.Env, sortInHero bool) layout.Dimensions {
	return p.hero.Layout(gtx, e, widgets.HeroContent{
		Art:     p.cover(),
		Place:   sheet.Playlists,
		Collage: strings.HasPrefix(p.cover(), model.CollageThumbnailPrefix),
		Kind:    playlistKind(p.route.ID),
		Title:   i18n.Name(p.Title()),
		Meta:    p.meta,
		Acts:    p.layoutActs(e, sortInHero),
	})
}

// cover is the playlist's art: the daemon's custom or derived cover (a device or derived
// playlist's own songs), else the provider's thumbnail; "" draws the empty plate.
func (p *Page) cover() string {
	if cover := value(p.page.Cover); cover != "" {
		return cover
	}
	return value(p.page.Thumbnail)
}

func (p *Page) sortAvailable() bool {
	return p.page.SortMenu != nil && p.page.SortMenu.Editable && !isDevice(p.route.ID)
}

// sortWidth is the sort picker's width; the round styles pad their fields more.
func (p *Page) sortWidth(e *env.Env) unit.Dp {
	width := unit.Dp(168)
	if e.Th.Engraved() {
		width = 128
	}
	// translated sort names run longer than the English the width was drawn for
	if len(i18n.Table()) > 0 {
		width += 80
	}
	return width
}

func (p *Page) layoutTableHeader(gtx layout.Context, e *env.Env, opts widgets.TrackTableOpts, sortInHero bool) layout.Dimensions {
	if sortInHero || !p.sortAvailable() {
		return p.table.Header(gtx, e, opts)
	}
	headerGTX := gtx
	headerGTX.Constraints.Min.Y = max(headerGTX.Constraints.Min.Y, gtx.Dp(40))
	dims := p.table.Header(headerGTX, e, opts)
	width := min(gtx.Dp(p.sortWidth(e)), dims.Size.X)
	choiceGTX := gtx
	choiceGTX.Constraints.Min = image.Pt(width, 0)
	choiceGTX.Constraints.Max = image.Pt(width, dims.Size.Y)
	x := max(0, dims.Size.X-gtx.Dp(125)-width)
	offset := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
	if p.sortPending {
		choiceGTX = choiceGTX.Disabled()
	}
	p.sortChoice.Layout(choiceGTX, e.Th, e.Overlays, i18n.Words(sortLabels), sortIndex(p.selectedSort()))
	offset.Pop()
	return dims
}

func (p *Page) handleActions(gtx layout.Context, e *env.Env) {
	if p.retry.Clicked(gtx) || p.reload.Clicked(gtx) {
		p.Refresh(e)
	}
	if p.moreRetry.Clicked(gtx) {
		p.loadMore(e)
	}
	if p.play.Clicked(gtx) && len(p.page.Items) > 0 {
		if p.collectionPlaying(e) {
			act.Call[protocol.Null](e, protocol.MethodTogglePause, protocol.Null{}, func(_ protocol.Null, err error) {
				if err != nil {
					e.Toast(err.Error(), env.ToastError)
				}
			})
		} else {
			act.PlayCollection(e, p.page.Items, 0, p.route.ID, p.Title(), false, p.page.Continuation)
		}
	}
	if p.shuffle.Clicked(gtx) && len(p.page.Items) > 0 {
		act.PlayCollection(e, p.page.Items, 0, p.route.ID, p.Title(), true, p.page.Continuation)
	}
	if p.save.Clicked(gtx) {
		p.setSaved(e, !p.saved(e))
	}
	if p.download.Clicked(gtx) {
		p.confirmDownload(e)
	}
	if p.more.Clicked(gtx) && e.Overlays != nil {
		anchor := e.Overlays.AnchorOf(&p.more.Clickable, image.Pt(gtx.Dp(40), gtx.Dp(40)))
		e.Overlays.Open(&p.moreTag, anchor, look.Placement{Menu: true, Prefer: look.Below, Align: look.End}, p.layoutMore(e))
	}
}

func (p *Page) collectionPlaying(e *env.Env) bool {
	stateSnapshot := e.Store.Snapshot()
	return !stateSnapshot.Playback.Paused && stateSnapshot.Playback.Now != nil && stateSnapshot.Queue.SourceName != nil && *stateSnapshot.Queue.SourceName == p.Title()
}

func (p *Page) saved(e *env.Env) bool {
	for _, item := range e.Store.Snapshot().Personal.Saved {
		if item.ID == p.route.ID && strings.EqualFold(item.Kind, "playlist") {
			return true
		}
	}
	return false
}

// setSaved saves the playlist to or removes it from the library through the item menu's
// helpers, so a removal's Undo puts it back where it stood, silently, as the menu's does.
func (p *Page) setSaved(e *env.Env, save bool) {
	cover := p.cover()
	card := model.BrowseItem{Kind: "playlist", ID: p.route.ID, Title: p.Title(), Subtitle: p.page.Subtitle}
	if cover != "" {
		card.Thumbnail = &cover
	}
	for _, item := range e.Store.Snapshot().Personal.Saved {
		if item.ID == card.ID && strings.EqualFold(item.Kind, card.Kind) {
			card = item
			break
		}
	}
	if save {
		if widgets.SetPersonalSaved(e, card, true) < 0 && e.Toast != nil {
			e.Toast(i18n.T("Saved to library"), env.ToastSuccess)
		}
		return
	}
	if at := widgets.SetPersonalSaved(e, card, false); at >= 0 {
		pagesheet.OfferUndo(e, widgets.LibraryRemoved(card), func() { widgets.RestorePersonalSaved(e, card, at) })
	}
}

func (p *Page) layoutActs(e *env.Env, sortInHero bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		playing := p.collectionPlaying(e)
		p.play.Kind, p.play.Icon, p.play.Label = kit.PlaqueGold, look.Icon.Play, i18n.T("Play")
		if playing {
			p.play.Icon, p.play.Label = look.Icon.Pause, i18n.T("Pause")
		}
		p.shuffle.Kind, p.shuffle.Icon, p.shuffle.Description = kit.PlaqueQuiet, look.Icon.Shuffle, i18n.T("Shuffle playlist")
		p.save.Kind, p.save.Icon, p.save.Description = kit.PlaqueQuiet, look.Icon.HeartOutline, i18n.T("Save playlist")
		if p.saved(e) {
			p.save.Icon, p.save.Description = look.Icon.Heart, i18n.T("Remove playlist from library")
		}
		p.download.Kind, p.download.Icon, p.download.Description = kit.PlaqueQuiet, look.Icon.Download, i18n.T("Download playlist")
		active, progress, current, complete := playlistDownload(e, p.Title(), p.trackIDs, len(p.page.Items))
		if active && e.Th.Engraved() {
			p.download.Notch = e.Th.R.Lapis
		} else {
			p.download.Notch = color.NRGBA{}
		}
		if active {
			p.download.Description = i18n.Tf("Downloading %d of %d", current, len(p.page.Items))
		} else if complete {
			p.download.Icon, p.download.Description = look.Icon.DownloadDone, i18n.T("Saved")
		}
		p.more.Kind, p.more.Icon, p.more.Description = kit.PlaqueQuiet, look.Icon.More, i18n.T("More playlist actions")
		play := func(gtx layout.Context) layout.Dimensions {
			if len(p.page.Items) == 0 {
				gtx = gtx.Disabled()
			}
			return p.play.Layout(gtx, e.Th.Theme)
		}
		shuffle := func(gtx layout.Context) layout.Dimensions { return p.shuffle.Layout(gtx, e.Th.Theme) }
		save := func(gtx layout.Context) layout.Dimensions { return p.save.Layout(gtx, e.Th.Theme) }
		download := func(gtx layout.Context) layout.Dimensions { return p.layoutDownload(gtx, e, active, progress) }
		more := func(gtx layout.Context) layout.Dimensions { return p.more.Layout(gtx, e.Th.Theme) }
		var actions [6]layout.Widget
		actions[0], actions[2], actions[3], actions[4], actions[5] = play, shuffle, save, download, more
		if p.sortAvailable() && sortInHero {
			actions[1] = func(gtx layout.Context) layout.Dimensions {
				if p.sortPending {
					gtx = gtx.Disabled()
				}
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(p.sortWidth(e)))
				return p.sortChoice.Layout(gtx, e.Th, e.Overlays, i18n.Words(sortLabels), sortIndex(p.selectedSort()))
			}
		}
		return p.heroActions.Layout(gtx, actions[:])
	}
}

func (p *Page) layoutDownload(gtx layout.Context, e *env.Env, active bool, progress int) layout.Dimensions {
	dims := p.download.Layout(gtx, e.Th.Theme)
	if !active {
		return dims
	}
	if !e.Th.Engraved() {
		widgets.ProgressRing(gtx, e.Th, dims.Size, float32(progress)/100)
		return dims
	}
	height := max(1, gtx.Dp(2))
	cut := gtx.Dp(e.Th.Cut.Small)
	width := max(1, dims.Size.X-cut*2)
	progressGTX := gtx
	progressGTX.Constraints = layout.Exact(image.Pt(width, height))
	offset := op.Offset(image.Pt(cut, dims.Size.Y-height)).Push(gtx.Ops)
	kit.BladeProgress{Fraction: float64(progress) / 100}.Layout(progressGTX, e.Th.Theme)
	offset.Pop()
	return dims
}

func (p *Page) layoutMore(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		editable := playlistEditable(p.route.ID, p.page.Owned)
		items := playlistMoreItems
		if editable {
			items = playlistMoreEditableItems
		}
		items = slices.Clone(items)
		for i := range items {
			items[i].Label = i18n.Word(items[i].Label)
		}
		dims := p.moreMenu.Layout(gtx, e.Th.Theme, items)
		if index, ok := p.moreMenu.Clicked(gtx); ok {
			e.Overlays.Close(&p.moreTag)
			switch index {
			case 0:
				target := env.MenuTarget{Playlist: &p.page, Context: p.route.ID}
				p.itemMenu.OpenAt(e, target, e.Overlays.Press())
			case 1:
				p.exportDialog.Open(p.Title())
			case 2:
				if editable {
					p.editDialog.Page, p.editDialog.Open = &p.page, true
				}
			}
			gtx.Execute(op.InvalidateCmd{})
		}
		return dims
	}
}

func (p *Page) setSort(e *env.Env, value model.PlaylistSort) {
	p.sortPending = true
	act.Call[protocol.Null](e, protocol.MethodSetPlaylistSort, protocol.SetPlaylistSortParams{PlaylistID: p.route.ID, Sort: value}, func(_ protocol.Null, err error) {
		p.sortPending = false
		if err != nil {
			e.Toast(err.Error(), env.ToastError)
			return
		}
		if p.page.SortMenu == nil {
			p.page.SortMenu = &model.PlaylistSortMenu{Editable: true}
		}
		p.page.SortMenu.Selected = &value
		p.Refresh(e)
	})
}

func (p *Page) selectedSort() model.PlaylistSort {
	if p.page.SortMenu == nil || p.page.SortMenu.Selected == nil {
		return model.PlaylistSortDefault
	}
	return *p.page.SortMenu.Selected
}

func sortIndex(value model.PlaylistSort) int {
	for index, candidate := range sortValues {
		if candidate == value {
			return index
		}
	}
	return 0
}

func (p *Page) loadMore(e *env.Env) {
	if p.loadingMore || p.page.Continuation == nil || *p.page.Continuation == "" {
		return
	}
	token := *p.page.Continuation
	if _, repeated := p.seenTokens[token]; repeated {
		p.moreError = i18n.T("Pagination repeated.")
		return
	}
	p.seenTokens[token] = struct{}{}
	p.loadingMore = true
	p.moreError = ""
	act.Call[model.PlaylistTracksPage](e, protocol.MethodGetPlaylistMore, protocol.TokenParams{Token: token}, func(more model.PlaylistTracksPage, err error) {
		p.loadingMore = false
		if err != nil {
			delete(p.seenTokens, token)
			p.moreError = err.Error()
			e.Toast(i18n.T("Could not load more"), env.ToastError)
			return
		}
		p.page.Items = append(p.page.Items, more.Items...)
		p.page.Continuation = more.Continuation
		p.refreshDerived()
	})
}

func (p *Page) layoutFooter(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if p.moreError != "" {
			p.moreRetry.Kind, p.moreRetry.Icon, p.moreRetry.Label, p.moreRetry.Small = kit.PlaqueQuiet, look.Icon.Refresh, i18n.T("Retry"), true
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, kit.Text(e.Th.Theme, e.Th.T.Detail, e.Th.R.Jasper, i18n.Tf("The rest of the playlist did not load. %s", p.moreError))),
				layout.Rigid(layout.Spacer{Width: e.Th.Sp.S3}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.moreRetry.Layout(gtx, e.Th.Theme) }),
			)
		}
		pending := p.page.Continuation != nil && *p.page.Continuation != ""
		if pending && !p.loadingMore {
			p.loadMore(e)
		}
		if !p.loadingMore && !pending {
			return layout.Dimensions{}
		}
		return p.moreLine.Layout(gtx, e.Th, true, i18n.T("Loading the rest of the playlist"))
	}
}

func (p *Page) refreshDerived() {
	p.meta = playlistMeta(p.page)
	clear(p.trackIDs)
	for _, track := range p.page.Items {
		p.trackIDs[track.VideoID] = struct{}{}
	}
}

func playlistMeta(page model.PlaylistPage) []kit.Span {
	meta := make([]kit.Span, 0, 7)
	appendMeta := func(text string, mono bool) {
		if strings.TrimSpace(text) == "" {
			return
		}
		if len(meta) > 0 {
			meta = append(meta, kit.Span{Text: " · "})
		}
		meta = append(meta, kit.Span{Text: text, Mono: mono})
	}
	appendMeta(playlistByline(value(page.Subtitle)), false)
	appendMeta(playlistTrackCount(page), true)
	appendMeta(collectionDuration(totalDuration(page.Items)), true)
	return meta
}

// playlistTrackCount is "N tracks", or "N of M tracks" while the rest still loads.
func playlistTrackCount(page model.PlaylistPage) string {
	loaded := len(page.Items)
	if page.Total != nil && *page.Total > loaded {
		return i18n.Tf("%d of %d tracks", loaded, *page.Total)
	}
	if page.Total != nil && *page.Total > 0 {
		return trackCount(*page.Total)
	}
	return trackCount(loaded)
}
func playlistByline(subtitle string) string {
	parts := strings.Split(subtitle, "·")
	kept := parts[:0]
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" && !playlistFact(part) {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " · ")
}

func playlistFact(part string) bool {
	lower := strings.ToLower(part)
	hasDigit := strings.IndexFunc(lower, func(r rune) bool { return r >= '0' && r <= '9' }) >= 0
	if !hasDigit {
		return false
	}
	return strings.Contains(lower, "song") ||
		strings.Contains(lower, "track") ||
		strings.Contains(lower, " min") ||
		strings.Contains(lower, "minute") ||
		strings.Contains(lower, " hr") ||
		strings.Contains(lower, "hour")
}

func playlistKind(id string) string {
	if isLiked(id) {
		return i18n.T("Your library")
	}
	switch id {
	case model.OnRepeatPlaylistID, model.RecentlyPlayedPlaylistID, model.RediscoverPlaylistID:
		return i18n.T("Smart playlist")
	}
	if isDevice(id) || model.ProviderOf(id) == model.ProviderLocal {
		return i18n.T("Local playlist")
	}
	return i18n.T("Playlist")
}

func playlistEditable(id string, owned bool) bool {
	switch id {
	case "VLLM", "spotify:playlist:liked", "liked", model.LocalLikedPlaylistID, model.SubsonicLikedPlaylistID,
		model.OnRepeatPlaylistID, model.RecentlyPlayedPlaylistID, model.RediscoverPlaylistID:
		return false
	default:
		return owned || isDevice(id)
	}
}

func collectionDuration(seconds int) string {
	if seconds <= 0 {
		return ""
	}
	minutes := (seconds + 30) / 60
	if minutes < 60 {
		return i18n.Tf("%d min", minutes)
	}
	hours := minutes / 60
	minutes %= 60
	if minutes == 0 {
		return i18n.Tf("%d hr", hours)
	}
	return i18n.Tf("%d hr %d min", hours, minutes)
}

func totalDuration(items []model.Track) int {
	total := 0
	for _, item := range items {
		if item.Duration == nil {
			continue
		}
		seconds := 0
		valid := true
		for _, part := range strings.Split(*item.Duration, ":") {
			n, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil {
				valid = false
				break
			}
			seconds = seconds*60 + n
		}
		if valid {
			total += seconds
		}
	}
	return total
}

func playlistDownload(e *env.Env, title string, ids map[string]struct{}, itemCount int) (active bool, progress, current int, complete bool) {
	matched, completed, totalProgress := 0, 0, 0
	for _, job := range e.Store.Snapshot().Downloads.Jobs {
		_, trackMatch := ids[job.VideoID]
		collectionMatch := job.Collection != nil && *job.Collection == title
		if !trackMatch && !collectionMatch {
			continue
		}
		switch job.Status {
		case model.DownloadStatusQueued:
			active = true
			matched++
		case model.DownloadStatusDownloading:
			active = true
			matched++
			current++
			totalProgress += min(max(job.Progress, 0), 100)
		case model.DownloadStatusCompleted:
			matched++
			completed++
			current++
			totalProgress += 100
		}
	}
	if itemCount > 0 {
		progress = totalProgress / itemCount
		current = min(current, itemCount)
	} else if matched > 0 {
		progress = totalProgress / matched
	}
	complete = itemCount > 0 && completed >= itemCount
	return active, progress, current, complete
}

func isDevice(id string) bool { return strings.HasPrefix(id, model.LocalPlaylistPrefix) }

func value(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}
