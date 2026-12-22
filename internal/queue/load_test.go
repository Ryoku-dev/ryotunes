package queue

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

// slowProvider holds each resolve until the test releases that song or the queue drops it.
type slowProvider struct {
	*fakeProvider
	started chan string
	mu      sync.Mutex
	ready   map[string]chan struct{}
}

func (p *slowProvider) gate(id string) chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ready[id] == nil {
		p.ready[id] = make(chan struct{})
	}
	return p.ready[id]
}

func (p *slowProvider) Resolve(ctx context.Context, track model.Track, quality model.Quality) (model.Stream, error) {
	p.started <- track.VideoID
	select {
	case <-p.gate(track.VideoID):
		return p.fakeProvider.Resolve(ctx, track, quality)
	case <-ctx.Done():
		return model.Stream{}, ctx.Err()
	}
}

// slowQueue plays the row at current and resolves every other song slowly.
func slowQueue(t *testing.T, current int, ids ...string) (*Queue, *fakeTransport, *slowProvider) {
	t.Helper()
	q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
	p := &slowProvider{fakeProvider: &fakeProvider{}, started: make(chan string, 32), ready: map[string]chan struct{}{}}
	q.registry = provider.NewRegistry(p)
	q.state.items = tracks(ids...)
	q.state.current = current
	transport.idle, transport.paused = false, false
	return q, transport, p
}

func (p *slowProvider) waitStart(t *testing.T, id string) {
	t.Helper()
	select {
	case got := <-p.started:
		if got != id {
			t.Fatalf("resolving %q, want %q", got, id)
		}
	case <-time.After(time.Second):
		t.Fatalf("%q never started resolving", id)
	}
}

func async(fn func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	return done
}

func finish(t *testing.T, what string, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(time.Second):
		t.Fatalf("%s did not return", what)
	}
}

func loadedURLs(transport *fakeTransport) []string {
	var urls []string
	for _, stream := range transport.loaded {
		urls = append(urls, stream.URL)
	}
	return urls
}

func TestSkipsWhileLoadingCountFromTheLoadingSong(t *testing.T) {
	q, transport, p := slowQueue(t, 0, "a", "b", "c", "d")
	notices := 0
	q.bus = bus.SinkFunc(func(event string, _ any) {
		if event == protocol.EventPlaybackNotice || event == protocol.EventPlaybackError {
			notices++
		}
	})
	ctx := context.Background()
	first := async(func() error { return q.Next(ctx) })
	p.waitStart(t, "b")
	second := async(func() error { return q.Next(ctx) })
	p.waitStart(t, "c")
	finish(t, "first skip", first)
	third := async(func() error { return q.Next(ctx) })
	p.waitStart(t, "d")
	finish(t, "second skip", second)
	transport.pos = 100 // of the song being left, so it must not turn a rewind into a restart
	back := async(func() error { return q.Prev(ctx) })
	p.waitStart(t, "c")
	finish(t, "third skip", third)
	close(p.gate("c"))
	finish(t, "rewind", back)
	if got := loadedURLs(transport); !reflect.DeepEqual(got, []string{"https://stream/c"}) || q.Snapshot().CurrentIndex != 2 || notices != 0 {
		t.Fatalf("loaded %v at %d with %d notices, want only c", got, q.Snapshot().CurrentIndex, notices)
	}
}

func TestSkippingPastTheEndWhileLoadingExtendsTheQueue(t *testing.T) {
	q, transport, p := slowQueue(t, 0, "a", "b", "c", "d")
	q.hooks = &fakeHooks{autoplay: true}
	p.next = tracks("e")
	ctx := context.Background()
	last := async(func() error { return q.PlayIndex(ctx, 3) })
	p.waitStart(t, "d")
	next := async(func() error { return q.Next(ctx) })
	for id := ""; id != "e"; { // the lookahead may resolve b first
		select {
		case id = <-p.started:
		case <-time.After(time.Second):
			t.Fatal("the skip past the end never resolved e")
		}
	}
	close(p.gate("e"))
	finish(t, "skip past the end", next)
	finish(t, "last row", last)
	if transport.stopped || q.Snapshot().CurrentIndex != 4 {
		t.Fatalf("stopped = %v at %d, want e playing", transport.stopped, q.Snapshot().CurrentIndex)
	}
}

