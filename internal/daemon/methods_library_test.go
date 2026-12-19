package daemon

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/store"
)

// fakeSpotifyLibrary serves a Spotify library and playlist page with Spotify's
// own cover, so a test can see a device cover override it.
type fakeSpotifyLibrary struct {
	provider.Provider
	playlists []model.BrowseItem
	page      model.PlaylistPage
}

func (f *fakeSpotifyLibrary) ID() model.Provider                  { return model.ProviderSpotify }
func (f *fakeSpotifyLibrary) Capabilities() provider.Capabilities { return provider.Capabilities{Library: true, Playlists: true} }
func (f *fakeSpotifyLibrary) Library(context.Context) (model.Library, error) {
	return model.Library{Playlists: f.playlists}, nil
}
func (f *fakeSpotifyLibrary) Playlist(context.Context, string, model.PlaylistSort, bool) (model.PlaylistPage, error) {
	return f.page, nil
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