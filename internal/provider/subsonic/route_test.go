package subsonic

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestAlternativeAddressWhenTheMainOneIsDown(t *testing.T) {
	main, other := fakeServer(t), fakeServer(t)
	alternate := ""
	p, err := New(Options{Transport: main.Client().Transport, Settings: func() model.Settings { return model.Settings{SubsonicAltURL: alternate} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if err := signIn(t, p, main.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	alternate = other.URL
	s, _ := p.current()
	if got := p.address(context.Background(), s); got != main.URL {
		t.Fatalf("main server is up, chose %s", got)
	}
	id := p.id(trackPrefix, "s1")
	main.Close()
	p.forgetRoute()
	if _, err := p.api(context.Background(), "ping", nil); err != nil {
		t.Fatal(err)
	}
	if !p.onAlternate() {
		t.Fatal("did not move to the alternative address")
	}
	if p.id(trackPrefix, "s1") != id {
		t.Fatal("ids changed with the address")
	}
}

func TestPlainAlternativeNeedsTheSetting(t *testing.T) {
	main := fakeServer(t)
	p, err := New(Options{Transport: main.Client().Transport, Settings: func() model.Settings { return model.Settings{SubsonicAltURL: "http://elsewhere.example"} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if got := p.address(context.Background(), session{Server: "https://down.invalid"}); got != "https://down.invalid" {
		t.Fatalf("chose %s", got)
	}
}

func TestStreamAsksForTheChosenFormat(t *testing.T) {
	var asked []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/stream.view":
			asked = append(asked, r.FormValue("format")+"/"+r.FormValue("maxBitRate"))
			w.Header().Set("Content-Type", "audio/ogg")
		default:
			w.Write([]byte(`{"subsonic-response":{"status":"ok"}}`))
		}
	}))
	t.Cleanup(server.Close)
	format, limit := "raw", 320
	p, err := New(Options{Transport: server.Client().Transport, Settings: func() model.Settings { return model.Settings{SubsonicFormat: format, SubsonicBitrate: limit} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	get(t, p.streamURL("s1", false))
	get(t, p.streamURL("s1", true))
	format = "opus"
	get(t, p.streamURL("s1", false))
	address, _, _ := strings.Cut(p.streamURL("s1", false), "?")
	get(t, address+"?original=1")
	want := []string{"raw/", "/128", "opus/320", "raw/"}
	if len(asked) != len(want) {
		t.Fatalf("asked %v", asked)
	}
	for i := range want {
		if asked[i] != want[i] {
			t.Fatalf("asked %v, want %v", asked, want)
		}
	}
}

func TestAHungMainAddressIsLeft(t *testing.T) {
	stop := make(chan struct{})
	hung := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-stop }))
	t.Cleanup(hung.Close)
	t.Cleanup(func() { close(stop) })
	other := fakeServer(t)
	p, err := New(Options{Transport: hung.Client().Transport, Settings: func() model.Settings { return model.Settings{SubsonicAltURL: other.URL} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if got := p.address(context.Background(), session{Server: hung.URL}); got != other.URL {
		t.Fatalf("chose %s", got)
	}
}

func TestAStalledStreamIsDropped(t *testing.T) {
	stop := make(chan struct{})
	p := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/flac")
		io.WriteString(w, "part")
		w.(http.Flusher).Flush()
		<-stop
	})
	defer close(stop)
	p.stallWait = 100 * time.Millisecond
	p.settings = func() model.Settings { return model.Settings{SubsonicAltURL: "https://127.0.0.1:1"} }
	// the address answers when it is chosen, and no more after that
	var pings atomic.Int32
	through := p.http.Transport
	p.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/rest/ping.view") && pings.Add(1) > 1 {
			return nil, errors.New("gone")
		}
		return through.RoundTrip(r)
	})
	client := http.Client{Timeout: 5 * time.Second}
	start := time.Now()
	resp, err := client.Get(p.streamURL("s1", false))
	if err == nil {
		defer resp.Body.Close()
		_, err = io.ReadAll(resp.Body)
	}
	if err == nil || time.Since(start) > 4*time.Second {
		t.Fatalf("after %v: %v", time.Since(start), err)
	}
}

func TestAReadMovesToTheAlternativeAtOnce(t *testing.T) {
	main, other := fakeServer(t), fakeServer(t)
	p, err := New(Options{Transport: main.Client().Transport, Settings: func() model.Settings { return model.Settings{SubsonicAltURL: other.URL} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if err := signIn(t, p, main.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := p.api(context.Background(), "getPlaylists", nil); err != nil {
		t.Fatal(err)
	}
	main.Close() // the choice of the main address is still fresh
	if _, err := p.api(context.Background(), "getPlaylists", nil); err != nil {
		t.Fatal(err)
	}
}

func TestASlowServerIsNotDropped(t *testing.T) {
	p := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Header().Set("Content-Type", "audio/flac")
		io.WriteString(w, "late")
	})
	p.stallWait = 50 * time.Millisecond
	p.settings = func() model.Settings { return model.Settings{SubsonicAltURL: "https://127.0.0.1:1"} }
	if code, body := get(t, p.streamURL("s1", false)); code != http.StatusOK || body != "late" {
		t.Fatalf("%d %q", code, body)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestASingleAddressThatDoesNotAnswerIsNotAskedForATrack(t *testing.T) {
	var down atomic.Bool
	var streams atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/rest/stream.view":
			streams.Add(1)
			w.Header().Set("Content-Type", "audio/flac")
		case down.Load():
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.Write([]byte(`{"subsonic-response":{"status":"ok"}}`))
		}
	}))
	t.Cleanup(server.Close)
	p, err := New(Options{Transport: server.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	get := func() int {
		resp, err := http.Get(p.streamURL("s1", false))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := get(); got != http.StatusOK || streams.Load() != 1 {
		t.Fatalf("answering server: status %d, %d requests", got, streams.Load())
	}
	down.Store(true)
	if got := get(); got != http.StatusBadGateway || streams.Load() != 1 {
		t.Fatalf("silent server: status %d, %d requests", got, streams.Load())
	}
}

func TestOnlyASingleAddressIsPingedWithTheSignIn(t *testing.T) {
	for _, alternate := range []string{"", "https://127.0.0.1:1"} {
		var signed, unsigned atomic.Int32
		inner := fakeServer(t).Config.Handler
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/rest/ping.view" {
				if r.FormValue("t") != "" {
					signed.Add(1)
				} else {
					unsigned.Add(1)
				}
			}
			inner.ServeHTTP(w, r)
		}))
		t.Cleanup(server.Close)
		p, err := New(Options{Transport: server.Client().Transport, Settings: func() model.Settings { return model.Settings{SubsonicAltURL: alternate} }})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close() })
		if err := signIn(t, p, server.URL, testPassword); err != nil {
			t.Fatal(err)
		}
		signed.Store(0) // signing in pings too
		unsigned.Store(0)
		p.forgetRoute()
		stream, err := p.Resolve(context.Background(), model.Track{VideoID: p.id(trackPrefix, "s1")}, model.QualityHigh)
		if err != nil {
			t.Fatal(err)
		}
		if code, _ := get(t, stream.URL); code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
		if single := alternate == ""; single && (signed.Load() != 2 || unsigned.Load() != 0) || !single && (signed.Load() != 0 || unsigned.Load() == 0) {
			t.Errorf("alternative %q: %d signed pings, %d unsigned", alternate, signed.Load(), unsigned.Load())
		}
	}
}
