package youtube

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

func stubYTDLP(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "yt-dlp")
	script := "#!/bin/sh\nprintf '%s\\n' '{\"url\":\"https://example.invalid/audio\",\"acodec\":\"opus\",\"abr\":128}'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestResolvePrefersYTDLPAfterSignedInFallback(t *testing.T) {
	stubYTDLP(t)
	var players atomic.Int32
	httpClient := &http.Client{Transport: authRoundTripper(func(request *http.Request) (*http.Response, error) {
		if strings.Contains(request.URL.Path, "/player") {
			players.Add(1)
		}
		return jsonResponse(http.StatusOK, `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm you're not a bot"}}`), nil
	})}
	client, err := New(Options{
		KV:         provider.MapKV{"visitor_data": "visitor", cookieKey: "SAPISID=session"},
		HTTPClient: httpClient,
		Log:        slog.New(slog.DiscardHandler),
		DataDir:    t.TempDir(),
		Cookies:    &fakeCookieSource{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	if _, err := client.Resolve(context.Background(), model.Track{VideoID: "first"}, model.QualityHigh); err != nil {
		t.Fatal(err)
	}
	if players.Load() == 0 {
		t.Fatal("first resolve did not try InnerTube")
	}

	players.Store(0)
	if _, err := client.Resolve(context.Background(), model.Track{VideoID: "second"}, model.QualityHigh); err != nil {
		t.Fatal(err)
	}
	if players.Load() != 0 {
		t.Fatalf("second cold resolve still walked InnerTube: %d player calls", players.Load())
	}

	// The song still has to reach the account's history.
	players.Store(0)
	_, _ = client.PlaybackPing(context.Background(), model.Track{VideoID: "second"})
	if players.Load() == 0 {
		t.Fatal("a yt-dlp song no longer asks for its playback ping")
	}

	// yt-dlp breaks: the direct clients get their turn, and the preference ends.
	t.Setenv("PATH", t.TempDir())
	players.Store(0)
	_, _ = client.Resolve(context.Background(), model.Track{VideoID: "third"}, model.QualityHigh)
	if players.Load() == 0 {
		t.Fatal("yt-dlp failed and the direct clients were not tried")
	}
	if !client.ytdlpFirstUntil.IsZero() {
		t.Fatal("yt-dlp still goes first after it failed")
	}
}

func TestYTDLPFirstNeedsTheBotGateAndRunsOut(t *testing.T) {
	stubYTDLP(t)
	reason := `{"playabilityStatus":{"status":"ERROR","reason":"Video unavailable"}}`
	var players atomic.Int32
	client, err := New(Options{
		KV: provider.MapKV{"visitor_data": "visitor", cookieKey: "SAPISID=session"},
		HTTPClient: &http.Client{Transport: authRoundTripper(func(request *http.Request) (*http.Response, error) {
			if strings.Contains(request.URL.Path, "/player") {
				players.Add(1)
			}
			return jsonResponse(http.StatusOK, reason), nil
		})},
		Log:     slog.New(slog.DiscardHandler),
		DataDir: t.TempDir(),
		Cookies: &fakeCookieSource{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	if _, err := client.Resolve(context.Background(), model.Track{VideoID: "odd"}, model.QualityHigh); err != nil {
		t.Fatal(err)
	}
	if !client.ytdlpFirstUntil.IsZero() {
		t.Fatal("one odd song put yt-dlp first for every song")
	}

	client.ytdlpFirstUntil = time.Now().Add(-time.Second)
	players.Store(0)
	if _, err := client.Resolve(context.Background(), model.Track{VideoID: "later"}, model.QualityHigh); err != nil {
		t.Fatal(err)
	}
	if players.Load() == 0 {
		t.Fatal("yt-dlp still goes first after its time ran out")
	}
}

func TestSignedOutResolveStillTriesInnerTubeThenYTDLP(t *testing.T) {
	stubYTDLP(t)
	var players atomic.Int32
	httpClient := &http.Client{Transport: authRoundTripper(func(request *http.Request) (*http.Response, error) {
		if strings.Contains(request.URL.Path, "/player") {
			players.Add(1)
		}
		return jsonResponse(http.StatusOK, `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"Sign in to confirm you're not a bot"}}`), nil
	})}
	client, err := New(Options{
		KV:         provider.MapKV{"visitor_data": "visitor"},
		HTTPClient: httpClient,
		Log:        slog.New(slog.DiscardHandler),
		DataDir:    t.TempDir(),
		Cookies:    &fakeCookieSource{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	if _, err := client.Resolve(context.Background(), model.Track{VideoID: "anon"}, model.QualityHigh); err != nil {
		t.Fatal(err)
	}
	if players.Load() == 0 {
		t.Fatal("signed-out resolve skipped InnerTube")
	}
	players.Store(0)
	if _, err := client.Resolve(context.Background(), model.Track{VideoID: "anon-2"}, model.QualityHigh); err != nil {
		t.Fatal(err)
	}
	if players.Load() == 0 {
		t.Fatal("later signed-out resolve skipped InnerTube")
	}
}
