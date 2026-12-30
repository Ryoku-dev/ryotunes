package search

import (
	"strings"

	"gioui.org/layout"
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

var searchTabs = []struct {
	label string
	kind  model.SearchKind
}{
	{"All", model.SearchKindAll},
	{"Songs", model.SearchKindSongs},
	{"Albums", model.SearchKindAlbums},
	{"Artists", model.SearchKindArtists},
	{"Playlists", model.SearchKindPlaylists},
}

type mixedState struct {
	result  model.SearchAll
	loaded  bool
	loading bool
	error   string
	request uint64
}

type trackState struct {
	items        []model.Track
	continuation *string
	loaded       bool
	loading      bool
	paging       bool
	error        string
	request      uint64
}

type cardState struct {
	items        []model.BrowseItem
	continuation *string
	loaded       bool
	loading      bool
	paging       bool
	error        string
	request      uint64
	grid         widgets.Grid
}

// countState is a search's totals, for a source that counts them separately
// from its results.
type countState struct {
	totals  model.SearchCounts
	asked   bool
	loading bool
	loaded  bool
	request uint64
}

type page struct {
	counts         countState
	query          string
	scroll         look.Scroller
	header         widgets.Header
	provider       model.Provider
	spotifyBlocked bool
	subsonic       string // whose library the Subsonic results are
	selected       int
	filters        look.ChipRow
	retry          kit.Plaque
	topPlay        kit.Plaque
	topArt         look.ArtView
	topTable       widgets.TrackTable
	tracksTable    widgets.TrackTable
	shelves        map[string]*widgets.Shelf
	mixed          mixedState
	tracks         trackState
	cards          [3]cardState
	reveal         sheet.Reveal
	strip          pagesheet.Strip
	more           pagesheet.More
	labels         []string
}

// New returns a retained Search page for the route query.
func New(r env.Route) env.Page {
	return &page{
		query:   strings.Join(strings.Fields(r.Query), " "),
		shelves: make(map[string]*widgets.Shelf),
	}
}

func (p *page) Title() string { return i18n.T("Search") }

// Masthead names the filter shown on the frame's masthead and says how far the results are
// read.
func (p *page) Masthead() (part, partGloss string, progress float32) {
	if p.selected > 0 {
		part = searchTabs[p.selected].label
	}
	return part, "", p.scroll.Progress()
}

// layoutHeader is the results' page head: the query as the title, the provider as the lead
// and the count of what was found as the spec strip.
func (p *page) layoutHeader(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.header.Place = sheet.Search
	p.header.Part = ""
	if p.selected > 0 {
		p.header.Part = searchTabs[p.selected].label
	}
	counts := p.resultCounts()
	ready := p.query != "" && len(counts) > p.selected
	if ready {
		p.strip.Set(0, i18n.T("Results"), counts[p.selected], false)
	}
	p.header.Specs = p.strip.Specs(e.Th, ready)
	lead := ""
	if p.query != "" {
		lead = i18n.Tf("From %s.", look.ProviderName(p.provider))
	}
	return p.header.Layout(gtx, e, searchTitle(p.query), lead, nil)
}

func (p *page) Refresh(e *env.Env) {
	p.invalidateResults()
	snapshot := e.Store.Snapshot()
	if snapshot.Provider != model.ProviderSpotify || snapshot.Spotify.SignedIn {
		p.loadSelected(e)
	}
}

func (p *page) invalidateResults() {
	p.mixed.request++
	p.mixed = mixedState{request: p.mixed.request}
	p.tracks.request++
	p.tracks = trackState{request: p.tracks.request}
	p.counts = countState{request: p.counts.request + 1}
	for index := range p.cards {
		p.cards[index].request++
		request, grid := p.cards[index].request, p.cards[index].grid
		p.cards[index] = cardState{request: request, grid: grid}
	}
}

func (p *page) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	snapshot := e.Store.Snapshot()
	if p.provider != snapshot.Provider {
		p.provider = snapshot.Provider
		p.invalidateResults()
	}
	// another server's or user's results cannot be played
	account := ""
	if server, name := snapshot.Subsonic.Server, snapshot.Subsonic.Name; snapshot.Provider == model.ProviderSubsonic && server != nil {
		account = *server
		if name != nil {
			account += " " + *name
		}
	}
	if p.subsonic != account {
		p.subsonic = account
		p.invalidateResults()
	}
	blocked := snapshot.Provider == model.ProviderSpotify && !snapshot.Spotify.SignedIn
	if p.spotifyBlocked != blocked {
		p.spotifyBlocked = blocked
		p.invalidateResults()
	}
	p.handleControls(gtx, e, blocked)
	if !blocked && p.query != "" && !p.selectedSettled() && !p.selectedLoading() {
		p.loadSelected(e)
	}
	if !blocked {
		p.loadCounts(e)
	}
	inset := look.ContentInset(e.Th.Class)
	width := int(gtx.Metric.PxToDp(gtx.Constraints.Max.X - 2*gtx.Dp(inset)))
	children := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions { return p.layoutHeader(gtx, e) },
		p.filtersLayout(e),
	}
	stateIndex := -1
	if blocked {
		stateIndex = len(children)
		children = append(children, widgets.EmptyState(e, look.Icon.Person, i18n.T("Sign in to Spotify"), i18n.T("Sign in from Settings to search Spotify.")))
	} else {
		content, isState := p.contentWidgets(e, max(1, width))
		if isState {
			stateIndex = len(children)
		}
		children = append(children, content...)
	}
	return p.scroll.Layout(gtx, e.Th, len(children), func(gtx layout.Context, index int) layout.Dimensions {
		if index >= len(children)-2 {
			p.loadSelectedMore(e)
		}
		return p.reveal.Group(gtx, e.Th, index, func(gtx layout.Context) layout.Dimensions {
			if index == stateIndex {
				return children[index](gtx)
			}
			bottom := unit.Dp(34)
			if index == len(children)-1 {
				bottom = 21
			} else if index+1 == stateIndex {
				bottom = 0
			}
			if index == 0 {
				return layout.Inset{Top: e.Th.Sp.S2, Bottom: bottom}.Layout(gtx, children[index])
			}
			return layout.Inset{Right: inset, Bottom: bottom, Left: inset}.Layout(gtx, children[index])
		})
	})
}

