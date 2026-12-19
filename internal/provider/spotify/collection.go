package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	collectionpb "github.com/devgianlu/go-librespot/proto/spotify/collection/v2"
	extmetadatapb "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	metadatapb "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"github.com/devgianlu/go-librespot/spclient"
	"github.com/ryoku-dev/ryotunes/internal/model"
	providerapi "github.com/ryoku-dev/ryotunes/internal/provider"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// The saved collection is read the way 1.x read it, through spclient's
// collection service, which the Web API's shared rate limit does not meter.
const (
	collectionPaging   = "/collection/v2/paging"
	collectionType     = "application/vnd.collection-v2.spotify.proto"
	collectionPageSize = 300
	collectionSet      = "collection" // Liked Songs and saved albums
	artistSet          = "artist"     // followed artists
)

// A fresh library is served without asking Spotify again. A library with a
// section that failed is asked for again sooner. Retry-After waits longer
// than busyWaitMax fail at once rather than hold the page.
const (
	libraryFresh = 5 * time.Minute
	libraryRetry = 30 * time.Second
	busyWaitMax  = 10 * time.Second
	busyAttempts = 3
)

type savedItem struct {
	uri     string
	addedAt int64
}

// savedItems pages through one collection set, newest first.
func savedItems(ctx context.Context, sp spclientRequester, username, set string) ([]savedItem, error) {
	header := http.Header{"Content-Type": {collectionType}, "Accept": {collectionType}}
	var found []savedItem
	token := ""
	for {
		var body []byte
		body = protowire.AppendTag(body, 1, protowire.BytesType)
		body = protowire.AppendString(body, username)
		body = protowire.AppendTag(body, 2, protowire.BytesType)
		body = protowire.AppendString(body, set)
		body = protowire.AppendTag(body, 3, protowire.BytesType)
		body = protowire.AppendString(body, token)
		body = protowire.AppendTag(body, 4, protowire.VarintType)
		body = protowire.AppendVarint(body, collectionPageSize)
		resp, err := sendBusy(ctx, func() (*http.Response, error) {
			return sp.Request(ctx, http.MethodPost, collectionPaging, nil, header, body)
		})
		if err != nil {
			return nil, err
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("collection paging status %d", resp.StatusCode)
		}
		items, next, err := decodeCollectionPage(raw)
		if err != nil {
			return nil, fmt.Errorf("collection page: %w", err)
		}
		found = append(found, items...)
		if next == "" || next == token {
			break
		}
		token = next
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].addedAt > found[j].addedAt })
	return found, nil
}

// decodeCollectionPage reads a PageResponse: items = 1, next page token = 2.
func decodeCollectionPage(b []byte) ([]savedItem, string, error) {
	var items []savedItem
	next := ""
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil, "", protowire.ParseError(n)
		}
		b = b[n:]
		if typ != protowire.BytesType || (num != 1 && num != 2) {
			n = protowire.ConsumeFieldValue(num, typ, b)
			if n < 0 {
				return nil, "", protowire.ParseError(n)
			}
			b = b[n:]
			continue
		}
		value, n := protowire.ConsumeBytes(b)
		if n < 0 {
			return nil, "", protowire.ParseError(n)
		}
		b = b[n:]
		if num == 2 {
			next = string(value)
			continue
		}
		var item collectionpb.CollectionItem
		if err := proto.Unmarshal(value, &item); err != nil {
			return nil, "", err
		}
		if item.GetUri() != "" && !item.GetIsRemoved() {
			items = append(items, savedItem{uri: item.GetUri(), addedAt: item.GetAddedAt()})
		}
	}
	return items, next, nil
}

func urisWithPrefix(items []savedItem, prefix string) []string {
	var out []string
	for _, item := range items {
		if strings.HasPrefix(item.uri, prefix) {
			out = append(out, item.uri)
		}
	}
	return out
}

func (p *Spotify) collectionTracks(ctx context.Context, sp *spclient.Spclient, uris []string) ([]model.Track, error) {
	known, err := p.trackMetadata(ctx, sp, uris)
	if err != nil {
		return nil, err
	}
	out := make([]model.Track, 0, len(uris))
	for _, uri := range uris {
		if track, ok := known[uri]; ok {
			out = append(out, track)
		}
	}
	return out, nil
}

