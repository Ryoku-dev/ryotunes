package queue

import (
	"context"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

// A mid-song failure reload replaces mpv's whole playlist, lookahead
// included. The recovery must prime the next row again, or the later EOF
// adopts a song mpv never queued and playback goes idle.
func TestPlayerFailureReloadReprimesLookahead(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "b", "c")
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	q.handlePlayerEvent(player.Event{Kind: player.Error, Message: "decoder exploded"})
	q.wg.Wait()
	prefetched, clears := transport.lookahead()
	if len(prefetched) != 2 || prefetched[1].URL != "https://stream/b" {
		t.Fatalf("prefetched=%v, want b primed again after the reload", prefetched)
	}
	if clears < 2 {
		t.Fatalf("clears=%d, want the re-prime to clear the replaced playlist", clears)
	}
	if q.primed == nil || q.primed.index != 1 {
		t.Fatalf("primed=%v, want b recorded again", q.primed)
	}
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if q.state.current != 1 || len(transport.loaded) != 2 {
		t.Fatalf("current=%d loads=%d, want the gapless handover to b", q.state.current, len(transport.loaded))
	}
}

// Rows after current can be reshuffled without a generation bump. Adoption
// must check the row still names the primed song, not just the index.
func TestAdoptPrimedRejectsReorderedRow(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "b", "c")
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	// what fillContinuation's shuffle does to the upcoming rows, mid-song
	q.mu.Lock()
	q.state.items[1], q.state.items[2] = q.state.items[2], q.state.items[1]
	q.mu.Unlock()
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if len(transport.loaded) != 2 || transport.loaded[1].URL != "https://stream/c" {
		t.Fatalf("loads=%v, want the row now at index 1 loaded instead of adopted", transport.loaded)
	}
	if q.state.current != 1 {
		t.Fatalf("current=%d, want the queue on the row it loaded", q.state.current)
	}
}

type playlistPageProvider struct {
	*fakeProvider
	page model.PlaylistTracksPage
}

func (p *playlistPageProvider) PlaylistMore(context.Context, string) (model.PlaylistTracksPage, error) {
	return p.page, nil
}

// A continuation page reshuffles the upcoming rows of a shuffled playlist.
// The lookahead must be re-primed so mpv does not start the old next song.
func TestFillContinuationReprimesShuffledNext(t *testing.T) {
	p := &playlistPageProvider{fakeProvider: &fakeProvider{}, page: model.PlaylistTracksPage{Items: tracks("e", "f")}}
	q, transport := testQueue(t, p.fakeProvider, &fakeHooks{})
	q.registry = provider.NewRegistry(p)
	q.state.items = tracks("a", "b", "c", "d")
	q.state.shuffleOrig = tracks("a", "b", "c", "d")
	q.state.current = 0
	source := "youtube:playlist:pl"
	q.state.sourceID = &source
	q.prime(context.Background(), q.generation)
	q.fillContinuation(context.Background(), q.generation, "token", false, nil)
	q.wg.Wait()
	prefetched, clears := transport.lookahead()
	if clears < 2 || len(prefetched) < 2 {
		t.Fatalf("clears=%d prefetched=%v, want the reshuffle to re-prime the lookahead", clears, prefetched)
	}
	if last := prefetched[len(prefetched)-1]; last.URL != "https://stream/"+q.state.items[1].VideoID {
		t.Fatalf("last prefetch %q, want the new next row %q", last.URL, q.state.items[1].VideoID)
	}
}

// Queued continuation rows insert at the play-next boundary and shift the
// primed index; the lookahead must follow the new next row.
func TestFillContinuationQueuedReprimes(t *testing.T) {
	p := &playlistPageProvider{fakeProvider: &fakeProvider{}, page: model.PlaylistTracksPage{Items: tracks("q1")}}
	q, transport := testQueue(t, p.fakeProvider, &fakeHooks{})
	q.registry = provider.NewRegistry(p)
	q.state.items = tracks("a", "b", "c")
	q.state.current = 0
	source := "youtube:playlist:pl"
	q.state.sourceID = &source
	q.prime(context.Background(), q.generation)
	q.fillContinuation(context.Background(), q.generation, "token", true, nil)
	q.wg.Wait()
	if q.state.items[1].VideoID != "q1" {
		t.Fatalf("items=%v, want q1 inserted at the boundary", ids(q.state.items))
	}
	prefetched, clears := transport.lookahead()
	if clears < 2 || len(prefetched) < 2 || prefetched[len(prefetched)-1].URL != "https://stream/q1" {
		t.Fatalf("clears=%d prefetched=%v, want q1 primed after the insert", clears, prefetched)
	}
}

type gatedProvider struct {
	*fakeProvider
	entered chan struct{}
	release chan struct{}
}

func (p *gatedProvider) Resolve(ctx context.Context, track model.Track, quality model.Quality) (model.Stream, error) {
	select {
	case p.entered <- struct{}{}:
	case <-ctx.Done():
		return model.Stream{}, ctx.Err()
	}
	select {
	case <-p.release:
	case <-ctx.Done():
		return model.Stream{}, ctx.Err()
	}
	return p.fakeProvider.Resolve(ctx, track, quality)
}