func (p *page) handleControls(gtx layout.Context, e *env.Env, blocked bool) {
	if selected, changed := p.filters.Changed(); changed && selected >= 0 && selected < len(searchTabs) {
		p.selected = selected
		p.scroll.ScrollTo(0)
		if !blocked {
			p.loadSelected(e)
		}
	}
	if p.retry.Clicked(gtx) && !blocked {
		p.Refresh(e)
	}
	if p.topPlay.Clicked(gtx) && len(p.mixed.result.Top) != 0 {
		p.activateTop(e, p.mixed.result.Top[0])
	}
}

func (p *page) activateTop(e *env.Env, item model.BrowseItem) {
	switch strings.ToLower(item.Kind) {
	case "album", "single", "ep":
		act.Call[model.AlbumPage](e, protocol.MethodGetAlbum, protocol.IDParams{ID: item.ID}, func(result model.AlbumPage, err error) {
			if err != nil {
				e.Toast(err.Error(), env.ToastError)
				return
			}
			act.PlayCollection(e, result.Items, 0, item.ID, item.Title, false, result.Continuation)
		})
	case "playlist", "mix":
		act.Call[model.PlaylistPage](e, protocol.MethodGetPlaylist, protocol.PlaylistParams{ID: item.ID}, func(result model.PlaylistPage, err error) {
			if err != nil {
				e.Toast(err.Error(), env.ToastError)
				return
			}
			act.PlayCollection(e, result.Items, 0, item.ID, item.Title, false, result.Continuation)
		})
	default:
		act.OpenCard(e, item)
	}
}

func (p *page) filtersLayout(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if p.labels == nil {
			p.labels = make([]string, len(searchTabs))
			for index := range searchTabs {
				p.labels[index] = i18n.Word(searchTabs[index].label)
			}
		}
		p.filters.Labels = p.labels
		p.filters.Counts = p.resultCounts()
		p.filters.Selected = p.selected
		return p.filters.Layout(gtx, e.Th)
	}
}

func (p *page) resultCounts() []int {
	// no numbers while counting: a page's length would read as the total
	if !p.mixed.loaded || p.counts.loading {
		return nil
	}
	result := p.mixed.result
	counts := []int{mixedCount(result), countSongs(result.Songs), len(result.Albums), len(result.Artists), len(result.Playlists)}
	if p.tracks.loaded {
		counts[1] = len(p.tracks.items)
	}
	for index := range p.cards {
		if p.cards[index].loaded {
			counts[index+2] = len(p.cards[index].items)
		}
	}
	if p.counts.loaded {
		counts[1], counts[2], counts[3] = p.counts.totals.Songs, p.counts.totals.Albums, p.counts.totals.Artists
	}
	return counts
}

// selectedSettled reports a tab that has its answer. A failure is one: only
// Retry or a new search asks again, never the next frame.
func (p *page) selectedSettled() bool {
	switch p.selected {
	case 0:
		return p.mixed.loaded || p.mixed.error != ""
	case 1:
		return p.tracks.loaded || p.tracks.error != ""
	default:
		return p.cards[p.selected-2].loaded || p.cards[p.selected-2].error != ""
	}
}

func (p *page) selectedLoading() bool {
	switch p.selected {
	case 0:
		return p.mixed.loading
	case 1:
		return p.tracks.loading
	default:
		return p.cards[p.selected-2].loading
	}
}

func (p *page) loadSelectedMore(e *env.Env) {
	switch p.selected {
	case 1:
		p.loadTracksMore(e)
	case 2, 3, 4:
		p.loadCardsMore(e, p.selected-2)
	}
}

func searchTitle(query string) string {
	if query == "" {
		return i18n.T("Search results")
	}
	return i18n.Tf("Results for “%s”", query)
}
