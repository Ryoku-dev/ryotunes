package widgets

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/layout"

	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// spotifyLibraryDaemon serves a Spotify account's library albums and playlists
// so the card menu can read what is saved on the account.
func spotifyLibraryDaemon(t *testing.T, albums, playlists []model.BrowseItem) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "d.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	snapshot, _ := json.Marshal(protocol.Snapshot{Provider: model.ProviderSpotify})
	hello, _ := json.Marshal(protocol.Hello{Protocol: protocol.Version})
	albumsJSON, _ := json.Marshal(albums)
	playlistsJSON, _ := json.Marshal(playlists)
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				reader := bufio.NewReader(connection)
				encoder := protocol.NewEncoder(connection)
				for {
					line, err := protocol.ReadLine(reader)
					if err != nil {
						return
					}
					var request protocol.Request
					if json.Unmarshal(line, &request) != nil {
						return
					}
					var result json.RawMessage
					switch request.Method {
					case protocol.MethodHello:
						result = hello
					case protocol.MethodSubscribe:
						result = snapshot
					case protocol.MethodGetLibraryAlbums:
						result = albumsJSON
					case protocol.MethodGetLibrary:
						result = playlistsJSON
					default:
						result = json.RawMessage("null")
					}
					if encoder.Encode(protocol.Response{ID: request.ID, Result: result}) != nil {
						return
					}
				}
			}()
		}
	}()
	return path
}

// The card menu reads Spotify's library: an album or playlist already saved on
// the account offers Remove, one that is not offers Save.
func TestSpotifyCardMenuKnowsTheAccountLibrary(t *testing.T) {
	albums := []model.BrowseItem{{Kind: "album", ID: "spotify:album:saved", Title: "Saved album"}}
	playlists := []model.BrowseItem{{Kind: "playlist", ID: "spotify:playlist:saved", Title: "Saved playlist", Editable: true}}
	socket := spotifyLibraryDaemon(t, albums, playlists)
	client := connect(t, socket)
	e := &env.Env{
		Th: hubTheme(), Conn: client, Store: state.NewEmpty(),
		Go: func(fn func(context.Context)) { go fn(context.Background()) },
	}
	var menu ItemMenu
	frame := newHubFrame(600, 900)
	labelFor := func(card model.BrowseItem) string {
		target := env.MenuTarget{Card: &card}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			frame.run(func(gtx layout.Context) layout.Dimensions {
				act.PendingClipboard(gtx)
				return menu.Layout(gtx, e, target)
			})
			if menu.spotify.known {
				for _, entry := range targetEntries(&menu, e, target) {
					if entry.item.Label == "Save to library" || entry.item.Label == "Remove from library" {
						return entry.item.Label
					}
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("no save row for %s", card.ID)
			}
		}
	}
	if got := labelFor(model.BrowseItem{Kind: "album", ID: "spotify:album:saved", Title: "Saved album"}); got != "Remove from library" {
		t.Fatalf("a saved album shows %q, want Remove from library", got)
	}
	if got := labelFor(model.BrowseItem{Kind: "album", ID: "spotify:album:other", Title: "Other album"}); got != "Save to library" {
		t.Fatalf("an unsaved album shows %q, want Save to library", got)
	}
	if got := labelFor(model.BrowseItem{Kind: "playlist", ID: "spotify:playlist:saved", Title: "Saved playlist"}); got != "Remove from library" {
		t.Fatalf("a saved playlist shows %q, want Remove from library", got)
	}
}

// An owned Spotify playlist keeps the confirmed Delete playlist route: the
// menu must not put it on the account's unconfirmed Remove from library, on
// the library card or on the playlist page header.
func TestOwnedSpotifyPlaylistSkipsTheAccountSaveRow(t *testing.T) {
	e := &env.Env{Store: state.NewEmpty()}
	var menu ItemMenu
	card := model.BrowseItem{Kind: "playlist", ID: "spotify:playlist:mine", Title: "Mine", Editable: true}
	for _, target := range []env.MenuTarget{
		{Card: &card},
		{Playlist: &model.PlaylistPage{Title: new("Mine"), Owned: true}, Context: card.ID},
	} {
		menu.spotify = spotifySavedState{}
		entries := targetEntries(&menu, e, target)
		if menu.spotify.asking || menu.spotify.known {
			t.Fatal("an owned playlist is on the account save route")
		}
		save, deleted := false, false
		for _, entry := range entries {
			switch entry.item.Label {
			case "Save to library":
				save = true
				if entry.item.Disabled {
					t.Fatal("the save row waits on the account library for an owned playlist")
				}
			case "Remove from library":
				t.Fatal("an owned playlist offers the unconfirmed Remove from library")
			case "Delete playlist":
				deleted = true
			}
		}
		if !save {
			t.Fatal("no save row")
		}
		if target.Playlist != nil && !deleted {
			t.Fatal("the confirmed Delete playlist route is missing")
		}
	}
}
