package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/provider/subsonic"
	"github.com/ryoku-dev/ryotunes/internal/store"
)

// fakeSpotifyLibrary serves a Spotify library and playlist page with Spotify's
// own cover, so a test can see a device cover override it.
type fakeSpotifyLibrary struct {
	provider.Provider
	playlists   []model.BrowseItem
	page        model.PlaylistPage
	followed    map[string]bool
	savedAlbums map[string]bool
}

func (f *fakeSpotifyLibrary) ID() model.Provider { return model.ProviderSpotify }
func (f *fakeSpotifyLibrary) Capabilities() provider.Capabilities {
	return provider.Capabilities{Library: true, Playlists: true}
}
func (f *fakeSpotifyLibrary) Library(context.Context) (model.Library, error) {
	return model.Library{Playlists: f.playlists}, nil
}
func (f *fakeSpotifyLibrary) Playlist(context.Context, string, model.PlaylistSort, bool) (model.PlaylistPage, error) {
	return f.page, nil
}
func (f *fakeSpotifyLibrary) SetPlaylistFollowed(_ context.Context, id string, followed bool) error {
	if f.followed == nil {
		f.followed = map[string]bool{}
	}
	f.followed[id] = followed
	return nil
}
func (f *fakeSpotifyLibrary) SetAlbumSaved(_ context.Context, id string, saved bool) error {
	if f.savedAlbums == nil {
		f.savedAlbums = map[string]bool{}
	}
	f.savedAlbums[id] = saved
	return nil
}

// A TIDAL account's playlists, albums and artists reach the client, the way
// Spotify's and YouTube's do.
type fakeTidalLibrary struct {
	provider.Provider
	library model.Library
}

func (f *fakeTidalLibrary) ID() model.Provider { return model.ProviderTidal }
func (f *fakeTidalLibrary) Capabilities() provider.Capabilities {
	return provider.Capabilities{Library: true, Playlists: true}
}
func (f *fakeTidalLibrary) Library(context.Context) (model.Library, error) {
	return f.library, nil
}

