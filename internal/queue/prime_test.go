package queue

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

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
