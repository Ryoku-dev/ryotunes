package subsonic

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

const testPassword = "made-up-password"

// fakeServer answers like a Subsonic server holding one made-up album.
func fakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	const oneSong = `{"id":"s1","title":"Test Song","artist":"Test Artist","artistId":7,"album":"Test Album","albumId":"a1","duration":125,"coverArt":"c1","suffix":"flac","bitRate":900}`
	answers := map[string]string{
		"ping":                      ``,
		"getSong":                   `,"song":` + oneSong,
		"getAlbum":                  `,"album":{"id":"a1","name":"Test Album","artist":"Test Artist","year":2001,"song":[` + oneSong + `]}`,
		"getArtist":                 `,"artist":{"id":"7","name":"Test Artist","album":[{"id":"a1","name":"Test Album"}]}`,
		"getTopSongs":               `,"topSongs":{}`,
		"getPlaylists":              `,"playlists":{"playlist":[{"id":"p1","name":"Road trip","songCount":1}]}`,
		"getPlaylist":               `,"playlist":{"id":"p1","name":"Road trip","entry":[` + oneSong + `]}`,
		"getAlbumList2":             `,"albumList2":{"album":[{"id":"a1","name":"Test Album"}]}`,
		"getArtists":                `,"artists":{"index":[{"name":"T","artist":[{"id":"7","name":"Test Artist"}]}]}`,
		"search3":                   `,"searchResult3":{"song":[` + oneSong + `]}`,
		"getSimilarSongs":           `,"similarSongs":{"song":[` + oneSong + `]}`,
		"getStarred2":               `,"starred2":{}`,
		"getOpenSubsonicExtensions": "",
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/rest/"), ".view")
		if r.Method == http.MethodPost && r.URL.RawQuery != "" {
			t.Errorf("%s put parameters in the address", method)
		}
		if r.FormValue("p") != "" {
			t.Errorf("%s sent a password", method)
		}
		sum := md5.Sum([]byte(testPassword + r.FormValue("s")))
		w.Header().Set("Content-Type", "application/json")
		if r.FormValue("u") != "tester" || r.FormValue("t") != hex.EncodeToString(sum[:]) {
			io.WriteString(w, `{"subsonic-response":{"status":"failed","error":{"code":40,"message":"wrong"}}}`)
			return
		}
		switch method {
		case "stream", "getCoverArt":
			w.Header().Set("Content-Type", "audio/flac")
			if r.Header.Get("Range") != "" {
				w.Header().Set("Content-Range", "bytes 2-4/5")
				w.WriteHeader(http.StatusPartialContent)
				io.WriteString(w, "dio")
				return
			}
			io.WriteString(w, "audio")
			return
		}
		body, ok := answers[method]
		if !ok {
			t.Errorf("unexpected method %s", method)
		}
		io.WriteString(w, `{"subsonic-response":{"status":"ok"`+body+`}}`)
	}))
	t.Cleanup(server.Close)
	return server
}

