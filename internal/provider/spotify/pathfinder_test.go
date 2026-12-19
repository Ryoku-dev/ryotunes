package spotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var (
	pfHashA = strings.Repeat("a", 64)
	pfHashB = strings.Repeat("b", 64)
)

// pfRegistry stands up a local hash registry, points the provider at it and
// counts the requests it receives.
func pfRegistry(t *testing.T, answer func(r *http.Request) (int, string)) (*Spotify, *int64) {
	t.Helper()
	var calls int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&calls, 1)
		status, body := answer(r)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	previous := hashRegistryURL
	hashRegistryURL = server.URL + "/hashes"
	t.Cleanup(func() { hashRegistryURL = previous })
	return &Spotify{http: server.Client(), hashPath: filepath.Join(t.TempDir(), "pathfinder.json")}, &calls
}

func pfSeedCache(t *testing.T, p *Spotify, fetched time.Time, operations map[string]string) {
	t.Helper()
	body, err := json.Marshal(hashRegistry{Fetched: fetched.Unix(), Operations: operations})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.hashPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPathfinderHashRegistryMissingOperation(t *testing.T) {
	p, calls := pfRegistry(t, func(*http.Request) (int, string) {
		return 200, `{"operations":{"someOtherQuery":"` + pfHashB + `"}}`
	})
	want := defaultPathfinderHashes["getAlbum"]
	hash, fresh, err := p.pathfinderHash(context.Background(), "getAlbum", "")
	if err != nil || hash != want || !fresh {
		t.Fatalf("pathfinderHash = %q, %v, %v; want the built-in default %q", hash, fresh, err, want)
	}
	hash, _, err = p.pathfinderHash(context.Background(), "getAlbum", "")
	if err != nil || hash != want {
		t.Fatalf("second pathfinderHash = %q, %v; want the built-in default %q", hash, err, want)
	}
	if got := atomic.LoadInt64(calls); got != 1 {
		t.Fatalf("registry calls = %d, want 1: a fresh cache must not refetch", got)
	}
}

func TestPathfinderHashKeepsCachedOperation(t *testing.T) {
	p, _ := pfRegistry(t, func(*http.Request) (int, string) {
		return 200, `{"operations":{"someOtherQuery":"` + pfHashB + `"}}`
	})
	pfSeedCache(t, p, time.Now().Add(-25*time.Hour), map[string]string{"getAlbum": pfHashA})
	hash, fresh, err := p.pathfinderHash(context.Background(), "getAlbum", "")
	if err != nil || hash != pfHashA || !fresh {
		t.Fatalf("pathfinderHash = %q, %v, %v; want the cached hash %q", hash, fresh, err, pfHashA)
	}
	body, err := os.ReadFile(p.hashPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved hashRegistry
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Operations["getAlbum"] != pfHashA || saved.Operations["someOtherQuery"] != pfHashB {
		t.Fatalf("saved operations = %v; the merge must keep the cached hash and add the fetched one", saved.Operations)
	}
}

func TestPathfinderHashRegistryDown(t *testing.T) {
	down := func(*http.Request) (int, string) { return 500, "" }
	t.Run("cached hash", func(t *testing.T) {
		p, calls := pfRegistry(t, down)
		pfSeedCache(t, p, time.Now().Add(-25*time.Hour), map[string]string{"getAlbum": pfHashA})
		for range 2 {
			hash, fresh, err := p.pathfinderHash(context.Background(), "getAlbum", "")
			if err != nil || hash != pfHashA || fresh {
				t.Fatalf("pathfinderHash = %q, %v, %v; want the cached hash %q", hash, fresh, err, pfHashA)
			}
		}
		if got := atomic.LoadInt64(calls); got != 1 {
			t.Fatalf("registry calls = %d, want 1: a failed fetch backs off", got)
		}
	})
	t.Run("built-in default", func(t *testing.T) {
		p, calls := pfRegistry(t, down)
		want := defaultPathfinderHashes["getAlbum"]
		for range 2 {
			hash, fresh, err := p.pathfinderHash(context.Background(), "getAlbum", "")
			if err != nil || hash != want || fresh {
				t.Fatalf("pathfinderHash = %q, %v, %v; want the built-in default %q", hash, fresh, err, want)
			}
		}
		if got := atomic.LoadInt64(calls); got != 1 {
			t.Fatalf("registry calls = %d, want 1: a failed fetch backs off", got)
		}
	})
	t.Run("no hash at all", func(t *testing.T) {
		p, _ := pfRegistry(t, down)
		if _, _, err := p.pathfinderHash(context.Background(), "unknownQuery", ""); err == nil {
			t.Fatal("expected an error when no cache, registry or default has the operation")
		}
	})
}

func TestPathfinderHashStaleRetry(t *testing.T) {
	var staleSeen string
	p, _ := pfRegistry(t, func(r *http.Request) (int, string) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Client-Token") != "" {
			t.Error("the registry must never receive a token")
		}
		for key := range r.URL.Query() {
			if key != "stale" {
				t.Errorf("unexpected query parameter %q: only the stale hash may be sent", key)
			}
		}
		staleSeen = r.URL.Query().Get("stale")
		if staleSeen == pfHashA {
			return 200, `{"operations":{"getAlbum":"` + pfHashB + `"}}`
		}
		return 200, `{"operations":{"getAlbum":"` + pfHashA + `"}}`
	})
	hash, fresh, err := p.pathfinderHash(context.Background(), "getAlbum", "")
	if err != nil || hash != pfHashA || !fresh {
		t.Fatalf("pathfinderHash = %q, %v, %v; want %q", hash, fresh, err, pfHashA)
	}
	hash, fresh, err = p.pathfinderHash(context.Background(), "getAlbum", pfHashA)
	if err != nil || hash != pfHashB || !fresh {
		t.Fatalf("stale retry = %q, %v, %v; want the refreshed hash %q", hash, fresh, err, pfHashB)
	}
	if staleSeen != pfHashA {
		t.Fatalf("stale parameter = %q, want the failing hash %q", staleSeen, pfHashA)
	}
}

