package subsonic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/netx"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

const (
	searchPage  = 20
	libraryPage = 500
	libraryMax  = 200_000
)

// Options configures a Subsonic provider.
type Options struct {
	KV        baseprovider.KV
	Bus       bus.Sink
	Log       *slog.Logger
	Transport http.RoundTripper
	UserAgent string
	// Settings reads the Allow HTTP, alternative address and transcoding
	// settings.
	Settings func() model.Settings
	// Moved rewrites saved cover addresses when the media port changes.
	Moved func(from, to string) error
	// ForgetAlternative drops the second address and its transcoding settings.
	// They belong to one server: the next one's sign-in must not be sent there.
	ForgetAlternative func()
	// CacheDir holds the next songs while they play: the system's temporary
	// directory is often memory. Empty means that directory.
	CacheDir string
}

// Provider browses and plays one account on a Subsonic-compatible server.
type Provider struct {
	stallWait time.Duration
	kv        baseprovider.KV
	bus       bus.Sink
	log       *slog.Logger
	http      *http.Client // API calls
	media     *http.Client // audio and covers, which may take as long as a song
	userAgent string
	settings  func() model.Settings

	routeMu sync.Mutex
	route   route

	mu   sync.RWMutex
	auth *session
	// extensions is what extServer last said it supports.
	extensions map[string]bool
	extServer  string
	// counts keeps recent search totals; stopCount ends the one in progress.
	counts    map[string]countEntry
	stopCount context.CancelFunc

	// probeMu guards probed, what the server does with each format asked of it.
	probeMu sync.Mutex
	probed  map[string]bool

	// editMu keeps one removal's read and write together.
	editMu sync.Mutex
	// failedID is the last song whose audio the server would not send.
	failedID string
	failedAt time.Time

	// kept holds the next song, oldest first.
	keptMu sync.Mutex
	kept   []*kept
	// lapsed is the song last failed to be held, and when.
	lapsed   string
	lapsedAt time.Time

	forgetAlternative func()
	cacheDir          string

	// likedLock guards lastLiked and lets only one caller read the liked list.
	// It is a channel so that a caller who gave up can stop waiting.
	likedLock   chan struct{}
	lastLiked   *likedRead
	likedFailed *likedFailure
	likedGen    atomic.Uint64

	// shelfMu guards shelf and lets only one caller walk the library.
	shelfMu sync.Mutex
	shelf   shelves

	server *http.Server
	secret string
	covers chan struct{}
	base   string
}

