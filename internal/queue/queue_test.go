package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

type fakeTransport struct {
	events   chan player.Event
	loaded   []model.Stream
	startAt  float64
	seek     float64
	pos      float64
	paused   bool
	idle     bool
	stopped  bool
	loudness *float64
	// prefetched and clears record the lookahead commands prime sends; prime
	// runs on its own goroutine, so they are read through lookahead()
	lookaheadMu sync.Mutex
	prefetched  []model.Stream
	refuse      bool
	clears      int
	// onLoad runs inside Load, like mpv opening the file before the next command lands
	onLoad func()
}

func newFakeTransport() *fakeTransport {
	return &fakeTransport{events: make(chan player.Event, 8), idle: true, paused: true}
}
func (f *fakeTransport) Load(_ context.Context, stream model.Stream, startAt float64, paused bool) error {
	f.startAt = startAt
	f.loaded = append(f.loaded, stream)
	f.paused, f.idle = paused, false
	if f.onLoad != nil {
		f.onLoad()
	}
	return nil
}
func (f *fakeTransport) Prefetch(s model.Stream) bool {
	f.lookaheadMu.Lock()
	f.prefetched = append(f.prefetched, s)
	f.lookaheadMu.Unlock()
	return !f.refuse
}
func (f *fakeTransport) ClearLookahead() {
	f.lookaheadMu.Lock()
	f.clears++
	f.lookaheadMu.Unlock()
}
func (f *fakeTransport) lookahead() ([]model.Stream, int) {
	f.lookaheadMu.Lock()
	defer f.lookaheadMu.Unlock()
	return append([]model.Stream(nil), f.prefetched...), f.clears
}
func (f *fakeTransport) Play() error                 { f.paused = false; return nil }
func (f *fakeTransport) Pause() error                { f.paused = true; return nil }
func (f *fakeTransport) TogglePause() error          { f.paused = !f.paused; return nil }
func (f *fakeTransport) Stop() error                 { f.stopped, f.idle = true, true; return nil }
func (f *fakeTransport) Seek(position float64) error { f.seek, f.pos = position, position; return nil }
func (f *fakeTransport) SetVolume(int) error         { return nil }
func (f *fakeTransport) SetLoudness(db *float64)     { f.loudness = db }
func (f *fakeTransport) Position() float64           { return f.pos }
func (f *fakeTransport) Duration() float64           { return 0 }
func (f *fakeTransport) Paused() bool                { return f.paused }
func (f *fakeTransport) Idle() bool                  { return f.idle }
func (f *fakeTransport) Events() <-chan player.Event { return f.events }

type playbackStartCall struct {
	track      model.Track
	playlistID string
}

type fakeHooks struct {
	autoplay       bool
	prevent        bool
	downloads      map[string]model.Stream
	cache          map[string]model.Stream
	downloadCalls  atomic.Int32
	playbackStarts chan playbackStartCall
	holdPlayback   chan struct{}
}

func (f *fakeHooks) DownloadedStream(trackID string) (model.Stream, bool) {
	f.downloadCalls.Add(1)
	stream, ok := f.downloads[trackID]
	return stream, ok
}
func (f *fakeHooks) OnPlayed(context.Context, model.Track) {}
func (f *fakeHooks) OnPlaybackStart(ctx context.Context, track model.Track, playlistID string) {
	if f.playbackStarts != nil {
		f.playbackStarts <- playbackStartCall{track: track, playlistID: playlistID}
	}
	if f.holdPlayback != nil {
		select {
		case <-f.holdPlayback:
		case <-ctx.Done():
		}
	}
}
func (f *fakeHooks) StreamCacheGet(trackID string) (model.Stream, bool) {
	stream, ok := f.cache[trackID]
	return stream, ok
}
func (f *fakeHooks) StreamCachePut(string, model.Stream) {}
func (f *fakeHooks) Quality() model.Quality              { return model.QualityAuto }
func (f *fakeHooks) Autoplay() bool                      { return f.autoplay }
func (f *fakeHooks) PreventDuplicates() bool             { return f.prevent }
func (f *fakeHooks) HealIdentity() bool                  { return false }

type fakeProvider struct {
	id            model.Provider
	next          []model.Track
	nextCalls     atomic.Int32
	resolveCalls  atomic.Int32
	resolveErr    error
	failIDs       map[string]error
	nextStarted   chan struct{}
	nextSeed      chan string
	spotifyStatus *model.SpotifyStatus
	blockNext     bool
	nextRelease   chan struct{}
	playlistMore  []model.Track
}

func (f *fakeProvider) ID() model.Provider {
	if f.id == "" {
		return model.ProviderYouTube
	}
	return f.id
}
func (f *fakeProvider) Capabilities() provider.Capabilities              { return provider.Capabilities{} }
func (f *fakeProvider) Home(context.Context, string) (model.Feed, error) { return model.Feed{}, nil }
func (f *fakeProvider) HomeMore(context.Context, string) (model.Feed, error) {
	return model.Feed{}, nil
}
func (f *fakeProvider) Search(context.Context, string, model.SearchKind) (model.SearchPage, error) {
	return model.SearchPage{}, nil
}
func (f *fakeProvider) SearchMore(context.Context, string) (model.SearchPage, error) {
	return model.SearchPage{}, nil
}
func (f *fakeProvider) SearchAll(context.Context, string) (model.SearchAll, error) {
	return model.SearchAll{}, nil
}
func (f *fakeProvider) SearchAllMore(context.Context, string) (model.SearchAll, error) {
	return model.SearchAll{}, nil
}
func (f *fakeProvider) SearchCards(context.Context, string, string) (model.CardsPage, error) {
	return model.CardsPage{}, nil
}
func (f *fakeProvider) SearchCardsMore(context.Context, string) (model.CardsPage, error) {
	return model.CardsPage{}, nil
}
func (f *fakeProvider) Suggest(context.Context, string) ([]string, error) { return nil, nil }
func (f *fakeProvider) Album(context.Context, string) (model.AlbumPage, error) {
	return model.AlbumPage{}, nil
}
func (f *fakeProvider) Artist(context.Context, string) (model.ArtistPage, error) {
	return model.ArtistPage{}, nil
}
func (f *fakeProvider) Playlist(context.Context, string, model.PlaylistSort, bool) (model.PlaylistPage, error) {
	return model.PlaylistPage{}, nil
}
func (f *fakeProvider) PlaylistMore(context.Context, string) (model.PlaylistTracksPage, error) {
	return model.PlaylistTracksPage{Items: f.playlistMore}, nil
}
func (f *fakeProvider) Library(context.Context) (model.Library, error) { return model.Library{}, nil }
func (f *fakeProvider) Resolve(_ context.Context, track model.Track, _ model.Quality) (model.Stream, error) {
	f.resolveCalls.Add(1)
	if f.resolveErr != nil {
		return model.Stream{}, f.resolveErr
	}
	if err := f.failIDs[track.VideoID]; err != nil {
		return model.Stream{}, err
	}
	return model.Stream{URL: "https://stream/" + track.VideoID}, nil
}
func (f *fakeProvider) Next(ctx context.Context, seed model.Track, _ []string) ([]model.Track, error) {
	f.nextCalls.Add(1)
	if f.blockNext {
		if f.nextSeed != nil {
			select {
			case f.nextSeed <- seed.VideoID:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if f.nextStarted != nil {
			close(f.nextStarted)
		}
		if f.nextRelease != nil {
			select {
			case <-f.nextRelease:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return cloneTracks(f.next), nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return cloneTracks(f.next), nil
}
func (f *fakeProvider) Account(context.Context) (model.Account, error) { return model.Account{}, nil }
func (f *fakeProvider) Status() model.SpotifyStatus {
	if f.spotifyStatus != nil {
		return *f.spotifyStatus
	}
	return model.SpotifyStatus{}
}

func testQueue(t *testing.T, p *fakeProvider, hooks *fakeHooks) (*Queue, *fakeTransport) {
	t.Helper()
	transport := newFakeTransport()
	ctx, cancel := context.WithCancel(context.Background())
	q := &Queue{
		player: transport, registry: provider.NewRegistry(p), hooks: hooks, bus: bus.Discard, log: slog.Default(),
		rng: rand.New(rand.NewPCG(1, 2)), now: time.Now, volume: 100,
		state: state{repeat: model.RepeatOff}, ctx: ctx, cancel: cancel, closed: make(chan struct{}),
	}
	t.Cleanup(q.Close)
	return q, transport
}

func tracks(ids ...string) []model.Track {
	out := make([]model.Track, len(ids))
	for i, id := range ids {
		out[i] = model.Track{VideoID: id, Title: id, Artists: "artist"}
	}
	return out
}

func ids(items []model.Track) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.VideoID
	}
	return out
}

func TestShuffleUnshuffleRestoresOrder(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "b", "c", "d", "e")
	q.state.current = 0
	original := ids(q.state.items)
	if !q.ToggleShuffle() {
		t.Fatal("shuffle did not turn on")
	}
	if q.ToggleShuffle() {
		t.Fatal("shuffle did not turn off")
	}
	if got := ids(q.state.items); !reflect.DeepEqual(got, original) {
		t.Fatalf("unshuffle = %v, want %v", got, original)
	}
}

// Shuffle on a collection with no row picked opens on a random song (issue
// 46: it always opened on the first one), and every other song stays ahead.
func TestShufflePlaylistOpensOnRandomSong(t *testing.T) {
	playlist := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	openers := map[string]bool{}
	for seed := range uint64(8) {
		q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
		q.rng = rand.New(rand.NewPCG(seed, seed+1))
		if err := q.PlayPlaylist(context.Background(), tracks(playlist...), nil, nil, nil, true, nil); err != nil {
			t.Fatal(err)
		}
		got := ids(q.state.items)
		if q.state.current != 0 || q.state.playedFrom != 0 {
			t.Fatalf("seed %d: opener at %d (played from %d), want 0", seed, q.state.current, q.state.playedFrom)
		}
		if sorted := slices.Sorted(slices.Values(got)); !reflect.DeepEqual(sorted, playlist) {
			t.Fatalf("seed %d: queue = %v, want every song once", seed, got)
		}
		if orig := ids(q.state.shuffleOrig); !reflect.DeepEqual(orig, playlist) {
			t.Fatalf("seed %d: unshuffled order = %v, want %v", seed, orig, playlist)
		}
		openers[got[0]] = true
	}
	if len(openers) < 3 {
		t.Fatalf("openers over 8 seeds = %v, want a random song, not always the same one", openers)
	}

	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	start := 5
	if err := q.PlayPlaylist(context.Background(), tracks(playlist...), &start, nil, nil, true, nil); err != nil {
		t.Fatal(err)
	}
	if got := q.state.items[q.state.current].VideoID; got != "f" {
		t.Fatalf("shuffle from a picked row opened on %q, want f", got)
	}

	q, _ = testQueue(t, &fakeProvider{}, &fakeHooks{})
	if err := q.PlayPlaylist(context.Background(), []model.Track{{}, {VideoID: "x"}}, nil, nil, nil, true, nil); err != nil {
		t.Fatalf("shuffle past an unplayable first row: %v", err)
	}
	if got := ids(q.state.items); !reflect.DeepEqual(got, []string{"x"}) {
		t.Fatalf("queue = %v, want [x]", got)
	}
}

func TestRepeatIndexes(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "b")
	q.state.current = 1
	q.state.repeat = model.RepeatOff
	if _, ok := q.nextIndexLocked(false); ok {
		t.Fatal("repeat off wrapped")
	}
	q.state.repeat = model.RepeatAll
	if got, ok := q.nextIndexLocked(false); !ok || got != 0 {
		t.Fatalf("repeat all = %d, %v", got, ok)
	}
	q.state.repeat = model.RepeatOne
	if got, ok := q.nextIndexLocked(false); !ok || got != 1 {
		t.Fatalf("repeat one EOF = %d, %v", got, ok)
	}
	if got, ok := q.nextIndexLocked(true); !ok || got != 0 {
		t.Fatalf("manual next in repeat one = %d, %v", got, ok)
	}
}

func TestPrevRestartThreshold(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "b")
	q.state.current = 1
	transport.pos = previousRestart.Seconds()
	if err := q.Prev(context.Background()); err != nil {
		t.Fatal(err)
	}
	if transport.seek != 0 || q.state.current != 1 {
		t.Fatalf("seek=%v current=%d", transport.seek, q.state.current)
	}
}

