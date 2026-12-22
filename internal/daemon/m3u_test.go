package daemon

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/provider/local"
	"github.com/ryoku-dev/ryotunes/internal/store"
)

type onlineEditor struct {
	provider.Provider
	provider.PlaylistEditor
	creates int
	id      model.Provider
}

func (*onlineEditor) Playlist(context.Context, string, model.PlaylistSort, bool) (model.PlaylistPage, error) {
	return model.PlaylistPage{}, provider.ErrUnsupported
}
func (o *onlineEditor) ID() model.Provider { return o.id }
func (*onlineEditor) Library(context.Context) (model.Library, error) {
	return model.Library{}, provider.ErrUnavailable
}
func (o *onlineEditor) CreatePlaylist(context.Context, string) (string, error) {
	o.creates++
	return "sc:playlist:1", nil
}

func TestM3URoundTrip(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	dirs := store.Dirs{Data: filepath.Join(root, "data"), Cache: filepath.Join(root, "cache"), Config: filepath.Join(root, "config"), State: filepath.Join(root, "state"), Runtime: filepath.Join(root, "run")}
	db, err := store.Open(dirs, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	device, err := local.New(local.Options{Index: db})
	if err != nil {
		t.Fatal(err)
	}
	a := &App{Store: db, Local: device, Bus: &bus.Fanout{}}
	red, blue := "/music/A/Disc/red.m4a", "/music/AB/blue.m4a"
	for _, path := range []string{red, blue} {
		if err := a.Store.UpsertLocalTrack(local.LocalTrack{Path: path, Title: "Song", Artist: "Artist"}); err != nil {
			t.Fatal(err)
		}
	}
	items := []model.Track{{VideoID: local.SongID(blue)}, {VideoID: local.SongID(red)}}
	for _, path := range []string{filepath.Join(root, "mix.m3u"), filepath.Join(root, "mix.m3u8")} {
		if ok, err := exportPlaylistFile(ctx, a, protocol.ExportPlaylistFileParams{Path: path, Items: items}); !ok || err != nil {
			t.Fatal(ok, err)
		}
		got, err := importPlaylistFile(ctx, a, protocol.PathParams{Path: path})
		if err != nil || len(got.Items) != 2 || got.Items[0].VideoID != items[0].VideoID || got.Items[1].VideoID != items[1].VideoID {
			t.Fatal(got, err)
		}
	}
}

func TestM3UImport(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	dirs := store.Dirs{Data: filepath.Join(root, "data"), Cache: filepath.Join(root, "cache"), Config: filepath.Join(root, "config"), State: filepath.Join(root, "state"), Runtime: filepath.Join(root, "run")}
	online := &onlineEditor{id: model.ProviderSoundCloud}
	open := func() *App {
		db, err := store.Open(dirs, nil)
		if err != nil {
			t.Fatal(err)
		}
		device, err := local.New(local.Options{Index: db})
		if err != nil {
			t.Fatal(err)
		}
		return &App{Store: db, Local: device, Bus: &bus.Fanout{}, provider: string(online.ID()), Providers: provider.NewRegistry(online, device)}
	}
	a := open()
	defer func() { a.Store.Close() }()
	for _, path := range []string{"/music/A/x.m4a", "/music/B/x.m4a"} {
		if err := a.Store.UpsertLocalTrack(local.LocalTrack{Path: path, Title: "Song", Artist: "Artist"}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(root, "Mix.M3U8")
	load := func(content string) (protocol.ImportPlaylistFileResult, error) {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return importPlaylistFile(ctx, a, protocol.PathParams{Path: path})
	}
	for _, bad := range []string{"x.m4a", "B/x.m4a\nmissing.mp3"} {
		if got, err := load(bad); err == nil || len(got.Items) != 0 {
			t.Fatal(got, err)
		}
	}
	got, err := load("B/x.m4a\nA/x.m4a\nB/x.m4a")
	if err != nil || got.Title != "Mix" || len(got.Items) != 2 || got.Items[0].VideoID != local.SongID("/music/B/x.m4a") || got.Items[1].Artists != "Artist" {
		t.Fatal(got, err)
	}
	params := got.CreateParams(path)
	id, err := createPlaylist(ctx, a, params)
	if err != nil || !strings.HasPrefix(string(id), model.LocalPlaylistPrefix) || online.creates != 0 {
		t.Fatal(id, err, online.creates)
	}
	for _, item := range got.Items {
		if added, err := addToLocalPlaylist(ctx, a, protocol.AddToLocalPlaylistParams{PlaylistID: string(id), Item: item}); err != nil || !added {
			t.Fatal(added, err)
		}
	}
	if err := a.Store.Close(); err != nil {
		t.Fatal(err)
	}
	a = open()
	page, err := getPlaylist(ctx, a, protocol.PlaylistParams{ID: string(id)})
	if err != nil || len(page.Items) != 2 || page.Items[0].VideoID != got.Items[0].VideoID {
		t.Error(page, err)
	}
	cards, err := getLibrary(ctx, a, protocol.Null{})
	if err != nil || len(cards) != 1 || cards[0].ID != string(id) {
		t.Error(cards, err)
	}
	offline := &onlineEditor{id: model.ProviderSpotify}
	a.provider, a.Providers = string(offline.ID()), provider.NewRegistry(offline, a.Local)
	cards, err = getLibrary(ctx, a, protocol.Null{})
	if err != nil || len(cards) != 1 || cards[0].ID != string(id) {
		t.Error("device playlist unavailable offline:", cards, err)
	}
}

func TestM3U(t *testing.T) {
	got, err := m3uNames([]byte("\ufeff#EXTM3U\r\n#EXTINF:2,One\r\nA/one.m4a\n.\\B\\two.mp3\n"))
	if err != nil || !slices.Equal(got, []string{"A/one.m4a", "B/two.mp3"}) {
		t.Fatal(got, err)
	}
	for _, s := range []string{"", "../a", "a/../x", `..\a`, "/a", `C:\a`, `\\server\x`, "http://x", "#eXt-X-VERSION:3\na", "x\x00y", "\xff", strings.Repeat("a\n", 5001), strings.Repeat("x", maxTransferBytes+1)} {
		if _, err := m3uNames([]byte(s)); err == nil {
			t.Errorf("accepted %.40q", s)
		}
	}
	for _, s := range []string{"list.m3u", "list.M3U8", "list.json"} {
		if path, err := transferPath(s); err != nil || path != s {
			t.Error(path, err)
		}
	}
	for _, invalid := range []string{"song.m4a", "", ".", "folder.m3u8/"} {
		if _, err := transferPath(invalid); err == nil {
			t.Errorf("allowed export destination %q", invalid)
		}
	}
	fifo := filepath.Join(t.TempDir(), "pipe.m3u8")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := importPlaylistFile(t.Context(), nil, protocol.PathParams{Path: fifo}); err == nil {
		t.Fatal("accepted FIFO")
	}
}

func TestM3UMatch(t *testing.T) {
	paths := []string{"/a/x.m4a", "/b/x.m4a"}
	if matchFile("/", paths, "x.m4a") != -1 || matchFile("/", paths, "b/x.m4a") != 1 || matchFile("/", paths, "absent") != -1 {
		t.Fatal("ambiguous or missing")
	}
	// the file beside the playlist wins over one deeper with the same name
	paths = []string{"/m/A/x.m4a", "/m/x.m4a"}
	if matchFile("/m", paths, "x.m4a") != 1 || matchFile("/m", paths, "A/x.m4a") != 0 {
		t.Fatal("the playlist's own folder was not tried first")
	}
}

func TestM3UExport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "set.m3u8")
	track := func(name string) model.Track { return model.Track{VideoID: local.SongID(filepath.Join(dir, name))} }
	p := protocol.ExportPlaylistFileParams{Path: path, Items: []model.Track{track("one.m4a"), track("A/two.mp3")}}
	ok, err := exportPlaylistFile(t.Context(), nil, p)
	const want = "#EXTM3U\none.m4a\nA/two.mp3\n"
	if err != nil || !ok {
		t.Fatal(err)
	}
	for _, items := range [][]model.Track{nil, {track("one.m4a"), {VideoID: "online"}}, {track("../A/x.m4a"), track("../B/x.m4a")}, {track("a\nb")}, {track("#comment")}, make([]model.Track, 5001)} {
		p.Items = items
		if _, err := exportPlaylistFile(t.Context(), nil, p); err == nil {
			t.Errorf("accepted invalid export (%d items)", len(items))
		}
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != want {
		t.Fatal(err, string(b))
	}
}

func TestJSONTransfer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "set")
	p := protocol.ExportPlaylistFileParams{Path: path, Title: " Mix ", Items: []model.Track{{VideoID: "yt123", Title: "Song", Artists: "Band", Queued: true}}}
	if _, err := exportPlaylistFile(t.Context(), nil, p); err != nil {
		t.Fatal(err)
	}
	p.Items[0].VideoID = local.SongID("/music/test.mp3")
	if _, err := exportPlaylistFile(t.Context(), nil, p); err == nil {
		t.Fatal("local path in JSON")
	}
	got, err := importPlaylistFile(t.Context(), nil, protocol.PathParams{Path: path + ".json"})
	if err != nil || got.Title != "Mix" || len(got.Items) != 1 || got.Items[0].VideoID != "yt123" || got.Items[0].Queued {
		t.Fatal(got, err)
	}
	if got.CreateParams(path).LocalOnly {
		t.Fatal("JSON forced local")
	}
	if err := os.Truncate(path+".json", maxTransferBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := importPlaylistFile(t.Context(), nil, protocol.PathParams{Path: path}); err == nil {
		t.Fatal("oversized JSON")
	}
}