func collectionCards(ctx context.Context, sp *spclient.Spclient, uris []string, kind extmetadatapb.ExtensionKind) ([]model.BrowseItem, error) {
	known := make(map[string]model.BrowseItem, len(uris))
	err := extendedMetadata(ctx, sp, uris, kind, func(uri string, data *anypb.Any) {
		if kind == extmetadatapb.ExtensionKind_ALBUM_V4 {
			var raw metadatapb.Album
			if data.UnmarshalTo(&raw) == nil && raw.GetName() != "" {
				card := model.BrowseItem{Kind: "album", ID: uri, Title: raw.GetName(), Thumbnail: coverURL(raw.GetCoverGroup(), false)}
				if artists := raw.GetArtist(); len(artists) > 0 && artists[0].GetName() != "" {
					card.Subtitle = new(artists[0].GetName())
				}
				known[uri] = card
			}
			return
		}
		var raw metadatapb.Artist
		if data.UnmarshalTo(&raw) == nil && raw.GetName() != "" {
			known[uri] = model.BrowseItem{Kind: "artist", ID: uri, Title: raw.GetName(), Thumbnail: coverURL(raw.GetPortraitGroup(), false)}
		}
	})
	if err != nil {
		return nil, err
	}
	out := make([]model.BrowseItem, 0, len(uris))
	for _, uri := range uris {
		if card, ok := known[uri]; ok {
			out = append(out, card)
		}
	}
	return out, nil
}

