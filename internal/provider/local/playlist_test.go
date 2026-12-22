package local_test

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider/local"
	"github.com/ryoku-dev/ryotunes/internal/store"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

type singlePath struct {
	local.Index
	path string
}

func (s singlePath) HasLocalTrack(path string) (bool, error)     { return s.path == path, nil }
func (s singlePath) AllLocalTracks() ([]local.LocalTrack, error) { return nil, os.ErrInvalid }
func TestResolveLooksUpOnlyRequestedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audio.mp3")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := local.New(local.Options{Index: singlePath{path: path}})
	if err != nil {
		t.Fatal(err)
	}
	var q model.Quality
	if _, err := p.Resolve(t.Context(), model.Track{VideoID: local.SongID(path)}, q); err != nil {
		t.Fatal(err)
	}
}

func device(t *testing.T, probe string) *local.Provider {
	root := t.TempDir()
	st, err := store.Open(store.Dirs{Data: root + "/data", Cache: root + "/cache", Config: root + "/config", State: root + "/state", Runtime: root + "/run"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	p, err := local.New(local.Options{Index: st, FFProbe: probe})
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func TestConcurrentProbes(t *testing.T) {
	dir := t.TempDir()
	probe := dir + "/probe"
	// The first probe can only report duration after a second has started.
	if err := os.WriteFile(probe, []byte(`#!/bin/sh
cd "${0%/*}" || exit 1
if mkdir first 2>/dev/null; then
 for i in $(seq 100); do [ -f second ] && break; sleep .01; done
 [ -f second ] || exit 1
else
 touch second
fi
echo 60
`), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.mp3", "b.mp3"} {
		if err := os.WriteFile(dir+"/"+name, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := device(t, probe).AddFolder(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Songs) != 2 || lib.Songs[0].Duration == nil || lib.Songs[1].Duration == nil {
		t.Fatal("probes did not overlap")
	}
}

func TestSingleTrackAlbumContinuesLocally(t *testing.T) {
	p := device(t, "/bin/false")
	dir := t.TempDir()
	for _, album := range []string{"first", "second"} {
		if err := os.Mkdir(dir+"/"+album, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir+"/"+album+"/song.mp3", nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := p.AddFolder(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Next(t.Context(), lib.Songs[1], nil)
	if err != nil || len(got) != 1 || got[0].VideoID != lib.Songs[0].VideoID {
		t.Fatalf("next: %v %v", got, err)
	}
}

func TestFilePlaylists(t *testing.T) {
	ctx := t.Context()
	p := device(t, "/bin/false")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := filepath.Join(dir, "A #1.wav")
	b := filepath.Join(dir, "B.mp3")
	uri := (&url.URL{Scheme: "file", Path: a}).String()
	for _, path := range []string{a, b} {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, ext := range []string{"M3U", "m3u8", "m3up"} {
		if err := os.WriteFile(dir+"/Mix."+ext, []byte("\ufeff#EXTM3U\r\n#EXTINF:1,B\n.\\B.mp3\n"+uri+"\nhttps://example.org/B.mp3\n../B.mp3\nmissing.wav\n"+b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := p.AddFolder(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(lib)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct{ Playlists []model.BrowseItem }
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Playlists) != 3 || len(lib.Songs) != 2 {
		t.Fatalf("%d playlists, %d songs", len(wire.Playlists), len(lib.Songs))
	}
	for _, card := range wire.Playlists {
		if card.Title != "Mix" || model.ProviderOf(card.ID) != model.ProviderLocal {
			t.Fatal(card)
		}
		page, err := p.Playlist(ctx, card.ID, model.PlaylistSortDefault, false)
		if err != nil || page.Owned || len(page.Items) != 3 {
			t.Fatal(page, err)
		}
		for i, path := range []string{b, a, b} {
			if page.Items[i].VideoID != local.SongID(path) {
				t.Fatal(page.Items)
			}
		}
		var quality model.Quality
		stream, err := p.Resolve(ctx, page.Items[1], quality)
		if err != nil || stream.URL != uri {
			t.Fatal(stream, err)
		}
	}
	if _, err := p.RemoveFolder(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Playlist(ctx, wire.Playlists[0].ID, model.PlaylistSortDefault, false); err == nil {
		t.Fatal("stale playlist")
	}
}

type stopAfterFirst struct {
	local.Index
	stop  context.CancelFunc
	saved int
}

func (s *stopAfterFirst) UpsertLocalTrack(track local.LocalTrack) error {
	s.saved++
	s.stop()
	return s.Index.UpsertLocalTrack(track)
}

// A stopped scan of a large folder keeps the files it already read.
func TestStoppedScanKeepsProgress(t *testing.T) {
	root, music := t.TempDir(), t.TempDir()
	st, err := store.Open(store.Dirs{Data: root + "/data", Cache: root + "/cache", Config: root + "/config", State: root + "/state", Runtime: root + "/run"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for i := range 100 {
		if err := os.WriteFile(filepath.Join(music, fmt.Sprintf("%03d.mp3", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	index := &stopAfterFirst{Index: st, stop: cancel}
	p, err := local.New(local.Options{Index: index, FFProbe: "/bin/true"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddFolder(ctx, music); err == nil {
		t.Fatal("the scan was not stopped")
	}
	rows, err := st.AllLocalTracks()
	if err != nil || len(rows) == 0 || len(rows) == 100 {
		t.Fatalf("%d files saved (%v), want part of them", len(rows), err)
	}
}
