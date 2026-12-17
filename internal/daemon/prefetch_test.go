package daemon

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/lyrics"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/queue"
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

func TestPrefetchLyricsFetchesOnNowPlaying(t *testing.T) {
	t.Setenv("RYOTUNES_LYRICS_ONLY", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var durations []string
	client := &http.Client{Transport: prefetchTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "lrclib.net" && request.URL.Path == "/api/get" {
			mu.Lock()
			durations = append(durations, request.URL.Query().Get("duration"))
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
	service := lyrics.New(lyrics.Options{
		Cache:      cache,
		HTTPClient: client,
		Settings:   provider.MapKV{string(model.SettingLyricsBoidu): "false"},
	})
	app := &App{
		ctx:    ctx,
		Log:    slog.New(slog.DiscardHandler),
		Queue:  &queue.Queue{},
		Lyrics: service,
	}
	track := &model.PlaybackTrack{
		VideoID:  "YjCBpTCgmjM",
		Title:    "LEGACY",
		Artists:  "PIXY",
		Duration: new("2:20"),
	}

	app.prefetchLyrics(track)
	app.background.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(durations) == 0 || durations[0] != "140" {
		t.Fatalf("lrclib durations = %v, want [140]", durations)
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.calls != 1 || cache.put["YjCBpTCgmjM"] == nil {
		t.Fatalf("cache writes = %d, put = %#v", cache.calls, cache.put)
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