// New restores the stored session and starts serving media on this computer.
func New(o Options) (*Provider, error) {
	if o.KV == nil {
		o.KV = baseprovider.MapKV{}
	}
	if o.Bus == nil {
		o.Bus = bus.Discard
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Transport == nil {
		o.Transport = netx.Transport()
	}
	if o.ForgetAlternative == nil {
		o.ForgetAlternative = func() {}
	}
	if o.UserAgent == "" {
		o.UserAgent = "Ryotunes"
	}
	if o.Settings == nil {
		o.Settings = func() model.Settings { return model.Settings{} }
	}
	// A redirect could carry the token to another host, so none is followed.
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	p := &Provider{
		kv: o.KV, bus: o.Bus, log: o.Log, userAgent: o.UserAgent, settings: o.Settings,
		stallWait: defaultStallWait, forgetAlternative: o.ForgetAlternative, cacheDir: o.CacheDir,
		likedLock: make(chan struct{}, 1),
		http:      &http.Client{Transport: o.Transport, Timeout: 30 * time.Second, CheckRedirect: noRedirect},
		media:     &http.Client{Transport: o.Transport, CheckRedirect: noRedirect},
	}
	if raw, ok := o.KV.Get(authKey); ok && raw != "" {
		var stored session
		if err := json.Unmarshal([]byte(raw), &stored); err != nil {
			o.Log.Warn("subsonic: the stored session could not be read", "error", err)
		} else if server, err := serverURL(stored.Server, true); err == nil && stored.User != "" && stored.Token != "" {
			stored.Server = server
			p.auth = &stored
		}
	}
	if err := p.serve(o.Moved); err != nil {
		return nil, err
	}
	return p, nil
}

// ID returns the Subsonic provider identifier.
func (p *Provider) ID() model.Provider { return model.ProviderSubsonic }

// Capabilities reports what this provider supports.
func (p *Provider) Capabilities() baseprovider.Capabilities {
	return baseprovider.Capabilities{Home: true, Search: true, Library: true, Playlists: true, Editing: true, Rate: true, Radio: true, Downloads: true, Account: true}
}

func (p *Provider) albumList(ctx context.Context, kind string, size, offset int) ([]album, error) {
	out, err := p.api(ctx, "getAlbumList2", url.Values{"type": {kind}, "size": {strconv.Itoa(size)}, "offset": {strconv.Itoa(offset)}})
	return out.AlbumList2.Album, err
}

func (p *Provider) playlists(ctx context.Context) ([]playlist, error) {
	out, err := p.api(ctx, "getPlaylists", nil)
	return out.Playlists.Playlist, err
}

func emptyFeed() model.Feed {
	return model.Feed{Chips: []model.FeedChip{}, Sections: []model.Shelf{}}
}

// Home returns album shelves and the account's playlists.
func (p *Provider) Home(ctx context.Context, _ string) (model.Feed, error) {
	feed := emptyFeed()
	if !p.Status().SignedIn {
		return feed, nil
	}
	for _, shelf := range []struct{ title, kind string }{
		{"Recently added", "newest"}, {"Most played", "frequent"}, {"Random albums", "random"},
	} {
		albums, err := p.albumList(ctx, shelf.kind, 20, 0)
		if err != nil {
			return model.Feed{}, err
		}
		if len(albums) != 0 {
			feed.Sections = append(feed.Sections, model.Shelf{Title: shelf.title, Items: cards(albums, p.albumCard)})
		}
	}
	lists, err := p.playlists(ctx)
	if err != nil {
		return model.Feed{}, err
	}
	if len(lists) != 0 {
		feed.Sections = append(feed.Sections, model.Shelf{Title: "Your playlists", Items: cards(lists, p.playlistCard)})
	}
	return feed, nil
}

// HomeMore returns nothing: Home arrives whole.
func (p *Provider) HomeMore(context.Context, string) (model.Feed, error) { return emptyFeed(), nil }

type pageToken struct {
	Query  string `json:"q"`
	Offset int    `json:"o"`
	Kind   string `json:"k,omitempty"`
}

var errContinuation = errors.New("invalid Subsonic continuation")

func (t pageToken) encode() *string {
	raw, _ := json.Marshal(t) // strings and an int always marshal
	return text(base64.RawURLEncoding.EncodeToString(raw))
}

func decodeToken(token string) (pageToken, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	var t pageToken
	if err != nil || json.Unmarshal(raw, &t) != nil || t.Offset < 0 {
		return pageToken{}, errContinuation
	}
	return t, nil
}

// Search searches songs.
func (p *Provider) Search(ctx context.Context, q string, kind model.SearchKind) (model.SearchPage, error) {
	if kind != model.SearchKindAll && kind != model.SearchKindSongs {
		return model.SearchPage{Items: []model.Track{}}, nil
	}
	return p.searchSongs(ctx, q, 0)
}

// SearchMore continues a song search.
func (p *Provider) SearchMore(ctx context.Context, token string) (model.SearchPage, error) {
	t, err := decodeToken(token)
	if err != nil {
		return model.SearchPage{}, err
	}
	return p.searchSongs(ctx, t.Query, t.Offset)
}

func (p *Provider) search(ctx context.Context, q string, songOffset int) (response, error) {
	return p.api(ctx, "search3", url.Values{
		"query": {q}, "songCount": {strconv.Itoa(searchPage)}, "songOffset": {strconv.Itoa(songOffset)},
		"albumCount": {strconv.Itoa(searchPage)}, "artistCount": {strconv.Itoa(searchPage)},
	})
}

func (p *Provider) searchSongs(ctx context.Context, q string, offset int) (model.SearchPage, error) {
	out, err := p.search(ctx, q, offset)
	if err != nil {
		return model.SearchPage{}, err
	}
	page := model.SearchPage{Items: p.tracks(out.SearchResult3.Song)}
	if len(page.Items) == searchPage {
		page.Continuation = pageToken{Query: q, Offset: offset + len(page.Items)}.encode()
	}
	return page, nil
}

// matchingPlaylists filters by name, which the API's search does not cover.
func (p *Provider) matchingPlaylists(ctx context.Context, q string) ([]playlist, error) {
	lists, err := p.playlists(ctx)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(q))
	out := lists[:0]
	for _, list := range lists {
		if strings.Contains(strings.ToLower(list.Name), needle) {
			out = append(out, list)
		}
	}
	return out, nil
}