func newProvider(t *testing.T, server *httptest.Server, kv baseprovider.KV) *Provider {
	t.Helper()
	p, err := New(Options{KV: kv, Transport: server.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func signIn(t *testing.T, p *Provider, address, password string) error {
	t.Helper()
	return p.SignIn(context.Background(), protocol.SubsonicSignInParams{URL: address, Username: "tester", Password: password})
}

func get(t *testing.T, address string, header ...string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(header) == 2 {
		req.Header.Set(header[0], header[1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func TestServerURL(t *testing.T) {
	for typed, want := range map[string]string{
		"music.example.com":               "https://music.example.com",
		" https://example.com/music/ ":    "https://example.com/music",
		"http://localhost:4533":           "http://localhost:4533",
		"http://127.0.0.1:4533/":          "http://127.0.0.1:4533",
		"HTTPS://Music.Example.COM:443/A": "https://music.example.com/A",
		"https://[::1]:443":               "https://[::1]",
	} {
		if got, err := serverURL(typed, false); err != nil || got != want {
			t.Errorf("serverURL(%q) = %q, %v; want %q", typed, got, err, want)
		}
	}
	for _, typed := range []string{"", "http://music.example.com", "http://192.168.1.10:4533", "http://localhost.example.com",
		"ftp://example.com", "https://user:pw@example.com", "https://example.com/?a=1"} {
		if got, err := serverURL(typed, false); err == nil {
			t.Errorf("serverURL(%q) = %q, want an error", typed, got)
		}
	}
}

func TestSignInKeepsNoPassword(t *testing.T) {
	server, kv := fakeServer(t), baseprovider.MapKV{}
	p := newProvider(t, server, kv)
	if err := signIn(t, p, server.URL, "wrong"); !errors.Is(err, baseprovider.ErrSignInRequired) {
		t.Fatalf("wrong password: %v", err)
	}
	if p.Status().SignedIn || kv[authKey] != "" {
		t.Fatal("a refused sign-in was kept")
	}
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	for key, value := range kv {
		if strings.Contains(value, testPassword) {
			t.Fatalf("%s holds the password", key)
		}
	}
	p.Close()
	restored := newProvider(t, server, kv)
	if !restored.Status().SignedIn {
		t.Fatal("the session was not restored")
	}
	if err := restored.SignOut(); err != nil {
		t.Fatal(err)
	}
	if _, err := restored.Library(context.Background()); !errors.Is(err, baseprovider.ErrSignInRequired) {
		t.Fatalf("after sign out: %v", err)
	}
}

func TestUntrustedCertificateIsRefused(t *testing.T) {
	server := fakeServer(t)
	p, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := signIn(t, p, server.URL, testPassword); !errors.Is(err, baseprovider.ErrOffline) {
		t.Fatalf("untrusted certificate: %v", err)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the redirect was followed")
	}))
	defer other.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	p := newProvider(t, server, baseprovider.MapKV{})
	if err := signIn(t, p, server.URL, testPassword); err == nil {
		t.Fatal("signed in through a redirect")
	}
}

func TestBrowseAndPlay(t *testing.T) {
	ctx := context.Background()
	server, kv := fakeServer(t), baseprovider.MapKV{}
	p := newProvider(t, server, kv)
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	album, err := p.Album(ctx, p.id(albumPrefix, "a1"))
	if err != nil || len(album.Items) != 1 {
		t.Fatalf("album: %+v, %v", album, err)
	}
	track := album.Items[0]
	if track.VideoID != p.id(trackPrefix, "s1") || *track.ArtistID != p.id(artistPrefix, "7") || *track.Duration != "2:05" {
		t.Fatalf("track: %+v", track)
	}
	if model.ProviderOf(track.VideoID) != model.ProviderSubsonic {
		t.Fatal("the id does not name its provider")
	}
	if _, err := p.Artist(ctx, p.id(artistPrefix, "7")); err != nil {
		t.Fatal(err)
	}
	list, err := p.Playlist(ctx, p.id(playlistPrefix, "p1"), model.PlaylistSortDefault, false)
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("playlist: %+v, %v", list, err)
	}
	library, err := p.Library(ctx)
	if err != nil || len(library.Albums) != 1 || len(library.Artists) != 1 || len(library.Playlists) != 1 {
		t.Fatalf("library: %+v, %v", library, err)
	}
	if feed, err := p.Home(ctx, ""); err != nil || len(feed.Sections) != 4 {
		t.Fatalf("home: %+v, %v", feed, err)
	}
	found, err := p.SearchAll(ctx, "road")
	if err != nil || len(found.Songs) != 1 || len(found.Playlists) != 1 {
		t.Fatalf("search: %+v, %v", found, err)
	}
	if next, err := p.Next(ctx, track, []string{track.VideoID}); err != nil || len(next) != 0 {
		t.Fatalf("next repeated a played song: %+v, %v", next, err)
	}

	stream, err := p.Resolve(ctx, track, model.QualityHigh)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing handed out may point at the server or carry its credentials.
	plain := strings.TrimSuffix(stream.URL, "?format=raw&rate=0") // all a stream address may ask
	for _, address := range []string{plain, *track.Thumbnail} {
		if !strings.HasPrefix(address, "http://127.0.0.1:") || strings.ContainsAny(address, "?&") {
			t.Fatalf("address leaves the provider: %s", address)
		}
	}
	if status, body := get(t, stream.URL); status != http.StatusOK || body != "audio" {
		t.Fatalf("stream: %d %q", status, body)
	}
	if status, body := get(t, stream.URL, "Range", "bytes=2-4"); status != http.StatusPartialContent || body != "dio" {
		t.Fatalf("seek: %d %q", status, body)
	}
	if status, _ := get(t, strings.Replace(stream.URL, p.secret, "guess", 1)); status != http.StatusNotFound {
		t.Fatalf("wrong secret: %d", status)
	}
	// A cover saved with a track still loads after a restart.
	p.Close()
	newProvider(t, server, kv)
	if status, _ := get(t, *track.Thumbnail); status != http.StatusOK {
		t.Fatalf("cover after restart: %d", status)
	}
}
