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
