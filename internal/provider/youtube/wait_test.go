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

	players.Store(0)
	if _, err := client.PlaybackPing(context.Background(), model.Track{VideoID: "second"}); err != nil {
		t.Fatal(err)
	}
	if players.Load() != 0 {
		t.Fatalf("yt-dlp stream still walked InnerTube for a playback ping: %d", players.Load())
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