// Two primes of the same generation must not interleave: the second one
// clearing mpv's lookahead between the first one's prefetch and primed
// write leaves the queue believing in an entry mpv no longer holds.
func TestConcurrentPrimesSerialize(t *testing.T) {
	p := &gatedProvider{
		fakeProvider: &fakeProvider{},
		entered:      make(chan struct{}, 4),
		release:      make(chan struct{}),
	}
	q, transport := testQueue(t, p.fakeProvider, &fakeHooks{})
	q.registry = provider.NewRegistry(p)
	q.state.items = tracks("a", "b", "c")
	q.state.current = 0
	gen := q.generation
	q.start(func(ctx context.Context) { q.prime(ctx, gen) })
	<-p.entered // the first prime is resolving b
	q.start(func(ctx context.Context) { q.prime(ctx, gen) })
	select {
	case <-p.entered:
		t.Fatal("the second prime resolved while the first was still in flight")
	case <-time.After(100 * time.Millisecond):
	}
	close(p.release)
	q.wg.Wait()
	prefetched, clears := transport.lookahead()
	if clears != 2 || len(prefetched) != 2 || prefetched[1].URL != "https://stream/b" {
		t.Fatalf("clears=%d prefetched=%v, want one clear and one b prefetch per serialized prime", clears, prefetched)
	}
}

type loudnessProvider struct {
	*fakeProvider
	loudness map[string]float64
}

func (p *loudnessProvider) Resolve(ctx context.Context, track model.Track, quality model.Quality) (model.Stream, error) {
	stream, err := p.fakeProvider.Resolve(ctx, track, quality)
	if db, ok := p.loudness[track.VideoID]; ok {
		stream.LoudnessDB = &db
	}
	return stream, err
}

// The gapless start inherits the previous track's loudness gain in mpv's af
// chain; adoption must apply the primed stream's own measurement.
func TestGaplessAdoptionAppliesPrimedLoudness(t *testing.T) {
	p := &loudnessProvider{fakeProvider: &fakeProvider{}, loudness: map[string]float64{"a": -9, "b": -1}}
	q, transport := testQueue(t, p.fakeProvider, &fakeHooks{})
	q.registry = provider.NewRegistry(p)
	q.state.items = tracks("a", "b", "c")
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	if transport.loudness == nil || *transport.loudness != -9 {
		t.Fatalf("loudness=%v, want a's -9 while a plays", transport.loudness)
	}
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if q.state.current != 1 || len(transport.loaded) != 1 {
		t.Fatalf("current=%d loads=%d, want b adopted gaplessly", q.state.current, len(transport.loaded))
	}
	if transport.loudness == nil || *transport.loudness != -1 {
		t.Fatalf("loudness=%v, want b's -1 after the adoption", transport.loudness)
	}
}

// A Spotify stream can truncate mid-song; a lookahead behind it would start
// audibly on its own before the retry reloads. It gets no lookahead.
func TestNoLookaheadBehindSpotifyCurrent(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.registry = provider.NewRegistry(&fakeProvider{}, &fakeProvider{id: model.ProviderSpotify})
	q.state.items = tracks("spotify:track:aaa", "b")
	q.state.current = 0
	q.prime(context.Background(), q.generation)
	prefetched, clears := transport.lookahead()
	if clears != 1 || len(prefetched) != 0 || q.primed != nil {
		t.Fatalf("clears=%d prefetched=%d primed=%v, want no lookahead behind a Spotify stream", clears, len(prefetched), q.primed)
	}
}

// The EOF event carries mpv's last time-pos without the emit cadence. A
// stale q.position after a seek to the end must not fake a truncation.
func TestEarlyEOFUsesEventPosition(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.registry = provider.NewRegistry(&fakeProvider{}, &fakeProvider{id: model.ProviderSpotify})
	q.state.items = tracks("spotify:track:aaa", "b")
	q.state.current = 0
	q.position, q.duration = 60, 200
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile, Position: 199})
	q.wg.Wait()
	if q.state.current != 1 || len(transport.loaded) != 1 || transport.loaded[0].URL != "https://stream/b" {
		t.Fatalf("current=%d loads=%v, want the song treated as finished", q.state.current, transport.loaded)
	}
}

// Once the track's retry is spent an early EOF must take the normal advance
// path, so repeat-all still wraps instead of stopping with an error.
func TestSpentRetryEarlyEOFStillWraps(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.registry = provider.NewRegistry(&fakeProvider{}, &fakeProvider{id: model.ProviderSpotify})
	q.state.items = tracks("b", "spotify:track:aaa")
	q.state.current = 1
	q.state.repeat = model.RepeatAll
	q.retriedTrackID = "spotify:track:aaa"
	q.position, q.duration = 190, 200
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if transport.stopped {
		t.Fatal("playback stopped, want repeat-all to wrap to the first row")
	}
	if q.state.current != 0 || len(transport.loaded) != 1 || transport.loaded[0].URL != "https://stream/b" {
		t.Fatalf("current=%d loads=%v, want the wrap to row 0", q.state.current, transport.loaded)
	}
}

func TestLengthsAreReadFromTheirText(t *testing.T) {
	for text, want := range map[string]float64{"2:05": 125, "1:00:01": 3601, "": 0, "x": 0} {
		if got := seconds(&text); got != want {
			t.Errorf("seconds(%q) = %v", text, got)
		}
	}
}