// topMatches picks what leads the results: the artist and the album named what
// was typed, or else starting with it. The API ranks nothing across kinds, and
// without this a list of songs hides both.
func topMatches(q string, kinds ...[]model.BrowseItem) []model.BrowseItem {
	needle := strings.ToLower(strings.TrimSpace(q))
	top := []model.BrowseItem{}
	if needle == "" {
		return top
	}
	for _, items := range kinds {
		best := -1
		for i, item := range items {
			title := strings.ToLower(item.Title)
			if title == needle {
				best = i
				break
			}
			if best < 0 && strings.HasPrefix(title, needle) {
				best = i
			}
		}
		if best >= 0 {
			top = append(top, items[best])
		}
	}
	return top
}

// SearchAll searches every kind.
func (p *Provider) SearchAll(ctx context.Context, q string) (model.SearchAll, error) {
	out, err := p.search(ctx, q, 0)
	if err != nil {
		return model.SearchAll{}, err
	}
	lists, err := p.matchingPlaylists(ctx, q)
	if err != nil {
		return model.SearchAll{}, err
	}
	found := out.SearchResult3
	return model.SearchAll{
		Top: topMatches(q, cards(found.Artist, p.artistCard), cards(found.Album, p.albumCard)), Songs: cards(found.Song, p.songCard), Albums: cards(found.Album, p.albumCard),
		Artists: cards(found.Artist, p.artistCard), Playlists: cards(lists, p.playlistCard),
	}, nil
}

// SearchAllMore returns nothing: mixed search is one page.
func (p *Provider) SearchAllMore(context.Context, string) (model.SearchAll, error) {
	empty := []model.BrowseItem{}
	return model.SearchAll{Top: empty, Songs: empty, Albums: empty, Artists: empty, Playlists: empty}, nil
}

// SearchCards searches one card category. Albums and artists come a page at a
// time.
func (p *Provider) SearchCards(ctx context.Context, q string, category string) (model.CardsPage, error) {
	if category == "albums" || category == "artists" {
		return p.searchCards(ctx, pageToken{Query: q, Kind: category})
	}
	all, err := p.SearchAll(ctx, q)
	if err != nil {
		return model.CardsPage{}, err
	}
	items := map[string][]model.BrowseItem{"songs": all.Songs, "playlists": all.Playlists}[category]
	if items == nil {
		items = []model.BrowseItem{}
	}
	return model.CardsPage{Items: items}, nil
}

// SearchCardsMore continues an album or artist search.
func (p *Provider) SearchCardsMore(ctx context.Context, token string) (model.CardsPage, error) {
	t, err := decodeToken(token)
	if err != nil || t.Kind != "albums" && t.Kind != "artists" {
		return model.CardsPage{}, errContinuation
	}
	return p.searchCards(ctx, t)
}

func (p *Provider) searchCards(ctx context.Context, t pageToken) (model.CardsPage, error) {
	name := strings.TrimSuffix(t.Kind, "s")
	values := url.Values{"query": {t.Query}, "songCount": {"0"}, "albumCount": {"0"}, "artistCount": {"0"}}
	values.Set(name+"Count", strconv.Itoa(searchPage))
	values.Set(name+"Offset", strconv.Itoa(t.Offset))
	out, err := p.api(ctx, "search3", values)
	if err != nil {
		return model.CardsPage{}, err
	}
	page := model.CardsPage{Items: cards(out.SearchResult3.Album, p.albumCard)}
	if t.Kind == "artists" {
		page.Items = cards(out.SearchResult3.Artist, p.artistCard)
	}
	if len(page.Items) == searchPage {
		t.Offset += len(page.Items)
		page.Continuation = t.encode()
	}
	return page, nil
}

// Suggest is not part of the API.
func (p *Provider) Suggest(context.Context, string) ([]string, error) {
	return nil, baseprovider.ErrUnsupported
}

// Album returns an album and its songs.
func (p *Provider) Album(ctx context.Context, id string) (model.AlbumPage, error) {
	raw, err := p.serverID(id, albumPrefix)
	if err != nil {
		return model.AlbumPage{}, err
	}
	out, err := p.api(ctx, "getAlbum", url.Values{"id": {raw}})
	if err != nil {
		return model.AlbumPage{}, err
	}
	a := out.Album
	subtitle := "Album"
	if a.Year > 0 {
		subtitle += " · " + strconv.Itoa(int(a.Year))
	}
	if a.Artist != "" {
		subtitle = a.Artist + " · " + subtitle
	}
	return model.AlbumPage{Title: text(a.Name), Subtitle: &subtitle, Thumbnail: p.coverURL(string(a.CoverArt)), Items: p.tracks(a.Song)}, nil
}

