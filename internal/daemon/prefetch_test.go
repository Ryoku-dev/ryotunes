package daemon

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/lyrics"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/queue"
	"github.com/ryoku-dev/ryotunes/internal/store"
)

type prefetchTransport func(*http.Request) (*http.Response, error)

func (fn prefetchTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

type prefetchCache struct {
	mu    sync.Mutex
	put   map[string]*model.Lyrics
	calls int
}

func (cache *prefetchCache) GetLyrics(string, time.Time, time.Duration) (*model.Lyrics, bool, error) {
	return nil, false, nil
}

func (cache *prefetchCache) PutLyrics(videoID string, lyr *model.Lyrics, _ time.Time) error {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.put == nil {
		cache.put = make(map[string]*model.Lyrics)
	}
	cache.put[videoID] = lyr
	cache.calls++
	return nil
}

// prefetchApp is a daemon with a real store and a queue holding track, and an
// LRCLIB that answers every exact lookup and records its query.
func prefetchApp(t *testing.T, prefetch bool, track model.Track) (*App, *prefetchCache, func() []url.Values) {
	t.Helper()
	t.Setenv("RYOTUNES_LYRICS_ONLY", "")
	root := t.TempDir()
	st, err := store.Open(store.Dirs{
		Data: filepath.Join(root, "data"), Cache: filepath.Join(root, "cache"),
		Config: filepath.Join(root, "config"), State: filepath.Join(root, "state"), Runtime: filepath.Join(root, "run"),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if prefetch {
		if err := st.SetSetting(string(model.SettingLyricsPrefetch), "true"); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := json.Marshal(map[string]any{"items": []model.Track{track}, "current": 0, "repeat": model.RepeatOff})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.KV().Set("queue_json", string(saved)); err != nil {
		t.Fatal(err)
	}
	q, err := queue.New(queue.Options{
		Player: &ratingsTransport{events: make(chan player.Event)}, Registry: provider.NewRegistry(),
		Persist: queuePersist{kv: st.KV()},
		Log:     slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(q.Close)

	var mu sync.Mutex
	var queries []url.Values
	client := &http.Client{Transport: prefetchTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "lrclib.net" && request.URL.Path == "/api/get" {
			mu.Lock()
			queries = append(queries, request.URL.Query())
			mu.Unlock()
			body := `{"instrumental":false,"plainLyrics":"","syncedLyrics":"[00:01.00]words","duration":140,"trackName":"LEGACY","artistName":"PIXY"}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Status:     "404 Not Found",
			Header:     make(http.Header),
			Body:       http.NoBody,
		}, nil
	})}
	cache := &prefetchCache{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	app := &App{
		ctx:   ctx,
		Log:   slog.New(slog.DiscardHandler),
		Store: st,
		Queue: q,
		Lyrics: lyrics.New(lyrics.Options{
			Cache:      cache,
			HTTPClient: client,
			Settings:   provider.MapKV{string(model.SettingLyricsBoidu): "false"},
		}),
	}
	return app, cache, func() []url.Values {
		mu.Lock()
		defer mu.Unlock()
		return append([]url.Values(nil), queries...)
	}
}

func TestPrefetchLyricsFetchesOnNowPlaying(t *testing.T) {
	album := "LEGACY - Single"
	track := model.Track{VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Album: &album, Duration: new("2:20")}
	app, cache, queries := prefetchApp(t, true, track)

	app.prefetchLyrics(&model.PlaybackTrack{VideoID: track.VideoID, Title: track.Title, Artists: track.Artists, Duration: track.Duration})
	app.background.Wait()

	got := queries()
	if len(got) == 0 || got[0].Get("duration") != "140" || got[0].Get("album_name") != album {
		t.Fatalf("lrclib queries = %v, want duration 140 and album %q", got, album)
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.calls != 1 || cache.put["YjCBpTCgmjM"] == nil {
		t.Fatalf("cache writes = %d, put = %#v", cache.calls, cache.put)
	}
}

func TestPrefetchLyricsIsOffByDefault(t *testing.T) {
	track := model.Track{VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new("2:20")}
	app, cache, queries := prefetchApp(t, false, track)

	app.prefetchLyrics(&model.PlaybackTrack{VideoID: track.VideoID, Title: track.Title, Artists: track.Artists, Duration: track.Duration})
	app.background.Wait()

	if got := queries(); len(got) != 0 {
		t.Fatalf("lyrics looked up with the setting off: %v", got)
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.calls != 0 {
		t.Fatalf("cache writes = %d with the setting off", cache.calls)
	}
}

func TestParseClockDuration(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"2:20", 140, true},
		{" 1:02:03 ", 3723, true},
		{"0:30", 30, true},
		{"", 0, false},
		{"1", 0, false},
		{"1:2:3:4", 0, false},
		{"-1:20", 0, false},
		{"1:x", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseClockDuration(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseClockDuration(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