func TestPreventDuplicatesMovesManualItem(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{prevent: true})
	q.state.items = tracks("current", "dup", "context")
	q.state.items[1].QueuedEnd = true
	if err := q.PlayNext(tracks("dup"), nil); err != nil {
		t.Fatal(err)
	}
	if got := ids(q.state.items); !reflect.DeepEqual(got, []string{"current", "dup", "context"}) {
		t.Fatalf("queue = %v", got)
	}
	if !q.state.items[1].Queued || q.state.items[1].QueuedEnd {
		t.Fatal("duplicate was not moved into play-next block")
	}
}

func TestStopAfterCurrentIsOneShot(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "b")
	q.SetStopAfterCurrent(true)
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	if q.stopAfterCurrent || !transport.stopped || q.state.current != 0 {
		t.Fatalf("armed=%v stopped=%v current=%d", q.stopAfterCurrent, transport.stopped, q.state.current)
	}
}

// A Spotify stream truncated mid-song reaches mpv as a normal EOF. The queue
// must re-resolve it and reload at the saved position, not skip the rest, and
// give up only after the second truncation of the same track.
func TestSpotifyEarlyEOFReloadsAtSavedPosition(t *testing.T) {
	p := &fakeProvider{}
	q, transport := testQueue(t, p, &fakeHooks{})
	q.registry = provider.NewRegistry(p, &fakeProvider{id: model.ProviderSpotify})
	q.state.items = tracks("spotify:track:aaa", "b")
	q.state.current = 0
	q.prime(context.Background(), q.generation)
	q.position, q.duration = 10, 200
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if len(transport.loaded) != 1 || transport.startAt != 10 || transport.loaded[0].URL != "https://stream/spotify:track:aaa" {
		t.Fatalf("loads=%v startAt=%v, want the Spotify row reloaded at 10", transport.loaded, transport.startAt)
	}
	if q.state.current != 0 {
		t.Fatalf("current=%d, want the interrupted track kept", q.state.current)
	}
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if q.state.current != 1 || len(transport.loaded) != 2 || transport.loaded[1].URL != "https://stream/b" {
		t.Fatalf("current=%d loads=%v, want the second truncation to move on", q.state.current, transport.loaded)
	}
}

func TestSpotifyFullEOFAdvances(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("spotify:track:aaa", "b")
	q.state.current = 0
	q.position, q.duration = 199, 200
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if q.state.current != 1 || len(transport.loaded) != 1 || transport.loaded[0].URL != "https://stream/b" {
		t.Fatalf("current=%d loads=%v, want the next row", q.state.current, transport.loaded)
	}
}

// mpv starts the primed lookahead itself at EOF; the queue must follow it
// without a second Load, which would reopen the song from zero.
func TestGaplessEOFAdoptsPrimedWithoutReload(t *testing.T) {
	hooks := &fakeHooks{playbackStarts: make(chan playbackStartCall, 4)}
	q, transport := testQueue(t, &fakeProvider{}, hooks)
	q.state.items = tracks("a", "b", "c")
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	prefetched, _ := transport.lookahead()
	if len(prefetched) != 1 || prefetched[0].URL != "https://stream/b" {
		t.Fatalf("prefetched=%v, want b primed", prefetched)
	}
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if len(transport.loaded) != 1 {
		t.Fatalf("loads=%v, want no reload of the gapless start", transport.loaded)
	}
	if q.state.current != 1 || q.position != 0 {
		t.Fatalf("current=%d position=%v, want b at 0", q.state.current, q.position)
	}
	if now := q.Playback().Now; now == nil || now.VideoID != "b" {
		t.Fatalf("now playing = %v, want b", now)
	}
	prefetched, _ = transport.lookahead()
	if len(prefetched) != 2 || prefetched[1].URL != "https://stream/c" {
		t.Fatalf("prefetched=%v, want c primed after the handover", prefetched)
	}
	q.handlePlayerEvent(player.Event{Kind: player.FileLoaded})
	q.wg.Wait()
	select {
	case call := <-hooks.playbackStarts:
		if call.track.VideoID != "b" {
			t.Fatalf("reported %q, want b", call.track.VideoID)
		}
	default:
		t.Fatal("the adopted track was never reported")
	}
}

func TestPrimeClearsLookaheadBeforeAppend(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "b")
	q.state.current = 0
	q.prime(context.Background(), q.generation)
	q.prime(context.Background(), q.generation)
	prefetched, clears := transport.lookahead()
	if clears != 2 || len(prefetched) != 2 {
		t.Fatalf("clears=%d prefetched=%d, want one clear before each append", clears, len(prefetched))
	}
}

func TestSpotifyNextClearsLookahead(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "spotify:track:x")
	q.state.current = 0
	q.prime(context.Background(), q.generation)
	prefetched, clears := transport.lookahead()
	if clears != 1 || len(prefetched) != 0 || q.primed != nil {
		t.Fatalf("clears=%d prefetched=%d primed=%v, want the stale lookahead dropped", clears, len(prefetched), q.primed)
	}
}

