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
