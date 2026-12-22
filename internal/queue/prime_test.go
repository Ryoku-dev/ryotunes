package queue

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

type cacheHooks struct {
	fakeHooks
	mu    sync.Mutex
	cache map[string]model.Stream
}

func (h *cacheHooks) StreamCacheGet(trackID string) (model.Stream, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	stream, ok := h.cache[trackID]
	return stream, ok
}

func (h *cacheHooks) StreamCachePut(trackID string, stream model.Stream) {
	h.mu.Lock()
	h.cache[trackID] = stream
	h.mu.Unlock()
}

// A prime resolves on the network without holding the queue or step locks, so
// a user edit must return at once even while that resolve is gated.
func TestRemoveFromQueueDoesNotWaitOnInflightPrime(t *testing.T) {
	p := &gatedProvider{fakeProvider: &fakeProvider{}, entered: make(chan struct{}, 4), release: make(chan struct{})}
	q, _ := testQueue(t, p.fakeProvider, &fakeHooks{})
	q.registry = provider.NewRegistry(p)
	q.state.items = tracks("a", "b", "c", "d")
	q.state.current = 0
	gen := q.generation
	q.start(func(ctx context.Context) { q.prime(ctx, gen) })
	<-p.entered // the prime is resolving b on the network
	done := make(chan struct{})
	go func() {
		_ = q.RemoveFromQueue(3)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("RemoveFromQueue blocked behind the in-flight prime's resolve")
	}
	close(p.release)
	q.wg.Wait()
}

type countedPageProvider struct {
	*fakeProvider
	pages int
}

func (p *countedPageProvider) PlaylistMore(_ context.Context, token string) (model.PlaylistTracksPage, error) {
	n, _ := strconv.Atoi(token)
	ids := make([]string, 20)
	for i := range ids {
		ids[i] = "p" + strconv.Itoa(n) + "_" + strconv.Itoa(i)
	}
	page := model.PlaylistTracksPage{Items: tracks(ids...)}
	if n+1 < p.pages {
		next := strconv.Itoa(n + 1)
		page.Continuation = &next
	}
	return page, nil
}

// Every shuffled continuation page used to re-prime, paying one network
// resolve per page. With nothing primed there is no stale lookahead to fix,
// so the pages must not resolve at all.
func TestShuffledContinuationDoesNotResolvePerPage(t *testing.T) {
	fp := &fakeProvider{}
	p := &countedPageProvider{fakeProvider: fp, pages: 30}
	q, _ := testQueue(t, fp, &fakeHooks{})
	q.registry = provider.NewRegistry(p)
	q.state.items = tracks("a", "b", "c", "d")
	q.state.shuffleOrig = tracks("a", "b", "c", "d")
	q.state.current = 0
	source := "youtube:playlist:pl"
	q.state.sourceID = &source
	q.fillContinuation(context.Background(), q.generation, "0", false, nil)
	q.wg.Wait()
	if got := fp.resolveCalls.Load(); got != 0 {
		t.Fatalf("resolves=%d for 30 shuffled pages, want no re-prime while nothing is primed", got)
	}
}

// When a reshuffle leaves the primed song still next (here a queued row the
// shuffle skips), the lookahead is still valid and must not be re-primed.
func TestShuffledContinuationKeepsPrimedNextRow(t *testing.T) {
	p := &playlistPageProvider{fakeProvider: &fakeProvider{}, page: model.PlaylistTracksPage{Items: tracks("e", "f")}}
	q, transport := testQueue(t, p.fakeProvider, &fakeHooks{})
	q.registry = provider.NewRegistry(p)
	queued := tracks("q1")
	queued[0].Queued = true
	q.state.items = append(tracks("a"), append(queued, tracks("b")...)...)
	q.state.shuffleOrig = cloneTracks(q.state.items)
	q.state.current = 0
	source := "youtube:playlist:pl"
	q.state.sourceID = &source
	q.prime(context.Background(), q.generation) // primes q1, the next row
	q.fillContinuation(context.Background(), q.generation, "token", false, nil)
	q.wg.Wait()
	prefetched, clears := transport.lookahead()
	if clears != 1 || len(prefetched) != 1 || prefetched[0].URL != "https://stream/q1" {
		t.Fatalf("clears=%d prefetched=%v, want the unchanged primed next row kept without a re-prime", clears, prefetched)
	}
}

// Playing a row primes the next one into the stream cache, so the following
// tap does not resolve that track again.
func TestPlayPrimesNextRowIntoStreamCache(t *testing.T) {
	p := &fakeProvider{}
	hooks := &cacheHooks{cache: map[string]model.Stream{}}
	q, _ := testQueue(t, p, &fakeHooks{})
	q.hooks = hooks
	q.state.items = tracks("a", "b", "c")
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	if _, ok := hooks.StreamCacheGet("b"); !ok {
		t.Fatal("next row was not written to the stream cache")
	}
	before := p.resolveCalls.Load()
	if err := q.PlayIndex(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	// a cache hit resolves only the new next row, c
	if p.resolveCalls.Load() != before+1 {
		t.Fatalf("next tap resolve calls %d -> %d, want one prime of the following row", before, p.resolveCalls.Load())
	}
}

// A restored queue is paused, so the next tap would miss the cache unless
// startup primes the upcoming row.
func TestRestorePrimesNextRowIntoStreamCache(t *testing.T) {
	raw, err := json.Marshal(savedQueue{Items: tracks("a", "b", "c"), Current: 0, PlayedFrom: 0, Repeat: model.RepeatOff})
	if err != nil {
		t.Fatal(err)
	}
	hooks := &cacheHooks{cache: map[string]model.Stream{}}
	p := &fakeProvider{}
	q, err := New(Options{
		Player:   newFakeTransport(),
		Registry: provider.NewRegistry(p),
		Persist:  mapPersist{queueJSONKey: string(raw)},
		Hooks:    hooks,
		Log:      slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(q.Close)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := hooks.StreamCacheGet("b"); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("restore did not cache the next row")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := hooks.StreamCacheGet("a"); ok {
		t.Fatal("restore cached the current row")
	}
}