func TestQueueChangeDropsStaleLookahead(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "b", "c")
	q.state.current = 0
	q.prime(context.Background(), q.generation)
	if q.primed == nil {
		t.Fatal("b was not primed")
	}
	if err := q.RemoveFromQueue(2); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	if _, clears := transport.lookahead(); clears < 2 {
		t.Fatalf("clears=%d, want the removal and the re-prime to clear", clears)
	}
	if q.primed == nil || q.primed.index != 1 {
		t.Fatalf("primed=%v, want b primed again", q.primed)
	}
}

func TestRadioBeforeEnd(t *testing.T) {
	for _, manual := range []int{0, 1, 2} {
		t.Run(fmt.Sprintf("manual=%d", manual), func(t *testing.T) {
			p := &fakeProvider{blockNext: true, nextSeed: make(chan string, 2)}
			q, _ := testQueue(t, p, &fakeHooks{autoplay: true})
			q.state.items = tracks("old", "one", "two")[:1+manual]
			for i := 1; i <= manual; i++ {
				q.state.items[i].QueuedEnd = true
			}
			for _, id := range []string{"a", "b"} {
				var err error
				if id == "a" {
					err = q.Play(context.Background(), tracks(id)[0])
				} else {
					err = q.PlayPlaylist(context.Background(), tracks(id), nil, nil, nil, false, nil)
				}
				if err != nil {
					t.Fatal(err)
				}
				select {
				case seed := <-p.nextSeed:
					if seed != id {
						t.Fatalf("radio seed = %q, want %q", seed, id)
					}
				case <-time.After(time.Second):
					t.Fatalf("no radio for %q before EOF", id)
				}
			}
			q.Close()
			if got := p.nextCalls.Load(); got != 2 {
				t.Fatalf("%d radio requests for two starts", got)
			}
		})
	}
}

func TestPromoteSuggested(t *testing.T) {
	for _, prevent := range []bool{false, true} {
		t.Run(fmt.Sprintf("prevent=%t", prevent), func(t *testing.T) {
			q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{prevent: prevent})
			q.state.items = tracks("history", "now", "next", "manual", "a", "b")
			q.state.current = 1
			q.state.items[1].Autoplay = true
			q.state.items[2].Queued = true
			q.state.items[3].QueuedEnd = true
			q.state.items[4].Autoplay = true
			q.state.items[5].Autoplay = true
			suggestion := q.state.items[5]
			q.ToggleShuffle()
			if err := q.AddToQueue(context.Background(), []model.Track{suggestion}, nil, nil); err != nil {
				t.Fatal(err)
			}
			for _, shuffled := range []bool{true, false} {
				if !shuffled {
					q.ToggleShuffle()
				}
				got := q.Snapshot()
				if got.CurrentIndex != 1 || !reflect.DeepEqual(ids(got.Items), []string{"history", "now", "next", "manual", "b", "a"}) || !got.Items[1].Autoplay || !got.Items[4].QueuedEnd || got.Items[4].Autoplay || !got.Items[5].Autoplay {
					t.Fatalf("shuffled=%t: queue=%v at %d", shuffled, got.Items, got.CurrentIndex)
				}
			}
		})
	}
}

func TestAutoplayOnlyNearTail(t *testing.T) {
	p := &fakeProvider{next: tracks("e")}
	q, _ := testQueue(t, p, &fakeHooks{autoplay: true})
	q.state.items = tracks("a", "b", "c", "d")
	q.state.current = 0
	if got := q.extendAutoplay(context.Background()); got != 0 || p.nextCalls.Load() != 0 {
		t.Fatalf("far-tail extension = %d calls=%d", got, p.nextCalls.Load())
	}
	q.state.current = 2
	if got := q.extendAutoplay(context.Background()); got != 1 || p.nextCalls.Load() != 1 {
		t.Fatalf("near-tail extension = %d calls=%d", got, p.nextCalls.Load())
	}
}

func TestAutoplayOffDoesNotFetchOrAdvanceIntoRadio(t *testing.T) {
	p := &fakeProvider{next: tracks("unused")}
	q, transport := testQueue(t, p, &fakeHooks{})
	if err := q.Play(context.Background(), tracks("now")[0]); err != nil {
		t.Fatal(err)
	}
	q.mu.Lock()
	q.state.items = append(q.state.items, model.Track{VideoID: "radio", Autoplay: true})
	q.mu.Unlock()
	q.handleEOF(player.Event{Kind: player.EndOfFile})
	q.Close()
	if !transport.stopped || q.Snapshot().CurrentIndex != 0 || p.nextCalls.Load() != 0 {
		t.Fatal("autoplay off still continued into radio")
	}
}

func TestRadioDropsResultAfterAutoplayIsDisabled(t *testing.T) {
	p := &fakeProvider{next: tracks("unwanted"), blockNext: true, nextSeed: make(chan string, 1), nextRelease: make(chan struct{})}
	hooks := &fakeHooks{autoplay: true}
	q, _ := testQueue(t, p, hooks)
	q.state.items = tracks("now")
	done := make(chan int, 1)
	q.start(func(ctx context.Context) { done <- q.extendAutoplay(ctx) })
	select {
	case <-p.nextSeed:
	case <-time.After(time.Second):
		t.Fatal("radio did not start")
	}
	q.mu.Lock()
	hooks.autoplay = false
	q.mu.Unlock()
	close(p.nextRelease)
	select {
	case added := <-done:
		if added != 0 || len(q.Snapshot().Items) != 1 {
			t.Fatal("radio appended a late response after opting out")
		}
	case <-time.After(time.Second):
		t.Fatal("radio did not finish")
	}
}

func TestRadioAndContinuationDoNotDuplicateTracks(t *testing.T) {
	for _, radioFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("radioFirst=%t", radioFirst), func(t *testing.T) {
			p := &fakeProvider{next: tracks("now", "both", "suggestion", "suggestion"), playlistMore: tracks("both")}
			q, _ := testQueue(t, p, &fakeHooks{autoplay: true})
			q.state.items = tracks("now")
			q.ToggleShuffle()
			gen := q.generation
			fill := func() { q.fillContinuation(context.Background(), gen, "more", true, nil) }
			if !radioFirst {
				fill()
			}
			q.extendAutoplay(context.Background())
			if radioFirst {
				fill()
			}
			q.ToggleShuffle()
			got := q.Snapshot().Items
			if !reflect.DeepEqual(ids(got), []string{"now", "both", "suggestion"}) || !got[1].QueuedEnd || got[1].Autoplay || !got[2].Autoplay {
				t.Fatalf("queue = %v", got)
			}
		})
	}
}

func TestExtendQueueAppendsRecommendationsBeforePlaybackReachesTail(t *testing.T) {
	p := &fakeProvider{next: tracks("b", "e", "e", "f")}
	q, _ := testQueue(t, p, &fakeHooks{autoplay: true})
	q.state.items = tracks("a", "b", "c", "d")
	q.state.shuffleOrig = tracks("a", "c", "b", "d")
	if added, err := q.ExtendQueue(t.Context()); err != nil || added != 2 {
		t.Fatalf("added %d rows, want 2 unique recommendations", added)
	}
	snapshot := q.Snapshot()
	if got := ids(snapshot.Items); !reflect.DeepEqual(got, []string{"a", "b", "c", "d", "e", "f"}) || snapshot.CurrentIndex != 0 {
		t.Fatalf("queue = %v at %d, want unchanged playback order followed by e and f", got, snapshot.CurrentIndex)
	}
	if !snapshot.Items[4].Autoplay || !snapshot.Items[5].Autoplay {
		t.Fatal("the added rows are not marked as autoplay")
	}
}

func TestStopQueueHereKeepsPlaybackAndPreventsTailRefill(t *testing.T) {
	p := &fakeProvider{next: tracks("suggestion")}
	q, transport := testQueue(t, p, &fakeHooks{autoplay: true})
	q.persist = mapPersist{}
	q.state.items = tracks("a", "c", "b", "b", "d")
	q.state.shuffleOrig = tracks("a", "b", "b", "c", "d")
	q.state.repeat = model.RepeatAll
	if err := q.StopQueueHere(2, "outdated"); err == nil {
		t.Fatal("accepted an outdated queue row")
	}
	if err := q.StopQueueHere(2, "b"); err != nil {
		t.Fatal(err)
	}
	snapshot := q.Snapshot()
	if got := ids(snapshot.Items); !reflect.DeepEqual(got, []string{"a", "c", "b"}) || snapshot.CurrentIndex != 0 || transport.stopped {
		t.Fatalf("queue = %v at %d, stopped = %v", got, snapshot.CurrentIndex, transport.stopped)
	}
	q.ToggleShuffle()
	if got := ids(q.Snapshot().Items); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("unshuffling restored removed rows: %v", got)
	}
	q.mu.Lock()
	q.state.current = 2
	_, loops := q.nextIndexLocked(false)
	q.mu.Unlock()
	if loops {
		t.Fatal("repeat wrapped after the cutoff")
	}
	q.mu.Lock()
	q.state.repeat = model.RepeatOff
	q.mu.Unlock()
	if added, err := q.ExtendQueue(t.Context()); err != nil || added != 0 || p.nextCalls.Load() != 0 {
		t.Fatalf("extended a stopped queue: %d rows, %d fetches", added, p.nextCalls.Load())
	}
	restored := &Queue{persist: q.persist}
	restored.restore()
	if !restored.Snapshot().StopAtEnd {
		t.Fatal("restoring the queue lost the cutoff")
	}
}

