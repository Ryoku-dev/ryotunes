package lyrics

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

func TestLrcRedFetchesTTMLByISRC(t *testing.T) {
	ttml := `<tt xmlns="http://www.w3.org/ns/ttml"><body><div><p begin="1.5s" end="3s">hello world</p></div></body></tt>`
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch {
		case request.URL.Host == "lrc.red" && request.URL.Path == "/search.json":
			body := `{"hits":[{"isrc":"USRC17607839","title":"LEGACY","artist":"PIXY","duration":140.0,"byModel":false}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		case request.URL.Host == "lrc.red" && request.URL.Path == "/s/USRC17607839.ttml":
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(ttml))}, nil
		default:
			t.Errorf("unexpected %s", request.URL)
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
		}
	})}
	service := New(Options{HTTPClient: client, Settings: provider.MapKV{string(model.SettingLyricsBoidu): "false"}})
	out, err := service.lrcRed(context.Background(), newQuery(Request{
		VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new(140.0),
	}))
	if err != nil || out.lyrics == nil || !out.lyrics.Synced || out.lyrics.Source != "lrc.red" {
		t.Fatalf("lrcRed = %#v, %v", out, err)
	}
	if got := out.lyrics.Lines[0].TimeMS; got == nil || *got != 1500 {
		t.Fatalf("time = %v, want 1500", got)
	}
}

func TestTier1TimedHitSkipsNetease(t *testing.T) {
	t.Setenv("RYOTUNES_LYRICS_ONLY", "")
	var netease atomic.Int32
	ttml := `<tt xmlns="http://www.w3.org/ns/ttml"><body><div><p begin="1s" end="2s">fast</p></div></body></tt>`
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Host {
		case "lrc.red":
			if request.URL.Path == "/search.json" {
				body := `{"hits":[{"isrc":"USRC17607839","title":"LEGACY","artist":"PIXY","duration":140.0}]}`
				return jsonResponse(body), nil
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(ttml))}, nil
		case "lrclib.net":
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
		case "music.163.com":
			netease.Add(1)
			return jsonResponse(`{"code":200,"result":{"songs":[]}}`), nil
		case "c.y.qq.com", "songsearch.kugou.com", "krcs.kugou.com", "lyrics.kugou.com", "lyrics-api.boidu.dev":
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
		default:
			t.Errorf("unexpected %s", request.URL)
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
		}
	})}
	service := New(Options{HTTPClient: client, Settings: provider.MapKV{string(model.SettingLyricsBoidu): "false"}})
	lyrics, err := service.Get(context.Background(), Request{
		VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new(140.0),
	})
	if err != nil || lyrics == nil || lyrics.Source != "lrc.red" {
		t.Fatalf("Get = %#v, %v", lyrics, err)
	}
	if netease.Load() != 0 {
		t.Fatalf("Netease called %d times; Tier1 should have short-circuited", netease.Load())
	}
}

func TestTier1HungProviderDoesNotBlockPastBudget(t *testing.T) {
	t.Setenv("RYOTUNES_LYRICS_ONLY", "")
	started := make(chan struct{})
	var once sync.Once
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		once.Do(func() { close(started) })
		if request.URL.Host == "lrc.red" && request.URL.Path == "/search.json" {
			select {
			case <-request.Context().Done():
				return nil, request.Context().Err()
			case <-time.After(30 * time.Second):
				return jsonResponse(`{"hits":[]}`), nil
			}
		}
		switch request.URL.Host {
		case "lrclib.net":
			body := `{"instrumental":false,"plainLyrics":"","syncedLyrics":"[00:01.00]from lrclib","duration":140,"trackName":"LEGACY","artistName":"PIXY"}`
			if request.URL.Path == "/api/search" {
				return jsonResponse(`[]`), nil
			}
			return jsonResponse(body), nil
		case "lyrics-api.boidu.dev", "music.163.com", "c.y.qq.com", "songsearch.kugou.com", "krcs.kugou.com", "lyrics.kugou.com", "lrc.red":
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
		default:
			t.Errorf("unexpected %s", request.URL)
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
		}
	})}
	service := New(Options{HTTPClient: client, Settings: provider.MapKV{string(model.SettingLyricsBoidu): "false"}})
	start := time.Now()
	lyrics, err := service.Get(context.Background(), Request{
		VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new(140.0),
	})
	elapsed := time.Since(start)
	<-started
	if err != nil || lyrics == nil || lyrics.Source != "LRCLIB" {
		t.Fatalf("Get = %#v, %v", lyrics, err)
	}
	if elapsed > 8*time.Second {
		t.Fatalf("elapsed %v; hung Tier1 peer should cancel within tier budget", elapsed)
	}
}

func TestTitleSimilarityExactAndUnrelated(t *testing.T) {
	if titleSimilarity("legacy", "legacy") != 1 {
		t.Fatal("exact")
	}
	near := titleSimilarity("shape of you", "shape of u")
	if near < lrcRedMinSimilarity {
		t.Fatalf("near = %v, want >= %v", near, lrcRedMinSimilarity)
	}
	if titleSimilarity("completely different", "legacy") >= lrcRedMinSimilarity {
		t.Fatal("unrelated titles must stay below gate")
	}
}

func jsonResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestLrcRedHonoursRetryAfter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var requests atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		requests.Add(1)
		if request.URL.Host != "lrc.red" {
			t.Errorf("unexpected %s", request.URL)
		}
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Status:     "429 Too Many Requests",
			Header:     http.Header{"Retry-After": {"7"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	})}
	service := New(Options{HTTPClient: client, Now: func() time.Time { return now }})
	req := newQuery(Request{VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new(140.0)})

	if _, err := service.lrcRed(context.Background(), req); err == nil {
		t.Fatal("want a rate limit error")
	}
	if !service.lrcRedCooling(context.Background()) {
		t.Fatal("lrc.red should be cooling down after a 429")
	}
	if got := service.lrcRedRetryAt; !got.Equal(now.Add(7 * time.Second)) {
		t.Fatalf("retryAt = %v, want %v", got, now.Add(7*time.Second))
	}
	if _, err := service.lrcRed(context.Background(), req); err == nil || requests.Load() != 1 {
		t.Fatalf("cooling call err=%v requests=%d", err, requests.Load())
	}

	now = now.Add(8 * time.Second)
	if service.lrcRedCooling(context.Background()) {
		t.Fatal("still cooling down after Retry-After elapsed")
	}
	if _, err := service.lrcRed(context.Background(), req); err == nil {
		t.Fatal("want a rate limit error after backoff")
	}
	if requests.Load() != 2 {
		t.Fatalf("requests after backoff = %d, want 2", requests.Load())
	}
}

func TestLrcRedFetchHonoursRetryAfter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/search.json" {
			return jsonResponse(`{"hits":[{"isrc":"USRC17607839","title":"LEGACY","artist":"PIXY","duration":140.0}]}`), nil
		}
		if request.URL.Path == "/s/USRC17607839.ttml" {
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Status:     "503 Service Unavailable",
				Header:     http.Header{"Retry-After": {"30"}},
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}
		t.Errorf("unexpected %s", request.URL)
		return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
	})}
	service := New(Options{HTTPClient: client, Now: func() time.Time { return now }})
	req := newQuery(Request{VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new(140.0)})

	if _, err := service.lrcRed(context.Background(), req); err == nil {
		t.Fatal("want a 503 error")
	}
	if got := service.lrcRedRetryAt; !got.Equal(now.Add(30 * time.Second)) {
		t.Fatalf("retryAt = %v, want %v", got, now.Add(30*time.Second))
	}
}

func TestRetryAfterDuration(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	cases := []struct{ header, want string }{
		{"", ""},
		{"5", "5s"},
		{"0", ""},
		{"-2", ""},
		{"not-a-date", ""},
		{now.Add(90 * time.Second).Format(http.TimeFormat), "1m30s"},
		{now.Add(-time.Minute).Format(http.TimeFormat), ""},
	}
	for _, tc := range cases {
		got := retryAfterDuration(http.Header{"Retry-After": {tc.header}}, now)
		if tc.want == "" {
			if got != nil {
				t.Fatalf("Retry-After %q = %v, want nil", tc.header, *got)
			}
			continue
		}
		if got == nil || got.String() != tc.want {
			t.Fatalf("Retry-After %q = %v, want %s", tc.header, got, tc.want)
		}
	}
}

func TestSlowSourcesDoNotCacheAMiss(t *testing.T) {
	t.Setenv("RYOTUNES_LYRICS_ONLY", "")
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "lrclib.net" && request.URL.Path == "/api/get" {
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
		}
		if request.URL.Host == "lrc.red" {
			return jsonResponse(`{"hits":[]}`), nil
		}
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}
	cache := &fakeCache{records: make(map[string]cacheRecord)}
	service := New(Options{Cache: cache, HTTPClient: client, Settings: provider.MapKV{string(model.SettingLyricsBoidu): "false"}})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	lyrics, _ := service.Get(ctx, Request{
		VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new(140.0),
	})
	if lyrics != nil {
		t.Fatalf("lyrics = %#v, want none", lyrics)
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.putCalls != 0 {
		t.Fatalf("a lookup that ran out of time cached %d results; the slow sources never answered", cache.putCalls)
	}
}

func TestSourceCutOffByTier1LimitDoesNotCacheAMiss(t *testing.T) {
	t.Setenv("RYOTUNES_LYRICS_ONLY", "")
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch {
		case request.URL.Host == "lrclib.net" && request.URL.Path == "/api/get":
			<-request.Context().Done()
			return nil, request.Context().Err()
		case request.URL.Host == "lrclib.net":
			return jsonResponse(`[]`), nil
		case request.URL.Host == "lrc.red":
			return jsonResponse(`{"hits":[]}`), nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: http.NoBody}, nil
		}
	})}
	cache := &fakeCache{records: make(map[string]cacheRecord)}
	service := New(Options{Cache: cache, HTTPClient: client})
	lyrics, _ := service.Get(context.Background(), Request{
		VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new(140.0),
	})
	if lyrics != nil {
		t.Fatalf("lyrics = %#v, want none", lyrics)
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.putCalls != 0 {
		t.Fatalf("LRCLIB ran out of time yet the miss was cached %d times", cache.putCalls)
	}
}
