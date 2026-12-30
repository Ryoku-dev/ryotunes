package subsonic

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// A held song is served while it still arrives, and after the server is gone.
func TestAHeldSongSurvivesTheServer(t *testing.T) {
	rest := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/stream.view" {
			io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
			return
		}
		w.Header().Set("Content-Type", "audio/flac")
		w.Header().Set("Content-Length", "8")
		io.WriteString(w, "head")
		w.(http.Flusher).Flush()
		<-rest
		io.WriteString(w, "tail")
	}))
	p := newProvider(t, server, nil)
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	address := p.streamURL("s1", false)
	p.Fetch(model.Stream{URL: address})

	// asked while half is still to come
	resp, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	head := make([]byte, 4)
	if _, err := io.ReadFull(resp.Body, head); err != nil || string(head) != "head" {
		t.Fatalf("head = %q, %v", head, err)
	}
	close(rest)
	if tail, err := io.ReadAll(resp.Body); err != nil || string(tail) != "tail" {
		t.Fatalf("tail = %q, %v", tail, err)
	}

	server.Close()
	req, _ := http.NewRequest(http.MethodGet, address, nil)
	req.Header.Set("Range", "bytes=4-")
	again, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Body.Close()
	if body, _ := io.ReadAll(again.Body); again.StatusCode != http.StatusPartialContent || string(body) != "tail" {
		t.Fatalf("server gone: %d %q", again.StatusCode, body)
	}

	if err := p.SignOut(); err != nil {
		t.Fatal(err)
	}
	gone, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	gone.Body.Close()
	if gone.StatusCode != http.StatusNotFound {
		t.Fatalf("after sign-out: %d", gone.StatusCode)
	}
}

func TestAQueueEditKeepsTheSongBeingPlayed(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rest/stream.view" {
			io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
			return
		}
		w.Header().Set("Content-Type", "audio/flac")
		io.WriteString(w, "song")
	}))
	t.Cleanup(server.Close)
	p := newProvider(t, server, nil)
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	playing := p.streamURL("s1", false)
	p.Fetch(model.Stream{URL: playing})
	resp, err := http.Get(playing)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	for _, id := range []string{"s2", "s3", "s4", "s5"} {
		p.Fetch(model.Stream{URL: p.streamURL(id, false)})
	}
	p.keptMu.Lock()
	defer p.keptMu.Unlock()
	if len(p.kept) != keptSongs || !strings.Contains(p.kept[0].key, "/s1?") {
		t.Fatalf("held %d, first %q", len(p.kept), p.kept[0].key)
	}
}