func TestPathfinderHashSkipsMalformedEntries(t *testing.T) {
	t.Run("partial answer", func(t *testing.T) {
		p, _ := pfRegistry(t, func(*http.Request) (int, string) {
			return 200, `{"operations":{"getAlbum":"not-a-hash","someOtherQuery":"` + pfHashB + `"}}`
		})
		hash, _, err := p.pathfinderHash(context.Background(), "getAlbum", "")
		if err != nil || hash != defaultPathfinderHashes["getAlbum"] {
			t.Fatalf("pathfinderHash = %q, %v; want the built-in default, not a rejection", hash, err)
		}
		if p.hashes.Operations["someOtherQuery"] != pfHashB {
			t.Fatalf("operations = %v; the valid entry must still be cached", p.hashes.Operations)
		}
	})
	t.Run("no valid entry", func(t *testing.T) {
		p, _ := pfRegistry(t, func(*http.Request) (int, string) {
			return 200, `{"operations":{"getAlbum":"not-a-hash"}}`
		})
		hash, fresh, err := p.pathfinderHash(context.Background(), "getAlbum", "")
		if err != nil || hash != defaultPathfinderHashes["getAlbum"] || fresh {
			t.Fatalf("pathfinderHash = %q, %v, %v; want the built-in default", hash, fresh, err)
		}
	})
}

func TestPathfinderHashRegistryOff(t *testing.T) {
	t.Setenv("RYOTUNES_SPOTIFY_HASH_REGISTRY", "off")
	answer := func(*http.Request) (int, string) {
		return 200, `{"operations":{"getAlbum":"` + pfHashB + `"}}`
	}
	t.Run("cached hash", func(t *testing.T) {
		p, calls := pfRegistry(t, answer)
		pfSeedCache(t, p, time.Now().Add(-25*time.Hour), map[string]string{"getAlbum": pfHashA})
		hash, _, err := p.pathfinderHash(context.Background(), "getAlbum", "")
		if err != nil || hash != pfHashA {
			t.Fatalf("pathfinderHash = %q, %v; want the cached hash %q", hash, err, pfHashA)
		}
		if got := atomic.LoadInt64(calls); got != 0 {
			t.Fatalf("registry calls = %d, want 0 while switched off", got)
		}
	})
	t.Run("built-in default", func(t *testing.T) {
		p, calls := pfRegistry(t, answer)
		hash, _, err := p.pathfinderHash(context.Background(), "getAlbum", "")
		if err != nil || hash != defaultPathfinderHashes["getAlbum"] {
			t.Fatalf("pathfinderHash = %q, %v; want the built-in default", hash, err)
		}
		if got := atomic.LoadInt64(calls); got != 0 {
			t.Fatalf("registry calls = %d, want 0 while switched off", got)
		}
	})
	t.Run("stale retry", func(t *testing.T) {
		p, calls := pfRegistry(t, answer)
		pfSeedCache(t, p, time.Now(), map[string]string{"getAlbum": pfHashA})
		hash, _, err := p.pathfinderHash(context.Background(), "getAlbum", pfHashA)
		if err != nil || hash != defaultPathfinderHashes["getAlbum"] {
			t.Fatalf("stale retry = %q, %v; want the built-in default without a fetch", hash, err)
		}
		if got := atomic.LoadInt64(calls); got != 0 {
			t.Fatalf("registry calls = %d, want 0 while switched off", got)
		}
	})
}