func TestClearQueueFromHereWaitsForExplicitResume(t *testing.T) {
	p := &fakeProvider{next: tracks("d", "e")}
	q, _ := testQueue(t, p, &fakeHooks{autoplay: true})
	q.state.items = tracks("a", "b", "c")
	if err := q.ClearQueueFromHere(1, "b"); err != nil {
		t.Fatal(err)
	}
	if snapshot := q.Snapshot(); !reflect.DeepEqual(ids(snapshot.Items), []string{"a", "b"}) || snapshot.StopAtEnd {
		t.Fatalf("clear did not retain the selected row without stopping the queue: %+v", snapshot)
	}
	if added, err := q.ExtendQueue(t.Context()); err != nil || added != 0 || q.extendAutoplay(t.Context()) != 0 || p.nextCalls.Load() != 0 {
		t.Fatal("clear allowed a refill before explicit resume")
	}
	if got, err := q.ResumeQueue(t.Context()); err != nil || got != 2 {
		t.Fatalf("resume appended %d songs, want 2", got)
	}
	if got := ids(q.Snapshot().Items); !reflect.DeepEqual(got, []string{"a", "b", "d", "e"}) {
		t.Fatalf("resumed queue = %v", got)
	}
	if err := q.StopQueueHere(1, "b"); err != nil {
		t.Fatal(err)
	}
	if got, err := q.ResumeQueue(t.Context()); err != nil || got != 2 || q.Snapshot().StopAtEnd {
		t.Fatalf("resume after stop appended %d songs; stop still set = %v", got, q.Snapshot().StopAtEnd)
	}
}

type failingQueueNext struct{ *fakeProvider }

func (failingQueueNext) Next(context.Context, model.Track, []string) ([]model.Track, error) {
	return nil, provider.ErrOffline
}

func TestQueueRecommendationErrorsReachCallerAndKeepStopArmed(t *testing.T) {
	p := &fakeProvider{}
	q, _ := testQueue(t, p, &fakeHooks{autoplay: true})
	q.registry = provider.NewRegistry(failingQueueNext{p})
	q.state.items = tracks("a", "b")
	if _, err := q.ExtendQueue(t.Context()); !errors.Is(err, provider.ErrOffline) {
		t.Fatalf("fetch error = %v", err)
	}
	if err := q.StopQueueHere(0, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := q.ResumeQueue(t.Context()); !errors.Is(err, provider.ErrOffline) || !q.Snapshot().StopAtEnd {
		t.Fatalf("retry error = %v, cutoff armed = %v", err, q.Snapshot().StopAtEnd)
	}
}

func TestCloseCancelsAndJoinsBackgroundWork(t *testing.T) {
	p := &fakeProvider{blockNext: true, nextStarted: make(chan struct{})}
	q, _ := testQueue(t, p, &fakeHooks{autoplay: true})
	q.state.items = tracks("a")
	q.start(func(ctx context.Context) { q.extendAutoplay(ctx) })
	select {
	case <-p.nextStarted:
	case <-time.After(time.Second):
		t.Fatal("autoplay did not start")
	}
	done := make(chan struct{})
	go func() {
		q.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Close did not join cancelled autoplay")
	}
}

type mapPersist map[string]string

func (m mapPersist) Get(key string) (string, bool) { value, ok := m[key]; return value, ok }
func (m mapPersist) Set(key, value string) error   { m[key] = value; return nil }

func TestPlayWithoutAnIDKeepsTheQueue(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "b")
	q.state.current = 1
	if err := q.Play(context.Background(), model.Track{}); !errors.Is(err, errNothingToPlay) {
		t.Fatalf("Play(empty) error = %v, want %v", err, errNothingToPlay)
	}
	start := 1
	if err := q.PlayPlaylist(context.Background(), []model.Track{{VideoID: "x"}, {}}, &start, nil, nil, false, nil); !errors.Is(err, errNothingToPlay) {
		t.Fatalf("PlayPlaylist(start on empty) error = %v, want %v", err, errNothingToPlay)
	}
	if got := ids(q.state.items); !reflect.DeepEqual(got, []string{"a", "b"}) || q.state.current != 1 {
		t.Fatalf("queue = %v at %d, want [a b] at 1 untouched", got, q.state.current)
	}
}
func TestHandoffStartsAtPhonePosition(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	item := model.Track{VideoID: "abc123_DEF-", Title: "From phone"}
	if err := q.PlayAt(context.Background(), item, 32.725); err != nil {
		t.Fatal(err)
	}
	if transport.startAt != 32.725 || transport.seek != 0 || transport.paused || q.Playback().Position != 32.725 {
		t.Fatalf("position=%v transport=%+v", q.Playback(), transport)
	}
	if err := q.PlayAt(context.Background(), item, -1); err == nil {
		t.Fatal("accepted a negative position")
	}
	if err := q.Play(context.Background(), item); err != nil || transport.startAt != 0 {
		t.Fatal("handoff position leaked into next play")
	}
}

func TestPlayUsesDownloadedFileWithoutProviderResolution(t *testing.T) {
	provider := &fakeProvider{}
	loudness := -8.5
	hooks := &fakeHooks{
		downloads: map[string]model.Stream{"downloaded": {URL: "file:///music/downloaded.opus"}},
		cache:     map[string]model.Stream{"downloaded": {LoudnessDB: &loudness}},
	}
	q, transport := testQueue(t, provider, hooks)
	if err := q.Play(context.Background(), model.Track{VideoID: "downloaded", Title: "Saved"}); err != nil {
		t.Fatal(err)
	}
	if len(transport.loaded) != 1 || transport.loaded[0].URL != "file:///music/downloaded.opus" {
		t.Fatalf("loaded streams = %#v", transport.loaded)
	}
	if transport.loudness == nil || *transport.loudness != loudness {
		t.Fatalf("downloaded loudness = %v, want %v", transport.loudness, loudness)
	}
	if provider.resolveCalls.Load() != 0 {
		t.Fatalf("provider resolved %d times", provider.resolveCalls.Load())
	}
}

func TestProviderOwnedFileAndRemoteIDsSkipDownloadLookup(t *testing.T) {
	tests := []struct {
		name string
		id   string
		kind model.Provider
	}{
		{name: "local", id: "LOCAL:/music/track.flac", kind: model.ProviderLocal},
		{name: "radio", id: "RYOTUNES_RADIO:station", kind: model.ProviderRadio},
		{name: "Spotify", id: "spotify:track:123", kind: model.ProviderSpotify},
		{name: "TIDAL", id: "tidal:track:123", kind: model.ProviderTidal},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			hooks := &fakeHooks{downloads: map[string]model.Stream{
				test.id: {URL: "file:///wrong.opus"},
			}}
			q, transport := testQueue(t, &fakeProvider{id: test.kind}, hooks)
			if err := q.Play(context.Background(), model.Track{VideoID: test.id}); err != nil {
				t.Fatal(err)
			}
			if hooks.downloadCalls.Load() != 0 {
				t.Fatalf("download lookup calls = %d", hooks.downloadCalls.Load())
			}
			if got := transport.loaded[0].URL; got != "https://stream/"+test.id {
				t.Fatalf("loaded URL = %q", got)
			}
		})
	}
}

func TestMissingOnlyLocalTrackClearsNowPlaying(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{id: model.ProviderLocal, resolveErr: provider.ErrNotFound}, &fakeHooks{})
	var nowPlayingJSON []byte
	var paused bool
	q.bus = bus.SinkFunc(func(event string, data any) {
		switch event {
		case protocol.EventNowPlaying:
			nowPlayingJSON, _ = json.Marshal(data)
		case protocol.EventPlaybackState:
			paused = data == protocol.PlaybackStatePaused
		}
	})
	err := q.Play(context.Background(), model.Track{VideoID: "LOCAL:/missing.flac", Title: "Missing"})
	if !errors.Is(err, provider.ErrNotFound) {
		t.Fatalf("Play(missing local) error = %v", err)
	}
	if string(nowPlayingJSON) != "null" {
		t.Fatalf("now-playing event = %s, want null", nowPlayingJSON)
	}
	if !transport.stopped || !paused {
		t.Fatalf("transport stopped = %v, paused event = %v", transport.stopped, paused)
	}
	if snapshot := q.Snapshot(); len(snapshot.Items) != 0 {
		t.Fatalf("queue snapshot = %#v", snapshot)
	}
	if playback := q.Playback(); playback.Now != nil {
		t.Fatalf("playback snapshot = %#v", playback)
	}
}