func TestPlayingTheLoadingRowAgainDoesNotStartOver(t *testing.T) {
	q, transport, p := slowQueue(t, 0, "a", "b")
	ctx := context.Background()
	first := async(func() error { return q.PlayIndex(ctx, 1) })
	p.waitStart(t, "b")
	finish(t, "repeated play", async(func() error { return q.PlayIndex(ctx, 1) }))
	close(p.gate("b"))
	finish(t, "first play", first)
	if len(transport.loaded) != 1 || q.Snapshot().CurrentIndex != 1 {
		t.Fatalf("loaded %v at %d, want b once", loadedURLs(transport), q.Snapshot().CurrentIndex)
	}
}

func TestTransportWhileLoading(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		name       string
		idle       bool
		press      func(q *Queue) error
		wantPaused bool
	}{
		{name: "pause", press: func(q *Queue) error { return q.Pause() }, wantPaused: true},
		{name: "toggle", press: func(q *Queue) error { return q.TogglePause(ctx) }, wantPaused: true},
		{name: "pause then play", press: func(q *Queue) error { _ = q.Pause(); return q.PlayTransport(ctx) }},
		{name: "play with nothing open", idle: true, press: func(q *Queue) error { return q.PlayTransport(ctx) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			q, transport, p := slowQueue(t, 0, "a", "b")
			transport.idle = test.idle
			skip := async(func() error { return q.Next(ctx) })
			p.waitStart(t, "b")
			if err := test.press(q); err != nil {
				t.Fatal(err)
			}
			close(p.gate("b"))
			finish(t, "skip", skip)
			if transport.paused != test.wantPaused || q.Snapshot().CurrentIndex != 1 || len(transport.loaded) != 1 {
				t.Fatalf("paused = %v at %d after %v, want b with paused = %v", transport.paused, q.Snapshot().CurrentIndex, loadedURLs(transport), test.wantPaused)
			}
		})
	}
}

func TestStopDropsTheLoadingSong(t *testing.T) {
	q, transport, p := slowQueue(t, 0, "a", "b")
	skip := async(func() error { return q.Next(context.Background()) })
	p.waitStart(t, "b")
	if err := q.Stop(); err != nil {
		t.Fatal(err)
	}
	finish(t, "skip", skip)
	if len(transport.loaded) != 0 || !transport.stopped {
		t.Fatalf("loaded %v after a stop", loadedURLs(transport))
	}
}

func TestSongEndingWhileASkipLoads(t *testing.T) {
	for _, test := range []struct {
		name        string
		target      int
		primed      bool
		wantCurrent int
		wantLoaded  int
	}{
		{name: "waits for the skip", target: 2, wantCurrent: 2, wantLoaded: 1},
		{name: "lookahead is the target", target: 1, primed: true, wantCurrent: 1},
		{name: "lookahead plays until the target opens", target: 2, primed: true, wantCurrent: 2, wantLoaded: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			q, transport, p := slowQueue(t, 0, "a", "b", "c")
			ids := []string{"a", "b", "c"}
			if test.primed {
				q.primed = &primedLookahead{index: 1, generation: q.generation, videoID: "b"}
			}
			skip := async(func() error { return q.PlayIndex(context.Background(), test.target) })
			p.waitStart(t, ids[test.target])
			q.handleEOF(player.Event{Kind: player.EndOfFile})
			if got := q.Snapshot().CurrentIndex; test.primed && got != 1 {
				t.Fatalf("current = %d while the lookahead plays, want 1", got)
			}
			if test.wantLoaded > 0 {
				close(p.gate(ids[test.target]))
			}
			finish(t, "skip", skip)
			if q.Snapshot().CurrentIndex != test.wantCurrent || len(transport.loaded) != test.wantLoaded {
				t.Fatalf("current = %d, loaded %v", q.Snapshot().CurrentIndex, loadedURLs(transport))
			}
		})
	}
}

func TestPlayerFailureLeavesALoadingSkipAlone(t *testing.T) {
	q, transport, p := slowQueue(t, 0, "a", "b", "c")
	skip := async(func() error { return q.PlayIndex(context.Background(), 2) })
	p.waitStart(t, "c")
	q.recoverPlayerFailure(context.Background(), "stream broke")
	close(p.gate("c"))
	finish(t, "skip", skip)
	if q.Snapshot().CurrentIndex != 2 || !reflect.DeepEqual(loadedURLs(transport), []string{"https://stream/c"}) {
		t.Fatalf("loaded %v at %d, want only c", loadedURLs(transport), q.Snapshot().CurrentIndex)
	}
}
