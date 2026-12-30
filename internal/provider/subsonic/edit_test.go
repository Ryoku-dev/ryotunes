package subsonic

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

// recorder answers every call and keeps what was asked, over plain HTTP.
func recorder(t *testing.T, calls *[]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/rest/"), ".view")
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		for _, key := range []string{"u", "t", "s", "v", "c", "f"} {
			r.Form.Del(key)
		}
		if method != "ping" {
			*calls = append(*calls, method+"?"+r.Form.Encode())
		}
		body := ""
		switch method {
		case "getStarred2":
			body = `,"starred2":{"song":[{"id":"s1","title":"Starred"}]}`
		case "createPlaylist":
			body = `,"playlist":{"id":"p9","name":"New"}`
		case "getPlaylist":
			body = `,"playlist":{"id":"p1","owner":"Tester","entry":[{"id":"a"},{"id":"b"},{"id":"a"}]}`
		case "getPlaylists":
			body = `,"playlists":{"playlist":[{"id":"1","owner":"tester"},{"id":"2","owner":"other"},{"id":"3","owner":"tester","readonly":true}]}`
		}
		io.WriteString(w, `{"subsonic-response":{"status":"ok"`+body+`}}`)
	}))
	t.Cleanup(server.Close)
	return server
}

func signedIn(t *testing.T, calls *[]string) *Provider {
	t.Helper()
	server := recorder(t, calls)
	p := newProvider(t, server, baseprovider.MapKV{})
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPlainHTTPNeedsTheSetting(t *testing.T) {
	const address = "http://music.example.com"
	if _, err := serverURL(address, false); err == nil {
		t.Fatal("plain http accepted with the setting off")
	}
	if got, err := serverURL(address, true); err != nil || got != address {
		t.Fatalf("serverURL = %q, %v", got, err)
	}
	if got, err := serverURL("music.example.com", true); err != nil || got != "https://music.example.com" {
		t.Fatalf("an address without a scheme = %q, %v", got, err)
	}
	// A session kept from before is not used once the setting is off again.
	allow := true
	kv := baseprovider.MapKV{authKey: `{"server":"` + address + `","user":"tester","salt":"s","token":"t"}`}
	p, err := New(Options{KV: kv, Settings: func() model.Settings { return model.Settings{SubsonicAllowHTTP: allow} }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.current(); err != nil {
		t.Fatalf("setting on: %v", err)
	}
	allow = false
	var hold *baseprovider.HoldError
	if _, err := p.current(); !errors.As(err, &hold) {
		t.Fatalf("setting off: %v", err)
	}
}

func TestFavouritesAndScrobbles(t *testing.T) {
	ctx, calls := context.Background(), []string{}
	p := signedIn(t, &calls)
	ids, err := p.LikedIDs(ctx)
	if err != nil || !slices.Equal(ids, []string{p.id(trackPrefix, "s1")}) {
		t.Fatalf("liked: %v, %v", ids, err)
	}
	calls = calls[:0]
	for _, err := range []error{
		p.Rate(ctx, p.id(trackPrefix, "s1"), model.RatingLike),
		p.Rate(ctx, p.id(trackPrefix, "s1"), model.RatingIndifferent),
		p.Scrobble(ctx, p.id(trackPrefix, "s1"), false),
		p.Scrobble(ctx, p.id(trackPrefix, "s1"), true),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"star?id=s1", "unstar?id=s1", "scrobble?id=s1&submission=false", "scrobble?id=s1&submission=true"}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls = %v", calls)
	}
}

func TestPlaylistEditing(t *testing.T) {
	ctx, calls := context.Background(), []string{}
	p := signedIn(t, &calls)
	id, err := p.CreatePlaylist(ctx, "New")
	if err != nil || id != p.id(playlistPrefix, "p9") {
		t.Fatalf("create: %q, %v", id, err)
	}
	library, err := p.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := []bool{library.Playlists[0].Editable, library.Playlists[1].Editable, library.Playlists[2].Editable}; !slices.Equal(got, []bool{true, false, false}) {
		t.Fatalf("editable = %v", got)
	}
	name, public := "Renamed", true
	calls = calls[:0]
	for _, err := range []error{
		p.EditPlaylist(ctx, p.id(playlistPrefix, "p1"), &name, nil, &public),
		p.AddToPlaylist(ctx, p.id(playlistPrefix, "p1"), p.id(trackPrefix, "z")),
		p.RemoveFromPlaylist(ctx, p.id(playlistPrefix, "p1"), p.id(trackPrefix, "a"), "2"),
		p.RemoveFromPlaylist(ctx, p.id(playlistPrefix, "p1"), p.id(trackPrefix, "b"), "9"),
		p.DeletePlaylist(ctx, p.id(playlistPrefix, "p1")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"updatePlaylist?name=Renamed&playlistId=p1&public=true",
		"updatePlaylist?playlistId=p1&songIdToAdd=z",
		"getPlaylist?id=p1", "updatePlaylist?playlistId=p1&songIndexToRemove=2",
		"getPlaylist?id=p1", "updatePlaylist?playlistId=p1&songIndexToRemove=1",
		"deletePlaylist?id=p1",
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls = %v", calls)
	}
	calls = calls[:0]
	if err := p.RemoveFromPlaylist(ctx, p.id(playlistPrefix, "p1"), p.id(trackPrefix, "missing"), "0"); !errors.Is(err, baseprovider.ErrNotFound) {
		t.Fatalf("remove of a missing song: %v", err)
	}
	// listed twice and not where the row was: which one is meant is unknown
	if err := p.RemoveFromPlaylist(ctx, p.id(playlistPrefix, "p1"), p.id(trackPrefix, "a"), "1"); !errors.Is(err, baseprovider.ErrNotFound) {
		t.Fatalf("remove of a copy that moved: %v", err)
	}
	if err := p.DeletePlaylist(ctx, model.SubsonicLikedPlaylistID); !errors.Is(err, baseprovider.ErrUnsupported) {
		t.Fatalf("delete of Liked Songs: %v", err)
	}
	for _, call := range calls {
		if !strings.HasPrefix(call, "getPlaylist") {
			t.Fatalf("a refused edit reached the server: %s", call)
		}
	}
}