func TestMissingLocalRowKeepsCurrentPlayback(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{id: model.ProviderLocal, resolveErr: provider.ErrNotFound}, &fakeHooks{})
	q.state.items = []model.Track{
		{VideoID: "LOCAL:/playing.flac", Title: "Playing"},
		{VideoID: "LOCAL:/missing.flac", Title: "Missing"},
	}
	q.state.current = 0
	q.playing = true
	transport.idle = false
	transport.paused = false
	var cleared bool
	q.bus = bus.SinkFunc(func(event string, data any) {
		if event == protocol.EventNowPlaying {
			raw, _ := json.Marshal(data)
			cleared = string(raw) == "null"
		}
	})
	err := q.PlayIndex(context.Background(), 1)
	if !errors.Is(err, provider.ErrNotFound) {
		t.Fatalf("PlayIndex(missing local) error = %v", err)
	}
	if transport.stopped || cleared {
		t.Fatalf("transport stopped = %v, now-playing cleared = %v", transport.stopped, cleared)
	}
	snapshot := q.Snapshot()
	if got := ids(snapshot.Items); !reflect.DeepEqual(got, []string{"LOCAL:/playing.flac"}) || snapshot.CurrentIndex != 0 {
		t.Fatalf("queue = %v at %d", got, snapshot.CurrentIndex)
	}
	if playback := q.Playback(); playback.Now == nil || playback.Now.VideoID != "LOCAL:/playing.flac" || playback.Paused {
		t.Fatalf("playback snapshot = %#v", playback)
	}
}

// fileLoaded is mpv opening the stream the queue just loaded.
func fileLoaded(q *Queue) { q.handlePlayerEvent(player.Event{Kind: player.FileLoaded}) }

func TestPlaybackStartReportsFreshCachedDownloadedAndReplayButNotPrefetch(t *testing.T) {
	starts := make(chan playbackStartCall, 8)
	hooks := &fakeHooks{
		cache: map[string]model.Stream{
			"cached": {URL: "https://cache/cached"},
		},
		downloads: map[string]model.Stream{
			"downloaded": {URL: "file:///music/downloaded.opus"},
		},
		playbackStarts: starts,
	}
	q, _ := testQueue(t, &fakeProvider{}, hooks)
	sourceID := "PLmix"
	if err := q.PlayPlaylist(context.Background(), tracks("fresh"), nil, &sourceID, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	fileLoaded(q)
	if got := waitPlaybackStart(t, starts); got.track.VideoID != "fresh" || got.playlistID != sourceID {
		t.Fatalf("fresh playback start = %#v", got)
	}

	q.PrefetchStream(context.Background(), model.Track{VideoID: "prefetch"})
	noPlaybackStart(t, starts)

	if err := q.Play(context.Background(), model.Track{VideoID: "cached"}); err != nil {
		t.Fatal(err)
	}
	fileLoaded(q)
	if got := waitPlaybackStart(t, starts); got.track.VideoID != "cached" {
		t.Fatalf("cached playback start = %#v", got)
	}
	if err := q.Play(context.Background(), model.Track{VideoID: "downloaded"}); err != nil {
		t.Fatal(err)
	}
	fileLoaded(q)
	if got := waitPlaybackStart(t, starts); got.track.VideoID != "downloaded" {
		t.Fatalf("downloaded playback start = %#v", got)
	}
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	fileLoaded(q)
	if got := waitPlaybackStart(t, starts); got.track.VideoID != "downloaded" {
		t.Fatalf("replayed playback start = %#v", got)
	}
	fileLoaded(q)
	noPlaybackStart(t, starts)
}

func TestPlaybackStartSkipsTracksThatNeverLoaded(t *testing.T) {
	starts := make(chan playbackStartCall, 8)
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{playbackStarts: starts})
	if err := q.PlayPlaylist(context.Background(), tracks("skipped", "kept"), nil, nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := q.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	fileLoaded(q)
	if got := waitPlaybackStart(t, starts); got.track.VideoID != "kept" {
		t.Fatalf("playback start = %#v, want only the track that loaded", got)
	}
	noPlaybackStart(t, starts)
}

func TestPlaybackStartWaitsUntilAPausedTrackPlays(t *testing.T) {
	starts := make(chan playbackStartCall, 8)
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{playbackStarts: starts})
	if err := q.Play(context.Background(), model.Track{VideoID: "paused"}); err != nil {
		t.Fatal(err)
	}
	if err := q.Pause(); err != nil {
		t.Fatal(err)
	}
	fileLoaded(q)
	noPlaybackStart(t, starts)

	if err := q.PlayTransport(context.Background()); err != nil {
		t.Fatal(err)
	}
	q.handlePlayerEvent(player.Event{Kind: player.PauseChanged})
	if got := waitPlaybackStart(t, starts); got.track.VideoID != "paused" {
		t.Fatalf("playback start = %#v", got)
	}
	q.handlePlayerEvent(player.Event{Kind: player.PauseChanged})
	noPlaybackStart(t, starts)
}

func TestQueuedRowsAreReportedOutsideThePlaylist(t *testing.T) {
	starts := make(chan playbackStartCall, 8)
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{playbackStarts: starts})
	sourceID := "PLmix"
	if err := q.PlayPlaylist(context.Background(), tracks("first", "second"), nil, &sourceID, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	fileLoaded(q)
	waitPlaybackStart(t, starts)
	if err := q.PlayNext(tracks("queued"), nil); err != nil {
		t.Fatal(err)
	}
	if err := q.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	fileLoaded(q)
	if got := waitPlaybackStart(t, starts); got.track.VideoID != "queued" || got.playlistID != "" {
		t.Fatalf("queued playback start = %#v, want no playlist context", got)
	}
}

func TestFollowSeeksOnlyWhenTheGuestDrifted(t *testing.T) {
	starts := make(chan playbackStartCall, 8)
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{playbackStarts: starts})
	ctx := context.Background()
	track := model.Track{VideoID: "shared"}
	if err := q.Follow(ctx, track, 100, true); err != nil {
		t.Fatal(err)
	}
	fileLoaded(q)
	waitPlaybackStart(t, starts)
	for _, host := range []float64{100.25, 100.5, 101.5} {
		transport.seek = -1
		if err := q.Follow(ctx, track, host, true); err != nil {
			t.Fatal(err)
		}
		if transport.seek != -1 {
			t.Fatalf("a host snapshot %.2f s ahead made the guest seek to %v", host-100, transport.seek)
		}
	}
	if err := q.Follow(ctx, track, 0, true); err != nil {
		t.Fatal(err)
	}
	if transport.seek != 0 {
		t.Fatalf("the host restarted the track and the guest seeked to %v", transport.seek)
	}
	if len(transport.loaded) != 1 {
		t.Fatalf("the shared track loaded %d times", len(transport.loaded))
	}
	noPlaybackStart(t, starts)
}

func TestFollowingAPausedRoomReportsOnlyOnceItPlays(t *testing.T) {
	starts := make(chan playbackStartCall, 8)
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{playbackStarts: starts})
	transport.onLoad = func() { fileLoaded(q) }
	ctx := context.Background()
	track := model.Track{VideoID: "shared"}
	if err := q.Follow(ctx, track, 30, false); err != nil {
		t.Fatal(err)
	}
	noPlaybackStart(t, starts)

	transport.onLoad = nil
	if err := q.Follow(ctx, track, 30.5, true); err != nil {
		t.Fatal(err)
	}
	q.handlePlayerEvent(player.Event{Kind: player.PauseChanged})
	if got := waitPlaybackStart(t, starts); got.track.VideoID != "shared" {
		t.Fatalf("playback start = %#v", got)
	}
	if len(transport.loaded) != 1 {
		t.Fatalf("the shared track loaded %d times", len(transport.loaded))
	}
}

func TestSlowPlaybackReportNeverHoldsPlayerEvents(t *testing.T) {
	starts := make(chan playbackStartCall, 1)
	release := make(chan struct{})
	defer close(release)
	hooks := &fakeHooks{
		downloads:      map[string]model.Stream{"offline": {URL: "file:///music/offline.opus"}},
		playbackStarts: starts,
		holdPlayback:   release,
	}
	q, _ := testQueue(t, &fakeProvider{}, hooks)
	if err := q.Play(context.Background(), model.Track{VideoID: "offline"}); err != nil {
		t.Fatal(err)
	}
	handled := make(chan struct{})
	go func() {
		fileLoaded(q)
		q.handlePlayerEvent(player.Event{Kind: player.Position, Position: 1})
		close(handled)
	}()
	waitPlaybackStart(t, starts)
	select {
	case <-handled:
	case <-time.After(time.Second):
		t.Fatal("a held playback report stalled player events")
	}
}