func TestTidalLibraryReachesTheClient(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(store.Dirs{
		Data: filepath.Join(root, "data"), Cache: filepath.Join(root, "cache"),
		Config: filepath.Join(root, "config"), State: filepath.Join(root, "state"), Runtime: filepath.Join(root, "run"),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	fake := &fakeTidalLibrary{library: model.Library{
		Liked:     []model.Track{{VideoID: "tidal:track:7", Title: "Song Seven"}},
		Playlists: []model.BrowseItem{{Kind: "playlist", ID: "tidal:playlist:p-1", Title: "Road Trip"}},
		Albums:    []model.BrowseItem{{Kind: "album", ID: "tidal:album:9", Title: "Album Nine"}},
		Artists:   []model.BrowseItem{{Kind: "artist", ID: "tidal:artist:3", Title: "Artist Three"}},
	}}
	app := &App{
		Store: st, Bus: &bus.Fanout{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Providers: provider.NewRegistry(fake), provider: string(model.ProviderTidal), ctx: context.Background(),
	}
	playlists := call[[]model.BrowseItem](t, app, protocol.MethodGetLibrary, protocol.Null{})
	if len(playlists) != 1 || playlists[0].ID != "tidal:playlist:p-1" {
		t.Fatalf("library playlists = %+v", playlists)
	}
	albums := call[[]model.BrowseItem](t, app, protocol.MethodGetLibraryAlbums, protocol.Null{})
	if len(albums) != 1 || albums[0].ID != "tidal:album:9" {
		t.Fatalf("library albums = %+v", albums)
	}
	artists := call[[]model.BrowseItem](t, app, protocol.MethodGetLibraryArtists, protocol.Null{})
	if len(artists) != 1 || artists[0].ID != "tidal:artist:3" {
		t.Fatalf("library artists = %+v", artists)
	}
}

// A cover picked for a Spotify playlist is kept on this device and shown on
// the playlist page and the library card, the provider's own cover is left
// alone, and the user is told it stays here.
func TestSpotifyPlaylistCoverIsKeptOnTheDevice(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(store.Dirs{
		Data: filepath.Join(root, "data"), Cache: filepath.Join(root, "cache"),
		Config: filepath.Join(root, "config"), State: filepath.Join(root, "state"), Runtime: filepath.Join(root, "run"),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	providerCover := "https://spotify.test/cover.jpg"
	fake := &fakeSpotifyLibrary{
		playlists: []model.BrowseItem{{Kind: "playlist", ID: "spotify:playlist:x", Title: "Mine", Thumbnail: &providerCover, Editable: true}},
		page:      model.PlaylistPage{Title: new("Mine"), Cover: &providerCover, Thumbnail: &providerCover},
	}
	app := &App{
		Store: st, Bus: &bus.Fanout{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Providers: provider.NewRegistry(fake), provider: string(model.ProviderSpotify), ctx: context.Background(),
	}
	var notes []string
	app.Bus.Attach(bus.SinkFunc(func(event string, payload any) {
		if event == protocol.EventCoverError {
			notes = append(notes, payload.(protocol.MessageEvent).Message)
		}
	}))

	img := filepath.Join(root, "cover.png")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(img, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	result := call[protocol.SetPlaylistCoverResult](t, app, protocol.MethodSetPlaylistCover, protocol.SetPlaylistCoverParams{PlaylistID: "spotify:playlist:x", Pick: true, Path: &img})
	if result.Cover == nil {
		t.Fatal("no cover was returned")
	}
	if len(notes) != 1 {
		t.Fatalf("the device-only note was not sent: %v", notes)
	}

	page := call[model.PlaylistPage](t, app, protocol.MethodGetPlaylist, protocol.PlaylistParams{ID: "spotify:playlist:x"})
	if page.Cover == nil || *page.Cover != *result.Cover {
		t.Fatalf("playlist cover = %v, want the device cover %s", page.Cover, *result.Cover)
	}
	cards := call[[]model.BrowseItem](t, app, protocol.MethodGetLibrary, protocol.Null{})
	if len(cards) != 1 || cards[0].Thumbnail == nil || *cards[0].Thumbnail != *result.Cover {
		t.Fatalf("library card cover = %+v, want the device cover %s", cards, *result.Cover)
	}
	if fake.playlists[0].Thumbnail == nil || *fake.playlists[0].Thumbnail != providerCover {
		t.Fatalf("the provider's own card was changed: %v", fake.playlists[0].Thumbnail)
	}
}

// Saving a Spotify playlist follows it into the account's rootlist, removing
// it unfollows, an album still goes to the album saver, and Liked Songs cannot
// be removed. Each successful change announces a library change.
func TestSpotifyLibrarySaveGoesToTheAccount(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(store.Dirs{
		Data: filepath.Join(root, "data"), Cache: filepath.Join(root, "cache"),
		Config: filepath.Join(root, "config"), State: filepath.Join(root, "state"), Runtime: filepath.Join(root, "run"),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	fake := &fakeSpotifyLibrary{}
	app := &App{
		Store: st, Bus: &bus.Fanout{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Providers: provider.NewRegistry(fake), provider: string(model.ProviderSpotify), ctx: context.Background(),
	}
	var changed []string
	app.Bus.Attach(bus.SinkFunc(func(event string, payload any) {
		if event == protocol.EventLibraryChanged {
			changed = append(changed, payload.(protocol.LibraryChangedEvent).ID)
		}
	}))

	call[protocol.Null](t, app, protocol.MethodSetAlbumSaved, protocol.SetAlbumSavedParams{PlaylistID: "spotify:playlist:x", Saved: true})
	if !fake.followed["spotify:playlist:x"] {
		t.Fatal("the playlist was not followed")
	}
	call[protocol.Null](t, app, protocol.MethodSetAlbumSaved, protocol.SetAlbumSavedParams{PlaylistID: "spotify:playlist:x", Saved: false})
	if fake.followed["spotify:playlist:x"] {
		t.Fatal("the playlist was not unfollowed")
	}
	call[protocol.Null](t, app, protocol.MethodSetAlbumSaved, protocol.SetAlbumSavedParams{PlaylistID: "spotify:album:a", Saved: true})
	if !fake.savedAlbums["spotify:album:a"] {
		t.Fatal("the album was not saved")
	}
	raw, err := json.Marshal(protocol.SetAlbumSavedParams{PlaylistID: "spotify:playlist:liked", Saved: false})
	if err != nil {
		t.Fatal(err)
	}
	if _, rpcErr := app.Dispatch(context.Background(), protocol.MethodSetAlbumSaved, raw); rpcErr == nil {
		t.Fatal("Liked Songs removal was accepted")
	}
	if len(changed) != 3 {
		t.Fatalf("library-changed events = %v, want three", changed)
	}
}

// The side bar asks Subsonic for its playlists alone and for how many songs are
// liked, so neither needs the albums or the songs themselves.
func TestSubsonicSideBarAsksForLittle(t *testing.T) {
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/rest/"), ".view")
		asked = append(asked, method)
		body := map[string]string{
			"getStarred2":  `,"starred2":{"song":[{"id":"1"},{"id":"2"}]}`,
			"getPlaylists": `,"playlists":{"playlist":[{"id":"p","name":"Mine"}]}`,
		}[method]
		io.WriteString(w, `{"subsonic-response":{"status":"ok"`+body+`}}`)
	}))
	defer server.Close()
	root := t.TempDir()
	st, err := store.Open(store.Dirs{Data: root, Cache: root, Config: root, State: root, Runtime: root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sub, err := subsonic.New(subsonic.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if err := sub.SignIn(context.Background(), protocol.SubsonicSignInParams{URL: server.URL, Username: "tester", Password: "made-up"}); err != nil {
		t.Fatal(err)
	}
	app := &App{
		Store: st, Bus: &bus.Fanout{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Subsonic: sub,
		Providers: provider.NewRegistry(sub), provider: string(model.ProviderSubsonic), ctx: context.Background(),
	}
	asked = nil
	page := call[model.PlaylistPage](t, app, protocol.MethodGetPlaylist, protocol.PlaylistParams{ID: model.SubsonicLikedPlaylistID, CountOnly: true})
	if page.Total == nil || *page.Total != 2 || len(page.Items) != 0 {
		t.Fatalf("count = %v with %d songs, want 2 and none", page.Total, len(page.Items))
	}
	if cards := call[[]model.BrowseItem](t, app, protocol.MethodGetLibrary, protocol.Null{}); len(cards) != 1 {
		t.Fatalf("library = %+v", cards)
	}
	if want := []string{"getStarred2", "getPlaylists"}; !slices.Equal(asked, want) {
		t.Fatalf("the server was asked %v, want %v", asked, want)
	}
}