// Artist returns an artist's albums, with top songs where the server has them.
func (p *Provider) Artist(ctx context.Context, id string) (model.ArtistPage, error) {
	raw, err := p.serverID(id, artistPrefix)
	if err != nil {
		return model.ArtistPage{}, err
	}
	out, err := p.api(ctx, "getArtist", url.Values{"id": {raw}})
	if err != nil {
		return model.ArtistPage{}, err
	}
	a := out.Artist
	page := model.ArtistPage{Name: text(a.Name), Thumbnail: p.coverURL(string(a.CoverArt)), ChannelID: id, TopSongs: []model.Track{}, Sections: []model.ArtistSection{}}
	if len(a.Album) != 0 {
		page.Sections = append(page.Sections, model.ArtistSection{Title: "Albums", Items: cards(a.Album, p.albumCard)})
	}
	// Top songs need an outside metadata source the server may not have.
	if top, err := p.api(ctx, "getTopSongs", url.Values{"artist": {a.Name}, "count": {"20"}}); err == nil {
		page.TopSongs = p.tracks(top.TopSongs.Song)
	} else {
		p.log.Debug("subsonic: no top songs", "error", err)
	}
	return page, nil
}

// listCount words how much of a list is shown.
func listCount(l *songList) string {
	if len(l.ids) > len(l.songs) {
		return fmt.Sprintf("First %d of %s", len(l.songs), songCount(len(l.ids)))
	}
	return songCount(len(l.ids))
}

// listTotal is how many songs the list has, shown or not: the page words the
// difference from it.
func listTotal(l *songList) *int {
	n := len(l.ids)
	return &n
}

// Playlist returns a playlist and its songs.
func (p *Provider) Playlist(ctx context.Context, id string, _ model.PlaylistSort, _ bool) (model.PlaylistPage, error) {
	if id == model.SubsonicLikedPlaylistID {
		liked, err := p.likedShared(ctx)
		if err != nil {
			return model.PlaylistPage{}, err
		}
		title := "Liked Songs"
		return model.PlaylistPage{Title: &title, Subtitle: text(listCount(liked)), Total: listTotal(liked), Items: p.tracks(liked.songs)}, nil
	}
	raw, err := p.serverID(id, playlistPrefix)
	if err != nil {
		return model.PlaylistPage{}, err
	}
	list := &songList{max: listMax}
	out, err := p.api(ctx, "getPlaylist", url.Values{"id": {raw}}, list)
	if err != nil {
		return model.PlaylistPage{}, err
	}
	l := out.Playlist
	items := p.tracks(list.songs)
	// The API removes by position, so each row carries its own.
	for i := range items {
		position := strconv.Itoa(i)
		items[i].SetVideoID = &position
	}
	privacy := "PRIVATE"
	if l.Public {
		privacy = "PUBLIC"
	}
	return model.PlaylistPage{Title: text(l.Name), Subtitle: text(listCount(list)), Thumbnail: p.coverURL(string(l.CoverArt)), Description: text(l.Comment), Privacy: &privacy, Owned: p.editable(l), Items: items, Total: listTotal(list)}, nil
}

// PlaylistMore returns nothing: playlists arrive whole.
func (p *Provider) PlaylistMore(context.Context, string) (model.PlaylistTracksPage, error) {
	return model.PlaylistTracksPage{Items: []model.Track{}}, nil
}

// Library returns the server's playlists, albums and artists. Liked songs have
// their own playlist page, so a long list of them cannot take the rest down.
func (p *Provider) Library(ctx context.Context) (model.Library, error) {
	out := model.Library{Liked: []model.Track{}, Playlists: []model.BrowseItem{}, Albums: []model.BrowseItem{}, Artists: []model.BrowseItem{}}
	var err error
	if out.Playlists, err = p.PlaylistCards(ctx); err != nil {
		return out, err
	}
	out.Albums, out.Artists, err = p.albumsAndArtists(ctx)
	return out, err
}

