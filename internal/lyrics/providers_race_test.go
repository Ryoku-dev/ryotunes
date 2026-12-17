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

func TestLiriqoPrefersTTML(t *testing.T) {
	ttml := `<tt xmlns="http://www.w3.org/ns/ttml"><body><div><p begin="2s" end="4s">from liriqo</p></div></body></tt>`
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "api.liriqo-alfarrizi.my.id" {
			t.Errorf("unexpected %s", request.URL)
		}
		body := `{"primary":{"ttml":` + jsonQuote(ttml) + `,"lrc":"[00:01.00]ignored","plain":"ignored","provider":"apple","metadata":{"title":"LEGACY","artist":"PIXY","duration":140}},"tracks":[]}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	service := New(Options{HTTPClient: client})
	out, err := service.liriqo(context.Background(), newQuery(Request{
		VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new(140.0),
	}))
	if err != nil || out.lyrics == nil || !out.lyrics.Synced {
		t.Fatalf("liriqo = %#v, %v", out, err)
	}
	if out.lyrics.Source != "LiriQo · apple" {
		t.Fatalf("source = %q", out.lyrics.Source)
	}
	if got := out.lyrics.Lines[0].TimeMS; got == nil || *got != 2000 {
		t.Fatalf("time = %v", got)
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
		case "api.liriqo-alfarrizi.my.id":
			return jsonResponse(`{"primary":null,"tracks":[]}`), nil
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
		case "api.liriqo-alfarrizi.my.id", "lyrics-api.boidu.dev", "music.163.com", "c.y.qq.com", "songsearch.kugou.com", "krcs.kugou.com", "lyrics.kugou.com", "lrc.red":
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

func jsonQuote(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		switch r {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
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

func TestLiriqoUsesTimedCuesInMilliseconds(t *testing.T) {
	timed := `[{"text":"Why you so mad?","start":3296,"end":4155,"words":[{"text":"Why","start":3296,"end":3626}]}]`
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "api.liriqo-alfarrizi.my.id" {
			t.Errorf("unexpected %s", request.URL)
		}
		body := `{"primary":{"title":"LEGACY","artist":"PIXY","duration":140,"timed":` + timed + `,"plain":"ignored","provider":"apple"},"tracks":[]}`
		return jsonResponse(body), nil
	})}
	service := New(Options{HTTPClient: client})
	out, err := service.liriqo(context.Background(), newQuery(Request{
		VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new(140.0),
	}))
	if err != nil || out.lyrics == nil || !out.lyrics.Synced || len(out.lyrics.Lines) != 1 {
		t.Fatalf("liriqo = %#v, %v", out, err)
	}
	line := out.lyrics.Lines[0]
	if line.TimeMS == nil || *line.TimeMS != 3296 || line.EndTimeMS == nil || *line.EndTimeMS != 4155 {
		t.Fatalf("line timing = %v..%v, want 3296..4155", line.TimeMS, line.EndTimeMS)
	}
	if len(line.Words) != 1 || line.Words[0].StartMS != 3296 || line.Words[0].EndMS != 3626 {
		t.Fatalf("words = %#v", line.Words)
	}
}

func TestLiriqoFallsBackToLRCAndPlain(t *testing.T) {
	synced := liriqoBest(liriqoTrack{LRC: "[00:01.50]from lrc", Provider: "p"})
	if synced == nil || !synced.Synced || len(synced.Lines) != 1 || synced.Lines[0].TimeMS == nil || *synced.Lines[0].TimeMS != 1500 {
		t.Fatalf("LRC fallback = %#v", synced)
	}
	plain := liriqoBest(liriqoTrack{Plain: "first line\nsecond line", Provider: "p"})
	if plain == nil || plain.Synced || len(plain.Lines) != 2 || plain.Lines[1].Text != "second line" {
		t.Fatalf("plain fallback = %#v", plain)
	}
}

func TestLiriqoRejectsWrongSongEvenWithTimedCues(t *testing.T) {
	body := `{"primary":{"title":"Other Song","artist":"Another Artist","duration":300,"plain":"wrong lyrics","provider":"apple"},"tracks":[]}`
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(body), nil
	})}
	service := New(Options{HTTPClient: client})
	out, err := service.liriqo(context.Background(), newQuery(Request{
		VideoID: "YjCBpTCgmjM", Title: "LEGACY", Artists: "PIXY", Duration: new(140.0),
	}))
	if err != nil || out.lyrics != nil {
		t.Fatalf("liriqo = %#v, %v; want no lyrics for another song", out, err)
	}
}