func waitPlaybackStart(t *testing.T, starts <-chan playbackStartCall) playbackStartCall {
	t.Helper()
	select {
	case call := <-starts:
		return call
	case <-time.After(time.Second):
		t.Fatal("playback start was not reported")
		return playbackStartCall{}
	}
}

func noPlaybackStart(t *testing.T, starts <-chan playbackStartCall) {
	t.Helper()
	select {
	case got := <-starts:
		t.Fatalf("unexpected playback start: %#v", got)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestRestoreDropsTracksWithoutAnID(t *testing.T) {
	tests := []struct {
		name         string
		items        []model.Track
		current      int
		wantIDs      []string
		wantCurrent  int
		wantSeekFrom string
	}{
		{name: "only an empty track", items: []model.Track{{}}, wantIDs: []string{}},
		{name: "current kept and moved", items: []model.Track{{}, {VideoID: "a"}, {VideoID: "b"}}, current: 2, wantIDs: []string{"a", "b"}, wantCurrent: 1, wantSeekFrom: "b"},
		{name: "current dropped", items: []model.Track{{VideoID: "a"}, {}, {VideoID: "b"}}, current: 1, wantIDs: []string{"a", "b"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw, err := json.Marshal(savedQueue{Items: test.items, Current: test.current, PlayedFrom: test.current, Repeat: model.RepeatOff})
			if err != nil {
				t.Fatal(err)
			}
			q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
			q.persist = mapPersist{queueJSONKey: string(raw), queuePositionKey: "42"}
			q.restore()
			if got := ids(q.state.items); !reflect.DeepEqual(got, test.wantIDs) || q.state.current != test.wantCurrent {
				t.Fatalf("restored %v at %d, want %v at %d", got, q.state.current, test.wantIDs, test.wantCurrent)
			}
			if q.pendingSeekID != test.wantSeekFrom {
				t.Fatalf("pending seek on %q, want %q", q.pendingSeekID, test.wantSeekFrom)
			}
		})
	}
}

// A dropped connection fails whatever comes next: the queue keeps every row, holds on the
// track it was starting, and says why instead of skipping through the rest.
func TestNetworkDropHoldsTheQueue(t *testing.T) {
	delay := networkRetryDelay
	networkRetryDelay = 0
	t.Cleanup(func() { networkRetryDelay = delay })
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("network is unreachable")}
	p := &fakeProvider{resolveErr: errors.Join(errors.New("WEB_REMIX: no formats"), &url.Error{Op: "Post", URL: "https://music.youtube.com", Err: dial})}
	q, transport := testQueue(t, p, &fakeHooks{})
	q.state.items = tracks("a", "b", "c")
	var message string
	q.bus = bus.SinkFunc(func(event string, data any) {
		if event == protocol.EventPlaybackError {
			message = data.(protocol.MessageEvent).Message
		}
	})
	if err := q.PlayIndex(context.Background(), 1); err == nil {
		t.Fatal("PlayIndex succeeded")
	}
	snapshot := q.Snapshot()
	if got := ids(snapshot.Items); !reflect.DeepEqual(got, []string{"a", "b", "c"}) || snapshot.CurrentIndex != 1 {
		t.Fatalf("queue = %v at %d, want every row kept and b held", got, snapshot.CurrentIndex)
	}
	if message == "" || !transport.idle {
		t.Fatalf("message = %q, idle = %v", message, transport.idle)
	}
	q.prime(context.Background(), q.generation)
	if got := ids(q.Snapshot().Items); len(got) != 3 {
		t.Fatalf("lookahead dropped rows: %v", got)
	}
}

// A Spotify recovery that failed on the network keeps its cause, so the queue
// holds on the row it was starting instead of skipping the rest as unavailable.
func TestSpotifyOfflineRecoveryHoldsTheQueue(t *testing.T) {
	delay := networkRetryDelay
	networkRetryDelay = 0
	t.Cleanup(func() { networkRetryDelay = delay })
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("network is unreachable")}
	for _, test := range []struct {
		name string
		err  error
	}{
		{name: "dial cause kept", err: fmt.Errorf("%w: %w", provider.ErrUnavailable, &url.Error{Op: "Get", URL: "https://apresolve.spotify.com", Err: dial})},
		{name: "login5 outage", err: fmt.Errorf("%w: %w", provider.ErrOffline, errors.New("Spotify could not be reached"))},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &fakeProvider{id: model.ProviderSpotify, resolveErr: test.err}
			q, transport := testQueue(t, p, &fakeHooks{})
			q.state.items = tracks("spotify:track:a", "spotify:track:b", "spotify:track:c")
			var message string
			notices := 0
			q.bus = bus.SinkFunc(func(event string, data any) {
				switch event {
				case protocol.EventPlaybackError:
					message = data.(protocol.MessageEvent).Message
				case protocol.EventPlaybackNotice:
					notices++
				}
			})
			if err := q.PlayIndex(context.Background(), 1); err == nil {
				t.Fatal("PlayIndex succeeded")
			}
			snapshot := q.Snapshot()
			if got := ids(snapshot.Items); !reflect.DeepEqual(got, []string{"spotify:track:a", "spotify:track:b", "spotify:track:c"}) || snapshot.CurrentIndex != 1 {
				t.Fatalf("queue = %v at %d, want every row kept and b held", got, snapshot.CurrentIndex)
			}
			if message != offlineMessage || notices != 0 || !transport.idle {
				t.Fatalf("message = %q, notices = %d, idle = %v", message, notices, transport.idle)
			}
			q.prime(context.Background(), q.generation)
			if got := ids(q.Snapshot().Items); len(got) != 3 {
				t.Fatalf("lookahead dropped rows: %v", got)
			}
		})
	}
}

// A Free Spotify account pauses on the first row with the Premium message;
// the queue never walks the rest as unavailable, and lookahead keeps its rows.
func TestNotPremiumPausesOnceWithoutSkipping(t *testing.T) {
	p := &fakeProvider{id: model.ProviderSpotify, resolveErr: provider.ErrNotPremium}
	q, transport := testQueue(t, p, &fakeHooks{})
	q.state.items = tracks("spotify:track:a", "spotify:track:b", "spotify:track:c")
	errs, notices := 0, 0
	var message string
	q.bus = bus.SinkFunc(func(event string, data any) {
		switch event {
		case protocol.EventPlaybackError:
			errs++
			message = data.(protocol.MessageEvent).Message
		case protocol.EventPlaybackNotice:
			notices++
		}
	})
	if err := q.PlayIndex(context.Background(), 0); err == nil {
		t.Fatal("PlayIndex succeeded")
	}
	if snapshot := q.Snapshot(); snapshot.CurrentIndex != 0 || len(snapshot.Items) != 3 {
		t.Fatalf("current = %d, rows = %d, want the first row held and every row kept", snapshot.CurrentIndex, len(snapshot.Items))
	}
	if errs != 1 || notices != 0 || message != "Spotify Premium is needed to play this" || !transport.paused {
		t.Fatalf("errs = %d, notices = %d, message = %q, paused = %v", errs, notices, message, transport.paused)
	}
	q.recoverPlayerFailure(context.Background(), "mpv reported a failure")
	if snapshot := q.Snapshot(); snapshot.CurrentIndex != 0 || len(snapshot.Items) != 3 {
		t.Fatalf("after a player failure: current = %d, rows = %d, want no advance", snapshot.CurrentIndex, len(snapshot.Items))
	}
	if errs != 2 || notices != 0 {
		t.Fatalf("after a player failure: errs = %d, notices = %d, want one more error and no skip", errs, notices)
	}
}

func TestNotPremiumLookaheadKeepsTheNextRow(t *testing.T) {
	p := &fakeProvider{}
	q, _ := testQueue(t, p, &fakeHooks{})
	q.state.items = tracks("a", "b")
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait() // the background prime still reads the provider
	p.resolveErr = provider.ErrNotPremium
	notices := 0
	q.bus = bus.SinkFunc(func(event string, _ any) {
		if event == protocol.EventPlaybackNotice {
			notices++
		}
	})
	q.prime(context.Background(), q.generation)
	if got := ids(q.Snapshot().Items); len(got) != 2 || notices != 0 {
		t.Fatalf("rows = %v, notices = %d, want the next row kept without a skip notice", got, notices)
	}
}