// sendBusy repeats a request Spotify answered with 429 or 503, after the
// Retry-After it asked for or a doubling wait when it named none.
func sendBusy(ctx context.Context, send func() (*http.Response, error)) (*http.Response, error) {
	for attempt := 1; ; attempt++ {
		resp, err := send()
		if err != nil || (resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable) {
			return resp, err
		}
		header := resp.Header.Get("Retry-After")
		resp.Body.Close()
		wait := time.Second << (attempt - 1)
		if header != "" {
			wait = retryAfter(header, time.Now())
		}
		if attempt >= busyAttempts || wait > busyWaitMax {
			return nil, fmt.Errorf("%w: Spotify is busy, try again in %s", providerapi.ErrUnavailable, wait.Round(time.Second))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

// libraryEntry is the last library read for one account. It is kept on
// disk so a restart or a busy Spotify still shows it.
type libraryEntry struct {
	User     string        `json:"user"`
	Until    time.Time     `json:"until"`
	Liked    bool          `json:"liked"` // whether Library.Liked holds Liked Songs
	Library  model.Library `json:"library"`
	likedErr error
}

type libraryWalk struct {
	done       chan struct{}
	user       string
	generation uint64
	entry      libraryEntry
	err        error
}

// cachedLibrary serves the library from memory or disk while it is fresh,
// and otherwise shares one read between every caller that asks meanwhile.
func (p *Spotify) cachedLibrary(ctx context.Context, sp *spclient.Spclient, username string) (libraryEntry, error) {
	p.libMu.Lock()
	if !p.libLoaded {
		p.libLoaded = true
		p.libEntry = readLibraryFile(p.libraryPath)
	}
	if p.libEntry != nil && p.libEntry.User != username {
		p.libEntry = nil
	}
	if entry := p.libEntry; entry != nil && time.Now().Before(entry.Until) {
		p.libMu.Unlock()
		return *entry, nil
	}
	walk := p.libWalk
	// A walk from another account or from before an edit carries stale data;
	// start a fresh read instead of joining it.
	if walk == nil || walk.user != username || walk.generation != p.libGeneration {
		old := walk
		walk = &libraryWalk{done: make(chan struct{}), user: username, generation: p.libGeneration}
		p.libWalk = walk
		prev, generation := p.libEntry, p.libGeneration
		go func() {
			// One full read at a time: the superseded walk finishes first,
			// so edits cannot stack up concurrent collection reads.
			if old != nil {
				<-old.done
			}
			p.walkLibrary(walk, sp, username, prev, generation)
		}()
	}
	p.libMu.Unlock()
	select {
	case <-walk.done:
		return walk.entry, walk.err
	case <-ctx.Done():
		return libraryEntry{}, ctx.Err()
	}
}

func (p *Spotify) walkLibrary(walk *libraryWalk, sp *spclient.Spclient, username string, prev *libraryEntry, generation uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	entry, err := p.readLibrary(ctx, sp, username, prev)
	p.libMu.Lock()
	// An edit or sign-out during the read makes it stale: serve it, keep nothing.
	// A newer walk may also have replaced this one; it owns the cache slot.
	if err == nil && generation == p.libGeneration && p.libWalk == walk {
		p.libEntry = &entry
		if body, jsonErr := json.Marshal(entry); jsonErr == nil && p.libraryPath != "" {
			if writeErr := atomicWrite(p.libraryPath, body, 0o600); writeErr != nil {
				p.log.Warn("Spotify library was not saved", "error", writeErr)
			}
		}
	}
	if p.libWalk == walk {
		p.libWalk = nil
	}
	walk.entry, walk.err = entry, err
	p.libMu.Unlock()
	close(walk.done)
}

// readLibrary reads every section, each through spclient first and the Web
// API second. A section that still fails keeps what the last read had.
func (p *Spotify) readLibrary(ctx context.Context, sp *spclient.Spclient, username string, prev *libraryEntry) (libraryEntry, error) {
	if prev == nil {
		prev = &libraryEntry{}
	}
	entry := libraryEntry{User: username, Until: time.Now().Add(libraryFresh)}
	failed := 0
	keep := func(section string, err error) {
		failed++
		entry.Until = time.Now().Add(libraryRetry)
		p.log.Warn("Spotify library section failed", "section", section, "error", err)
	}
	saved, savedErr := savedItems(ctx, sp, username, collectionSet)
	if savedErr != nil {
		p.log.Warn("Spotify collection read failed, using the Web API", "error", savedErr)
	}

	var err error
	if savedErr == nil {
		entry.Library.Liked, err = p.collectionTracks(ctx, sp, urisWithPrefix(saved, "spotify:track:"))
	}
	if savedErr != nil || err != nil {
		entry.Library.Liked, err = p.webSavedTracks(ctx, sp)
	}
	entry.Liked = err == nil
	if err != nil {
		keep("liked", err)
		entry.Library.Liked, entry.Liked, entry.likedErr = prev.Library.Liked, prev.Liked, err
	}

	if root, err := sp.Rootlist(ctx, username, 0, 10000); err == nil {
		entry.Library.Playlists = mapRootlist(root, username)
	} else {
		keep("playlists", err)
		entry.Library.Playlists = prev.Library.Playlists
	}

	err = savedErr
	if savedErr == nil {
		entry.Library.Albums, err = collectionCards(ctx, sp, urisWithPrefix(saved, "spotify:album:"), extmetadatapb.ExtensionKind_ALBUM_V4)
	}
	if err != nil {
		entry.Library.Albums, err = p.webSavedAlbums(ctx, sp)
	}
	if err != nil {
		keep("albums", err)
		entry.Library.Albums = prev.Library.Albums
	}

	// 1.x read followed artists from their own set and fell back to the
	// artists kept in the collection set.
	artists, err := savedItems(ctx, sp, username, artistSet)
	if err == nil && len(artists) == 0 && savedErr == nil {
		artists = saved
	}
	if err == nil {
		entry.Library.Artists, err = collectionCards(ctx, sp, urisWithPrefix(artists, "spotify:artist:"), extmetadatapb.ExtensionKind_ARTIST_V4)
	}
	if err != nil {
		entry.Library.Artists, err = p.webSavedArtists(ctx, sp)
	}
	if err != nil {
		keep("artists", err)
		entry.Library.Artists = prev.Library.Artists
	}

	if failed == 4 && prev.User == "" {
		return entry, entry.likedErr
	}
	return entry, nil
}

// forgetLibrary drops the cached library; with signOut it also leaves no
// copy behind, otherwise it is kept to show while a new read fails.
func (p *Spotify) forgetLibrary(signOut bool) {
	p.libMu.Lock()
	defer p.libMu.Unlock()
	p.libGeneration++
	if signOut {
		p.libEntry, p.libLoaded = nil, true
		if p.libraryPath != "" {
			if err := os.Remove(p.libraryPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				p.log.Warn("Spotify library copy was not removed", "error", err)
			}
		}
		return
	}
	if p.libEntry != nil {
		stale := *p.libEntry
		stale.Until = time.Time{}
		p.libEntry = &stale
	}
}

func readLibraryFile(path string) *libraryEntry {
	if path == "" {
		return nil
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var entry libraryEntry
	if json.Unmarshal(body, &entry) != nil || entry.User == "" {
		return nil
	}
	return &entry
}