func TestPathfinderHashStaleRetryRegistryLacksOperation(t *testing.T) {
	p, _ := pfRegistry(t, func(*http.Request) (int, string) {
		return 200, `{"operations":{"someOtherQuery":"` + pfHashB + `"}}`
	})
	pfSeedCache(t, p, time.Now(), map[string]string{"getAlbum": pfHashA})
	want := defaultPathfinderHashes["getAlbum"]
	hash, fresh, err := p.pathfinderHash(context.Background(), "getAlbum", pfHashA)
	if err != nil || hash != want || !fresh {
		t.Fatalf("stale retry = %q, %v, %v; want the built-in default %q", hash, fresh, err, want)
	}
	body, err := os.ReadFile(p.hashPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved hashRegistry
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Operations["getAlbum"] == pfHashA {
		t.Fatal("the rejected hash must not be written back to the cache")
	}
}

func TestPathfinderHashStaleRetrySkipsStaleDefault(t *testing.T) {
	want := defaultPathfinderHashes["getAlbum"]
	p, _ := pfRegistry(t, func(*http.Request) (int, string) {
		return 200, `{"operations":{"someOtherQuery":"` + pfHashB + `"}}`
	})
	pfSeedCache(t, p, time.Now(), map[string]string{"getAlbum": want})
	if _, _, err := p.pathfinderHash(context.Background(), "getAlbum", want); err == nil {
		t.Fatal("expected an error when the cache and the default are both the rejected hash")
	}
}

func TestPathfinderHashStaleRetryRegistryDown(t *testing.T) {
	p, _ := pfRegistry(t, func(*http.Request) (int, string) { return 500, "" })
	pfSeedCache(t, p, time.Now().Add(-25*time.Hour), map[string]string{"getAlbum": pfHashA})
	want := defaultPathfinderHashes["getAlbum"]
	hash, fresh, err := p.pathfinderHash(context.Background(), "getAlbum", pfHashA)
	if err != nil || hash != want || fresh {
		t.Fatalf("stale retry = %q, %v, %v; want the built-in default %q", hash, fresh, err, want)
	}
}

func TestPathfinderQueryFreshHashRejectedTriesDefault(t *testing.T) {
	p, _ := pfRegistry(t, func(*http.Request) (int, string) {
		return 200, `{"operations":{"getAlbum":"` + pfHashB + `"}}`
	})
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Extensions struct {
				PersistedQuery struct {
					SHA256Hash string `json:"sha256Hash"`
				} `json:"persistedQuery"`
			} `json:"extensions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		hash := req.Extensions.PersistedQuery.SHA256Hash
		seen = append(seen, hash)
		if hash == defaultPathfinderHashes["getAlbum"] {
			_, _ = io.WriteString(w, `{"data":{"album":{"name":"ok"}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"errors":[{"message":"PersistedQueryNotFound"}]}`)
	}))
	t.Cleanup(server.Close)
	previous := pathfinderEndpoint
	pathfinderEndpoint = server.URL
	t.Cleanup(func() { pathfinderEndpoint = previous })
	p.http = server.Client()
	p.pathfinderToken = func(context.Context) (string, error) { return "token", nil }
	var target struct {
		Album struct {
			Name string `json:"name"`
		} `json:"album"`
	}
	if err := p.pathfinderQuery(context.Background(), nil, "getAlbum", map[string]any{}, &target); err != nil {
		t.Fatalf("pathfinderQuery = %v; want the built-in default to answer", err)
	}
	want := []string{pfHashB, defaultPathfinderHashes["getAlbum"]}
	if !slices.Equal(seen, want) {
		t.Fatalf("hashes tried = %v, want %v", seen, want)
	}
}

func TestPathfinderHashCancelledFetchDoesNotBackOff(t *testing.T) {
	release := make(chan struct{})
	p, calls := pfRegistry(t, func(*http.Request) (int, string) {
		<-release
		return 200, `{"operations":{"getAlbum":"` + pfHashB + `"}}`
	})
	pfSeedCache(t, p, time.Now().Add(-25*time.Hour), map[string]string{"getAlbum": pfHashA})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	hash, fresh, err := p.pathfinderHash(ctx, "getAlbum", "")
	if err != nil || hash != pfHashA || fresh {
		t.Fatalf("cancelled call = %q, %v, %v; want the cached hash %q", hash, fresh, err, pfHashA)
	}
	close(release)
	hash, fresh, err = p.pathfinderHash(context.Background(), "getAlbum", "")
	if err != nil || hash != pfHashB || !fresh {
		t.Fatalf("call after cancel = %q, %v, %v; want the fetched hash %q", hash, fresh, err, pfHashB)
	}
	if got := atomic.LoadInt64(calls); got != 2 {
		t.Fatalf("registry calls = %d, want 2: a cancelled caller must not back the registry off", got)
	}
}

func TestPathfinderHashFreshCacheSkipsRegistry(t *testing.T) {
	p, calls := pfRegistry(t, func(*http.Request) (int, string) {
		return 200, `{"operations":{}}`
	})
	pfSeedCache(t, p, time.Now(), map[string]string{"getAlbum": pfHashA})
	hash, fresh, err := p.pathfinderHash(context.Background(), "getAlbum", "")
	if err != nil || hash != pfHashA || fresh {
		t.Fatalf("pathfinderHash = %q, %v, %v; want the cached hash %q", hash, fresh, err, pfHashA)
	}
	if got := atomic.LoadInt64(calls); got != 0 {
		t.Fatalf("registry calls = %d, want 0: a fresh cache answers alone", got)
	}
}
