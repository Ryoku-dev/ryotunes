package subsonic

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

// statefulServer holds one playlist and offers form posts.
func statefulServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	songs := []string{"x", "y", "a", "b", "z"}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/rest/"), ".view")
		// the unsigned "are you there" ping is a plain GET
		if r.URL.RawQuery != "" || r.Method != http.MethodPost && method != "ping" {
			t.Errorf("%s put the token in the address", method)
		}
		if method == "stream" {
			w.Header().Set("Content-Type", "audio/flac")
			io.WriteString(w, "audio")
			return
		}
		mu.Lock()
		defer mu.Unlock()
		body := ""
		switch method {
		case "getOpenSubsonicExtensions":
			body = `,"openSubsonicExtensions":[{"name":"formPost","versions":[1]}]`
		case "getPlaylist":
			var rows []string
			for _, id := range songs {
				rows = append(rows, `{"id":"`+id+`"}`)
			}
			body = `,"playlist":{"id":"p1","entry":[` + strings.Join(rows, ",") + `]}`
		case "updatePlaylist":
			i, _ := strconv.Atoi(r.FormValue("songIndexToRemove"))
			songs = slices.Delete(songs, i, i+1)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"subsonic-response":{"status":"ok"`+body+`}}`)
	}))
	t.Cleanup(server.Close)
	return server, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(songs) }
}

func TestConcurrentRemovalsTakeTheChosenSongs(t *testing.T) {
	server, left := statefulServer(t)
	p := newProvider(t, server, nil)
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	for song, position := range map[string]string{"a": "2", "b": "3"} {
		wait.Go(func() {
			if err := p.RemoveFromPlaylist(context.Background(), p.id(playlistPrefix, "p1"), p.id(trackPrefix, flexID(song)), position); err != nil {
				t.Error(err)
			}
		})
	}
	wait.Wait()
	if got := left(); !slices.Equal(got, []string{"x", "y", "z"}) {
		t.Fatalf("left %v", got)
	}
}

func TestStreamSendsTheTokenInAForm(t *testing.T) {
	server, _ := statefulServer(t) // fails on any token in an address
	p := newProvider(t, server, nil)
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	if code, body := get(t, p.streamURL("s1", false)); code != http.StatusOK || body != "audio" {
		t.Fatalf("stream = %d %q", code, body)
	}
}

func TestIDsFromAnotherServerAreNotFound(t *testing.T) {
	server, _ := statefulServer(t)
	p := newProvider(t, server, nil)
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	other := trackPrefix + serverKey("https://elsewhere.example") + ":s1"
	// the queue removes what is not found, and keeps what only holds
	_, err := p.serverID(other, trackPrefix)
	if _, held := errors.AsType[*baseprovider.HoldError](err); !held || errors.Is(err, baseprovider.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestRefusalsHoldTheQueue(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
	}))
	t.Cleanup(server.Close)
	p := newProvider(t, server, nil)
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{401, 403, 429} {
		status = code
		_, err := p.api(context.Background(), "ping", nil)
		_, held := errors.AsType[*baseprovider.HoldError](err)
		if code == 429 && !errors.Is(err, baseprovider.ErrOffline) || code != 429 && !held {
			t.Errorf("%d = %v", code, err)
		}
	}
}

func TestANewMediaPortRewritesSavedCovers(t *testing.T) {
	kv := baseprovider.MapKV{}
	first, err := New(Options{KV: kv})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close() // still holding the port
	var from, to string
	second, err := New(Options{KV: kv, Moved: func(a, b string) error { from, to = a, b; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if from != first.base+"/" || to != second.base+"/" {
		t.Fatalf("moved %q to %q", from, to)
	}
}

// audioServer answers the API and serves stream however told to.
func audioServer(t *testing.T, stream http.HandlerFunc) *Provider {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/stream.view" {
			stream(w, r)
			return
		}
		io.WriteString(w, `{"subsonic-response":{"status":"ok","song":{"id":"s1","duration":"180","bitRate":"x","year":1999.5}}}`)
	}))
	t.Cleanup(server.Close)
	p := newProvider(t, server, nil)
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestACutStreamIsAnError(t *testing.T) {
	p := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/ogg")
		io.WriteString(w, "part")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	resp, err := http.Get(p.streamURL("s1", false))
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); err == nil {
		t.Fatal("a cut stream read as whole")
	}
}

func TestRefusedAudioHoldsTheNextResolve(t *testing.T) {
	p := audioServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	track := model.Track{VideoID: p.id(trackPrefix, "s1")}
	get(t, p.streamURL("s1", false))
	if _, err := p.Resolve(context.Background(), track, model.QualityHigh); !errors.Is(err, baseprovider.ErrOffline) {
		t.Fatalf("first resolve = %v", err)
	}
	// once only, so Play tries again; odd numbers in the answer are no error
	if _, err := p.Resolve(context.Background(), track, model.QualityHigh); err != nil {
		t.Fatalf("second resolve = %v", err)
	}
}

func TestStreamAddressNamesItsServer(t *testing.T) {
	p := audioServer(t, func(w http.ResponseWriter, _ *http.Request) { t.Error("asked the server") })
	other := strings.Replace(p.streamURL("s1", false), serverKey(*p.Status().Server), serverKey("https://elsewhere.example"), 1)
	if code, _ := get(t, other); code != http.StatusNotFound {
		t.Fatalf("status %d", code)
	}
}

func TestDownloadAddressEndsInAFixedWord(t *testing.T) {
	var asked string
	p := audioServer(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.FormValue("id") + " " + r.FormValue("format")
		w.Header().Set("Content-Type", "audio/flac")
	})
	address, err := p.DownloadURL(context.Background(), p.id(trackPrefix, "tr.1"))
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, address); code != http.StatusOK || asked != "tr.1 raw" || !strings.Contains(address, "/audio?") {
		t.Fatalf("%d %q %s", code, asked, address)
	}
}

func TestADownloadWithNoEndMarkerIsRefused(t *testing.T) {
	p := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		conn, buffer, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		io.WriteString(buffer, "HTTP/1.1 200 OK\r\nContent-Type: audio/flac\r\nConnection: close\r\n\r\npart")
		buffer.Flush()
		conn.Close()
	})
	address, err := p.DownloadURL(context.Background(), p.id(trackPrefix, "s1"))
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, address); code != http.StatusBadGateway {
		t.Fatalf("status %d", code)
	}
}

// Go unpacks gzip itself and then reports no length; that is not a cut file.
func TestACompressedDownloadIsAccepted(t *testing.T) {
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	io.WriteString(z, "audio")
	z.Close()
	p := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/flac")
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", strconv.Itoa(packed.Len()))
		w.Write(packed.Bytes())
	})
	address, err := p.DownloadURL(context.Background(), p.id(trackPrefix, "s1"))
	if err != nil {
		t.Fatal(err)
	}
	if code, body := get(t, address); code != http.StatusOK || body != "audio" {
		t.Fatalf("%d %q", code, body)
	}
}
