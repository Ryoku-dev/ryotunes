package subsonic

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestPingsKeepTheirConnection(t *testing.T) {
	var opened atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	p := &Provider{http: server.Client()}
	for range 5 {
		if !p.answers(context.Background(), server.URL, time.Second) {
			t.Fatal("no answer")
		}
	}
	if n := opened.Load(); n != 1 {
		t.Fatalf("%d connections for 5 pings", n)
	}
}

func TestHeldSongsGoToTheCacheDirectory(t *testing.T) {
	p := audioServer(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "fLaC\x00") })
	p.cacheDir = t.TempDir() + "/missing"
	p.Fetch(model.Stream{URL: p.streamURL("s1", false)})
	p.keptMu.Lock()
	held := len(p.kept)
	p.keptMu.Unlock()
	// a directory that is not there cannot hold it, which shows where it went
	if _, err := os.Stat(p.cacheDir); err == nil || held != 0 {
		t.Fatalf("held %d songs outside the cache directory", held)
	}
}