// The provider owns the Free refusal: Resolve is asked and refuses itself,
// and the queue pauses with the Premium message without walking the rows.
func TestFreeSpotifyRefusalComesFromResolve(t *testing.T) {
	free := false
	p := &fakeProvider{id: model.ProviderSpotify, spotifyStatus: &model.SpotifyStatus{SignedIn: true, Premium: &free}, resolveErr: provider.ErrNotPremium}
	q, transport := testQueue(t, p, &fakeHooks{})
	q.state.items = tracks("spotify:track:a", "spotify:track:b")
	var message string
	q.bus = bus.SinkFunc(func(event string, data any) {
		if event == protocol.EventPlaybackError {
			message = data.(protocol.MessageEvent).Message
		}
	})
	if err := q.PlayIndex(context.Background(), 0); err == nil {
		t.Fatal("PlayIndex succeeded")
	}
	if p.resolveCalls.Load() != 1 {
		t.Fatalf("resolve calls = %d, want the provider asked once", p.resolveCalls.Load())
	}
	if snapshot := q.Snapshot(); snapshot.CurrentIndex != 0 || len(snapshot.Items) != 2 {
		t.Fatalf("current = %d, rows = %d, want the first row held and every row kept", snapshot.CurrentIndex, len(snapshot.Items))
	}
	if message != "Spotify Premium is needed to play this" || !transport.paused {
		t.Fatalf("message = %q, paused = %v", message, transport.paused)
	}
}

// YouTube's bot block spares some songs, so the queue skips the blocked ones and plays the rest,
// keeps every row, and shows the notice once per block rather than once per song.
func TestBotBlockSkipsBlockedSongsWithOneNotice(t *testing.T) {
	blocked := fmt.Errorf("%w: every client refused", provider.ErrBotGated)
	p := &fakeProvider{failIDs: map[string]error{"a": blocked, "b": blocked, "d": blocked, "e": blocked}}
	q, transport := testQueue(t, p, &fakeHooks{})
	clock := time.Unix(1700000000, 0)
	q.now = func() time.Time { return clock }
	q.state.items = tracks("a", "b", "c", "d", "e", "f")
	notices, errs := 0, 0
	q.bus = bus.SinkFunc(func(event string, data any) {
		switch event {
		case protocol.EventPlaybackNotice:
			if strings.HasPrefix(data.(protocol.MessageEvent).Message, "YouTube is refusing playback") {
				notices++
			}
		case protocol.EventPlaybackError:
			errs++
		}
	})
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if snapshot := q.Snapshot(); snapshot.CurrentIndex != 2 || transport.idle || len(snapshot.Items) != 6 {
		t.Fatalf("current = %d, idle = %v, rows = %d, want c playing and every row kept", snapshot.CurrentIndex, transport.idle, len(snapshot.Items))
	}
	q.prime(context.Background(), q.generation)
	if len(q.Snapshot().Items) != 6 {
		t.Fatal("lookahead dropped a blocked row")
	}
	clock = clock.Add(4 * time.Minute)
	if err := q.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	if snapshot := q.Snapshot(); snapshot.CurrentIndex != 5 || notices != 1 || errs != 0 {
		t.Fatalf("current = %d, notices = %d, errors = %d, want f playing after one notice", snapshot.CurrentIndex, notices, errs)
	}
	clock = clock.Add(botBlockQuiet + time.Minute)
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if notices != 2 {
		t.Fatalf("a block after a quiet spell showed %d notices, want a fresh one", notices)
	}
}

// A playing song whose link YouTube then blocks moves on to the next song with the one notice,
// not mpv's error.
func TestBotBlockAfterPlayerFailureMovesOn(t *testing.T) {
	p := &fakeProvider{}
	q, transport := testQueue(t, p, &fakeHooks{})
	q.state.items = tracks("a", "b")
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	// the background prime reads the provider; join it before mutating it
	q.wg.Wait()
	p.failIDs = map[string]error{"a": fmt.Errorf("%w: every client refused", provider.ErrBotGated)}
	var messages []string
	q.bus = bus.SinkFunc(func(event string, data any) {
		if event == protocol.EventPlaybackNotice || event == protocol.EventPlaybackError {
			messages = append(messages, data.(protocol.MessageEvent).Message)
		}
	})
	q.recoverPlayerFailure(context.Background(), "YouTube rejected the stream link")
	if snapshot := q.Snapshot(); snapshot.CurrentIndex != 1 || transport.idle {
		t.Fatalf("current = %d, idle = %v, want b playing", snapshot.CurrentIndex, transport.idle)
	}
	if len(messages) != 1 || !strings.HasPrefix(messages[0], "YouTube is refusing playback") {
		t.Fatalf("messages = %q, want only the bot block notice", messages)
	}
}

func TestTransientNetworkIgnoresCancellationAndRealRefusals(t *testing.T) {
	cancelled := &url.Error{Op: "Get", URL: "https://x", Err: context.Canceled}
	if transientNetwork(cancelled) || transientNetwork(provider.ErrUnavailable) {
		t.Fatal("a cancellation or an unavailable track counted as a network drop")
	}
	if !transientNetwork(fmt.Errorf("resolve: %w", context.DeadlineExceeded)) {
		t.Fatal("a timeout did not count as a network drop")
	}
}

