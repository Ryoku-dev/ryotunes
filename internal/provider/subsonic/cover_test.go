package subsonic

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

func TestCoverRelayIsBounded(t *testing.T) {
	var mu sync.Mutex
	var running, peak int
	sizes := map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "getCoverArt.view") {
			io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
			return
		}
		id := r.URL.Query().Get("id")
		mu.Lock()
		sizes[id] = r.URL.Query().Get("size")
		running++
		peak = max(peak, running)
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
		switch id {
		case "declared":
			w.Header().Set("Content-Length", strconv.Itoa(coverBytes+1))
		case "undeclared":
			w.(http.Flusher).Flush()
			w.Write(make([]byte, coverBytes+1))
		default:
			io.WriteString(w, "jpeg")
		}
	}))
	defer server.Close()
	p := newProvider(t, server, baseprovider.MapKV{})
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	fetch := func(address string) (int, error) {
		resp, err := http.Get(address)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		_, err = io.ReadAll(resp.Body)
		return resp.StatusCode, err
	}

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if status, err := fetch(*p.coverURL("c" + strconv.Itoa(i)) + "?size=96"); err != nil || status != http.StatusOK {
				t.Errorf("cover %d: %d, %v", i, status, err)
			}
		}()
	}
	wg.Wait()
	if peak > coverSlots || sizes["c0"] != "96" {
		t.Errorf("peak %d, size %q", peak, sizes["c0"])
	}

	for _, query := range []string{"", "?size=5000", "?size=-1", "?size=x"} {
		if _, err := fetch(*p.coverURL("big") + query); err != nil || sizes["big"] != "600" {
			t.Errorf("%q asked for %q, %v", query, sizes["big"], err)
		}
	}
	if status, _ := fetch(*p.coverURL("declared")); status != http.StatusBadGateway {
		t.Errorf("declared oversize: %d", status)
	}
	if status, err := fetch(*p.coverURL("undeclared")); err == nil && status == http.StatusOK {
		t.Error("an oversized cover was passed on whole")
	}
	// A cover address from another server gets nothing from this one.
	other := strings.Replace(*p.coverURL("c0"), serverKey(server.URL), serverKey("https://other.example.com"), 1)
	if status, _ := fetch(other); status != http.StatusNotFound {
		t.Errorf("another server's cover: %d", status)
	}
}

// The address handed to the desktop opens its own cover and nothing else.
func TestPublicCoverHoldsNoKey(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/getCoverArt.view" {
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, "picture")
			return
		}
		io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
	}))
	t.Cleanup(server.Close)
	p := newProvider(t, server, nil)
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	public := p.PublicCover(*p.coverURL("c1"))
	if public == "" || strings.Contains(public, p.secret) {
		t.Fatalf("address %q", public)
	}
	if code, body := get(t, public); code != http.StatusOK || body != "picture" {
		t.Fatalf("its own cover: %d %q", code, body)
	}
	key := strings.Split(public, "/")[3]
	for _, address := range []string{
		strings.Replace(public, "/c1", "/c2", 1),
		strings.TrimSuffix(p.base, p.secret) + key + "/stream/" + serverKey(p.currentServer()) + "/s1",
	} {
		if code, _ := get(t, address); code != http.StatusNotFound {
			t.Fatalf("%s: status %d", address, code)
		}
	}
	for _, address := range []string{"", "https://example.com/a.png", p.streamURL("s1", false)} {
		if got := p.PublicCover(address); got != "" {
			t.Fatalf("%q gave %q", address, got)
		}
	}
}