// PlaylistCards returns the playlists alone, without walking the albums.
func (p *Provider) PlaylistCards(ctx context.Context) ([]model.BrowseItem, error) {
	lists, err := p.playlists(ctx)
	if err != nil {
		return nil, err
	}
	return cards(lists, p.playlistCard), nil
}

// shelfFresh is how long the album and artist lists are reused: every like
// refreshes the library, and walking them costs a request per 500 albums.
const shelfFresh = 30 * time.Minute

type shelves struct {
	key             string
	at              time.Time
	albums, artists []model.BrowseItem
}

func (p *Provider) albumsAndArtists(ctx context.Context) ([]model.BrowseItem, []model.BrowseItem, error) {
	s, err := p.current()
	if err != nil {
		return nil, nil, err
	}
	key := s.Server + "\x00" + s.Salt // the salt is new at every sign in
	p.shelfMu.Lock()
	defer p.shelfMu.Unlock()
	if p.shelf.key == key && time.Since(p.shelf.at) < shelfFresh {
		return slices.Clone(p.shelf.albums), slices.Clone(p.shelf.artists), nil
	}
	next := shelves{key: key, at: time.Now(), albums: []model.BrowseItem{}, artists: []model.BrowseItem{}}
	// Every album is listed. A server that ignores the offset would send the
	// same page for ever, so a page with nothing new ends the list.
	seen := map[flexID]bool{}
	for offset := 0; ; offset += libraryPage {
		albums, err := p.albumList(ctx, "alphabeticalByName", libraryPage, offset)
		if err != nil {
			return nil, nil, err
		}
		fresh := slices.DeleteFunc(slices.Clone(albums), func(a album) bool {
			old := seen[a.ID]
			seen[a.ID] = true
			return old
		})
		next.albums = append(next.albums, cards(fresh, p.albumCard)...)
		// shortcut: a ceiling against a server that never ends the list; raise
		// it if a real library gets near.
		if len(albums) < libraryPage || len(fresh) == 0 || len(next.albums) >= libraryMax {
			break
		}
	}
	artists, err := p.api(ctx, "getArtists", nil)
	if err != nil {
		return nil, nil, err
	}
	for _, index := range artists.Artists.Index {
		next.artists = append(next.artists, cards(index.Artist, p.artistCard)...)
	}
	p.shelf = next
	return slices.Clone(next.albums), slices.Clone(next.artists), nil
}

// Resolve asks the server for the song first, so a refused account, a removed
// song or an unreachable server is reported as such, then returns the local
// address that streams it.
func (p *Provider) Resolve(ctx context.Context, item model.Track, q model.Quality) (model.Stream, error) {
	id, err := p.serverID(item.VideoID, trackPrefix)
	if err != nil {
		return model.Stream{}, err
	}
	if err := p.silent(ctx); err != nil {
		return model.Stream{}, err
	}
	out, err := p.api(ctx, "getSong", url.Values{"id": {id}})
	if err != nil {
		return model.Stream{}, err
	}
	if p.takeFailure(id) {
		// The queue holds on the song, not skips through all of them.
		return model.Stream{}, fmt.Errorf("%w: the Subsonic server would not send this song", baseprovider.ErrOffline)
	}
	low := q == model.QualityLow
	stream := model.Stream{URL: p.streamURL(id, low)}
	format, limit := p.transcoding(low)
	stream.ForceSeekable = low || format != "raw"
	stream.CacheWhenHeard, stream.AudioOnly = true, true
	if format != "raw" {
		stream.Codec, stream.Bitrate = format, limit
	} else if !low {
		stream.Codec, stream.Bitrate = out.Song.Suffix, int(out.Song.BitRate)
	}
	return stream, nil
}

// Account returns the signed-in account in the common account shape.
func (p *Provider) Account(context.Context) (model.Account, error) {
	status := p.Status()
	return model.Account{SignedIn: status.SignedIn, Name: status.Name}, nil
}

var _ baseprovider.Provider = (*Provider)(nil)

// silent holds the queue when the only address says nothing at all. A refused
// or failing connection is left to the request itself, and its retries.
func (p *Provider) silent(ctx context.Context) error {
	s, err := p.current()
	if err != nil || p.settings().SubsonicAltURL != "" {
		return nil
	}
	began := time.Now()
	if p.answers(ctx, s.Server, s.values(), aliveWait) || ctx.Err() != nil || time.Since(began) < aliveWait {
		return nil
	}
	return &baseprovider.HoldError{Message: "The Subsonic server is not answering. Press play to try again."}
}