func TestPlayIndexBackwards(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	ids20 := make([]string, 20)
	for i := range ids20 {
		ids20[i] = fmt.Sprintf("t%d", i)
	}
	start := 5
	if err := q.PlayPlaylist(context.Background(), tracks(ids20...), &start, nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	for range 7 {
		if err := q.Next(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if snap := q.Snapshot(); snap.CurrentIndex != 12 || snap.PlayedFrom != 5 {
		t.Fatalf("after next current=%d playedFrom=%d", snap.CurrentIndex, snap.PlayedFrom)
	}
	if err := q.PlayIndex(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	snap := q.Snapshot()
	if snap.CurrentIndex != 2 || len(snap.Items) != 20 || snap.PlayedFrom != 2 {
		t.Fatalf("after jump back: current=%d playedFrom=%d items=%d", snap.CurrentIndex, snap.PlayedFrom, len(snap.Items))
	}
}

func TestPlayIndexBackwardsWithShuffle(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	if err := q.PlayPlaylist(context.Background(), tracks("a", "b", "c", "d", "e"), nil, nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	if !q.ToggleShuffle() {
		t.Fatal("shuffle off")
	}
	orig := append([]model.Track(nil), q.state.shuffleOrig...)
	if err := q.PlayIndex(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(q.state.shuffleOrig, orig) {
		t.Fatalf("shuffleOrig changed after PlayIndex: %v vs %v", ids(q.state.shuffleOrig), ids(orig))
	}
}

func TestPlayIndexBackwardsUnderRepeatAll(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	if err := q.PlayPlaylist(context.Background(), tracks("a", "b", "c"), nil, nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	q.SetRepeat(model.RepeatAll)
	if err := q.PlayIndex(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	if err := q.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	if snap := q.Snapshot(); snap.CurrentIndex != 0 {
		t.Fatalf("repeat all wrap = %d", snap.CurrentIndex)
	}
	if err := q.PlayIndex(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if snap := q.Snapshot(); snap.CurrentIndex != 1 || len(snap.Items) != 3 {
		t.Fatalf("after jump: %#v", snap)
	}
}

func TestQueueKeepsHistoryAcrossRestart(t *testing.T) {
	raw, err := json.Marshal(savedQueue{
		Items: tracks("a", "b", "c", "d"), Current: 2, PlayedFrom: 0, Repeat: model.RepeatOff,
	})
	if err != nil {
		t.Fatal(err)
	}
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.persist = mapPersist{queueJSONKey: string(raw)}
	q.restore()
	snap := q.Snapshot()
	if len(snap.Items) != 4 || snap.CurrentIndex != 2 || snap.PlayedFrom != 0 {
		t.Fatalf("restored %#v", snap)
	}
}

func TestPlayPlaylistFromMiddleKeepsEarlierRows(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	items := tracks(make([]string, 265)...)
	for i := range items {
		items[i].VideoID = fmt.Sprintf("v%d", i)
		items[i].Title = items[i].VideoID
	}
	start := 40
	if err := q.PlayPlaylist(context.Background(), items, &start, nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	snap := q.Snapshot()
	if len(snap.Items) != 265 || snap.CurrentIndex != 40 || snap.PlayedFrom != 40 {
		t.Fatalf("mid start: items=%d current=%d playedFrom=%d", len(snap.Items), snap.CurrentIndex, snap.PlayedFrom)
	}
}

func TestNewCollectionClearsHistory(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	first := tracks("a", "b", "c", "d", "e", "f", "g")
	name := "Jamming out"
	if err := q.PlayPlaylist(context.Background(), first, nil, nil, &name, false, nil); err != nil {
		t.Fatal(err)
	}
	for range 6 {
		if err := q.Next(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	second := tracks("x", "y", "z")
	if err := q.PlayPlaylist(context.Background(), second, nil, nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	snap := q.Snapshot()
	if snap.CurrentIndex != 0 || len(snap.Items) != 3 || ids(snap.Items)[0] != "x" {
		t.Fatalf("new playlist: %#v", snap)
	}
	if err := q.Play(context.Background(), model.Track{VideoID: "solo", Title: "solo"}); err != nil {
		t.Fatal(err)
	}
	snap = q.Snapshot()
	if len(snap.Items) != 1 || snap.Items[0].VideoID != "solo" {
		t.Fatalf("play single: %#v", snap)
	}
}

// Going back to the picked song must not append a second batch of its radio.
func TestReplayingThePickedSongAddsNoSecondRadio(t *testing.T) {
	p := &fakeProvider{next: tracks("b", "c", "d", "e")}
	q, _ := testQueue(t, p, &fakeHooks{autoplay: true})
	if err := q.Play(context.Background(), tracks("a")[0]); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	calls, rows := p.nextCalls.Load(), len(q.Snapshot().Items)
	if err := q.PlayIndex(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	if p.nextCalls.Load() != calls || len(q.Snapshot().Items) != rows {
		t.Fatalf("replay asked %d more times and left %d rows, want 0 and %d", p.nextCalls.Load()-calls, len(q.Snapshot().Items), rows)
	}
}

func TestRestoreAutoplayMetadata(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	items := tracks("missing", "manual", "LOCAL:/file", "known")
	for i := range items {
		items[i].Autoplay = i != 1
		if i != 3 {
			items[i].Artists = ""
		}
	}
	q.state.items = items
	q.state.shuffleOrig = cloneTracks(items)
	q.RestoreAutoplayMetadata(func(ctx context.Context, ids []string) ([]model.Track, error) {
		if len(ids) != 1 || ids[0] != "missing" {
			t.Errorf("unexpected lookup: %v", ids)
		}
		return []model.Track{{VideoID: "missing", Artists: "Band", Title: "replacement"}}, nil
	})
	q.wg.Wait()
	for _, rows := range [][]model.Track{q.state.items, q.state.shuffleOrig} {
		if rows[0].Artists != "Band" || !rows[0].Autoplay || rows[0].Title != "missing" || rows[3].Artists != "artist" {
			t.Fatal(rows)
		}
	}
}

func TestSingleLocalAutoplay(t *testing.T) {
	p := &fakeProvider{id: model.ProviderLocal, next: tracks("LOCAL:/one", "LOCAL:/two")}
	q, _ := testQueue(t, p, &fakeHooks{autoplay: true})
	if err := q.Play(t.Context(), tracks("LOCAL:/one")[0]); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	items := q.Snapshot().Items
	if len(items) != 2 || items[1].VideoID != "LOCAL:/two" || !items[1].Autoplay {
		t.Fatalf("single play queue: %v", ids(items))
	}
	if err := q.PlayPlaylist(t.Context(), tracks("LOCAL:/one", "LOCAL:/three"), nil, nil, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	if len(q.Snapshot().Items) != 2 {
		t.Fatal("extended a local playlist")
	}
}

func TestNewSongDoesNotWaitForOldAutoplay(t *testing.T) {
	old := &fakeProvider{blockNext: true, nextStarted: make(chan struct{})}
	q, _ := testQueue(t, old, &fakeHooks{autoplay: true})
	q.registry = provider.NewRegistry(old, &fakeProvider{id: model.ProviderLocal, next: tracks("LOCAL:/two")})
	if err := q.Play(t.Context(), tracks("old")[0]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-old.nextStarted:
	case <-time.After(time.Second):
		t.Fatal("first request did not start")
	}
	if err := q.Play(t.Context(), tracks("LOCAL:/one")[0]); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for len(q.Snapshot().Items) < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := q.Snapshot().Items; len(got) != 2 || got[1].VideoID != "LOCAL:/two" {
		t.Fatalf("new queue: %v", ids(got))
	}
}

func TestMoveInQueueAcrossSections(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("history", "playing", "manual", "playlist", "recommended")
	q.state.current = 1
	q.state.items[2].Queued = true
	q.state.items[4].Autoplay = true
	if err := q.MoveInQueue(4, 2); err != nil {
		t.Fatal(err)
	}
	items := q.Snapshot().Items
	if items[2].VideoID != "recommended" || !items[2].Queued || items[2].Autoplay {
		t.Fatalf("destination section not applied: %+v", items[2])
	}
	if err := q.MoveInQueue(2, 4); err != nil {
		t.Fatal(err)
	}
	items = q.Snapshot().Items
	if items[4].VideoID != "recommended" || items[4].Queued || items[4].Autoplay {
		t.Fatalf("destination section not applied: %+v", items[4])
	}
	for _, move := range [][3]int{{4, 1, 2}, {0, 4, 1}, {1, 3, 3}, {3, 0, 0}} {
		if err := q.MoveInQueue(move[0], move[1]); err != nil {
			t.Fatal(err)
		}
		s := q.Snapshot()
		if s.CurrentIndex != move[2] || s.Items[s.CurrentIndex].VideoID != "playing" {
			t.Fatalf("lost playing track after %v", move)
		}
	}
}

// A song that takes seconds to be heard must not read as playing: the clients
// run their clock from it.
func TestASongIsLoadingUntilItIsHeard(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	var states []protocol.PlaybackState
	q.bus = bus.SinkFunc(func(event string, data any) {
		if event == protocol.EventPlaybackState {
			states = append(states, data.(protocol.PlaybackState))
		}
	})
	if err := q.Play(context.Background(), model.Track{VideoID: "slow"}); err != nil {
		t.Fatal(err)
	}
	if playback := q.Playback(); !playback.Loading || playback.Paused || playback.Advancing() {
		t.Fatalf("before the first sound: %+v", playback)
	}
	fileLoaded(q)
	if !q.Playback().Advancing() {
		t.Fatalf("after the first sound: %+v", q.Playback())
	}
	q.handlePlayerEvent(player.Event{Kind: player.Loading})
	fileLoaded(q)
	want := []protocol.PlaybackState{"loading", "playing", "loading", "playing"}
	if !slices.Equal(states, want) {
		t.Fatalf("states %v, want %v", states, want)
	}
}

// A cut transcode ends early with a duration as short as what arrived.
func TestSubsonicEarlyEOFReloadsOnce(t *testing.T) {
	p := &fakeProvider{}
	q, transport := testQueue(t, p, &fakeHooks{})
	q.registry = provider.NewRegistry(p, &fakeProvider{id: model.ProviderSubsonic})
	q.state.items = tracks("subsonic:track:k:a", "b")
	length := "2:00"
	q.state.items[0].Duration = &length
	q.state.current = 0
	q.position, q.duration = 10, 11
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if q.state.current != 0 || len(transport.loaded) != 1 || transport.startAt != 10 {
		t.Fatalf("current=%d loads=%v startAt=%v", q.state.current, transport.loaded, transport.startAt)
	}
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if q.state.current != 1 {
		t.Fatalf("current=%d, want the second early end to move on", q.state.current)
	}
}

func TestACutSongIsReloadedDespiteStopAfterCurrent(t *testing.T) {
	p := &fakeProvider{}
	q, transport := testQueue(t, p, &fakeHooks{})
	q.registry = provider.NewRegistry(p, &fakeProvider{id: model.ProviderSubsonic})
	q.state.items = tracks("subsonic:track:k:a", "b")
	length := "2:00"
	q.state.items[0].Duration = &length
	q.state.current = 0
	q.stopAfterCurrent = true
	q.position, q.duration = 10, 11
	q.handlePlayerEvent(player.Event{Kind: player.EndOfFile})
	q.wg.Wait()
	if len(transport.loaded) != 1 || !q.stopAfterCurrent {
		t.Fatalf("loads=%v stopAfterCurrent=%v", transport.loaded, q.stopAfterCurrent)
	}
}

type cachingTransport struct {
	*fakeTransport
	cached, resumed int
}

func (c *cachingTransport) CacheAll()       { c.cached++ }
func (c *cachingTransport) ResumePrefetch() { c.resumed++ }

func TestASubsonicSongIsCachedOnlyOnceHeard(t *testing.T) {
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	caching := &cachingTransport{fakeTransport: transport}
	q.player = caching
	q.state.items = tracks("subsonic:track:k:a")
	q.state.current = 0
	at := func(position float64) {
		q.handlePlayerEvent(player.Event{Kind: player.Position, Position: position})
	}
	fileLoaded(q)
	// a seek far ahead is not time listened to
	for _, position := range []float64{0, 1, 2, 3, 60, 61, 62, 63, 64, 65} {
		at(position)
	}
	if caching.cached != 0 {
		t.Fatalf("cached after %v seconds", q.heard)
	}
	at(66)
	at(67)
	at(68)
	if caching.cached != 1 || caching.resumed != 0 {
		t.Fatalf("cached %d times after %v seconds, resumed %d", caching.cached, q.heard, caching.resumed)
	}
	q.duration = 200
	at(190)
	if caching.resumed != 1 {
		t.Fatal("the next song was not fetched near the end")
	}
	// back from the end, the rest of the song is still wanted
	at(40)
	at(41)
	if caching.cached != 2 {
		t.Fatalf("cached %d times after leaving the end", caching.cached)
	}
	q.wg.Wait()
}
