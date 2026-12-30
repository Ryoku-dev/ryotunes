package queue

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

// A track change writes where the queue is, not the queue, and it restores.
func TestAMoveSavesThePlaceAlone(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	store := mapPersist{}
	q.persist = store
	q.state.items = tracks("a", "b", "c")
	q.persistState()
	rows := store[queueJSONKey]
	delete(store, queueJSONKey)
	q.state.current, q.state.playedFrom = 2, 0
	q.persistMove()
	if _, wrote := store[queueJSONKey]; wrote {
		t.Fatal("the rows were written again")
	}
	store[queueJSONKey] = rows
	again, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	again.persist = store
	again.restore()
	if again.state.current != 2 {
		t.Fatalf("restored at %d, want 2", again.state.current)
	}
}

// A dropped row shifts the places, so the rows are written again with the next.
func TestAMoveAfterADroppedRowSavesTheRows(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	store := mapPersist{}
	q.persist = store
	q.state.items = append(tracks("a"), model.Track{})
	q.state.items = append(q.state.items, tracks("b", "c", "d")...)
	q.persistState()
	q.restore()
	q.state.current = 2
	q.persistMove()
	again, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	again.persist = store
	again.restore()
	if got := again.state.items[again.state.current].VideoID; got != "c" {
		t.Fatalf("restored on %q, want c", got)
	}
}

// Ticks are saved rarely, so what the listener does is saved at once.
func TestASeekIsSavedAtOnce(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	store := mapPersist{}
	q.persist = store
	q.persistPosition(true)
	if err := q.Seek(42); err != nil {
		t.Fatal(err)
	}
	if got := store[queuePositionKey]; got != "42" {
		t.Fatalf("saved %q, want 42", got)
	}
}

// Rows that arrived but were never saved are written by the next move, so a
// restart does not put the saved place on the wrong song.
func TestAMoveDuringAFillSavesTheRows(t *testing.T) {
	p := &playlistPageProvider{fakeProvider: &fakeProvider{}, page: model.PlaylistTracksPage{Items: tracks("d"), Continuation: new("fails")}}
	q, _ := testQueue(t, p.fakeProvider, &fakeHooks{})
	q.registry = provider.NewRegistry(&failsSecondPage{playlistPageProvider: p})
	store := mapPersist{}
	q.persist = store
	q.state.items = tracks("a", "b", "c")
	source := "youtube:playlist:pl"
	q.state.sourceID = &source
	q.persistState()
	q.fillContinuation(context.Background(), q.generation, "token", false, nil)
	q.wg.Wait()
	q.state.current = 3
	q.persistMove()
	again, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	again.persist = store
	again.restore()
	if len(again.state.items) != 4 || again.state.current != 3 {
		t.Fatalf("restored %v at %d, want four rows at 3", ids(again.state.items), again.state.current)
	}
}

// A save that is slow to write must not land on top of a later one.
func TestASlowSaveDoesNotOverwriteANewerQueue(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	store := &slowPersist{mapPersist: mapPersist{}, writing: make(chan struct{}), release: make(chan struct{})}
	q.persist = store
	q.state.items = tracks("old")
	var saves sync.WaitGroup
	saves.Go(q.persistState)
	<-store.writing
	q.mu.Lock()
	q.state.items = tracks("new")
	q.mu.Unlock()
	saves.Go(q.persistState)
	time.Sleep(50 * time.Millisecond) // room for the second to get ahead, if it can
	close(store.release)
	saves.Wait()
	if !strings.Contains(store.mapPersist[queueJSONKey], `"new"`) {
		t.Fatalf("saved %s, want the newer queue", store.mapPersist[queueJSONKey])
	}
}

// slowPersist holds its first write until released.
type slowPersist struct {
	mapPersist
	mu               sync.Mutex
	held             bool
	writing, release chan struct{}
}

func (s *slowPersist) Set(key, value string) error {
	s.mu.Lock()
	first := !s.held
	s.held = true
	s.mu.Unlock()
	if first {
		close(s.writing)
		<-s.release
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mapPersist.Set(key, value)
}

// A new media port rewrites cover addresses inside the saved rows; the saved
// place must still be read.
func TestThePlaceSurvivesARewriteOfTheRows(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	store := mapPersist{}
	q.persist = store
	q.state.items = tracks("a", "b", "c")
	q.state.items[0].Thumbnail = new("http://127.0.0.1:1111/cover")
	q.persistState()
	q.state.current = 2
	q.persistMove()
	store[queueJSONKey] = strings.ReplaceAll(store[queueJSONKey], "1111", "2222")
	again, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	again.persist = store
	again.restore()
	if again.state.current != 2 {
		t.Fatalf("restored at %d, want 2", again.state.current)
	}
}

type failsSecondPage struct{ *playlistPageProvider }

func (p *failsSecondPage) PlaylistMore(ctx context.Context, token string) (model.PlaylistTracksPage, error) {
	if token == "fails" {
		return model.PlaylistTracksPage{}, errors.New("no second page")
	}
	return p.playlistPageProvider.PlaylistMore(ctx, token)
}

func TestARemovedSongStaysRemovedWhenShuffleIsTurnedOff(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items = tracks("a", "b", "c")
	q.state.shuffleOrig = tracks("c", "b", "a")
	if err := q.RemoveFromQueue(1); err != nil {
		t.Fatal(err)
	}
	if got := q.state.shuffleOrig; len(got) != 2 || got[0].VideoID != "c" || got[1].VideoID != "a" {
		t.Fatalf("unshuffled order = %v", got)
	}
}

// Whatever leaves a shuffled queue stays gone when shuffle is turned off, and
// no other copy of it, the playing one least of all, goes in its place.
func TestUnshuffleKeepsExactlyWhatTheQueueKept(t *testing.T) {
	queued := func(id string) model.Track { item := tracks(id)[0]; item.Queued = true; return item }
	row := func(items []model.Track) string {
		var out []string
		for _, item := range items {
			name := item.VideoID
			if item.Queued {
				name += "+"
			}
			out = append(out, name)
		}
		return strings.Join(out, " ")
	}
	for _, test := range []struct {
		name, want   string
		items, saved []model.Track
		do           func(*Queue) error
	}{
		{"second copy of the playing song", "a b c", tracks("a", "c", "b", "a"), tracks("a", "b", "c", "a"),
			func(q *Queue) error { return q.RemoveFromQueue(3) }},
		{"playlist copy beside a queued one", "a c+ b", []model.Track{tracks("a")[0], queued("c"), tracks("b")[0], tracks("c")[0]},
			[]model.Track{tracks("a")[0], queued("c"), tracks("b")[0], tracks("c")[0]},
			func(q *Queue) error { return q.RemoveFromQueue(3) }},
		{"clearing queued songs", "a b", []model.Track{tracks("a")[0], queued("x"), tracks("b")[0]},
			[]model.Track{tracks("a")[0], queued("x"), tracks("b")[0]},
			func(q *Queue) error { q.ClearQueued(); return nil }},
		{"stop here, with another copy playing", "a c", tracks("a", "c", "a", "b"), tracks("a", "b", "c", "a"),
			func(q *Queue) error { return q.StopQueueHere(1, "c") }},
		{"a played copy, keeping the upcoming one", "p a", tracks("a", "p", "a"), tracks("a", "p", "a"),
			func(q *Queue) error { q.state.current = 1; return q.RemoveFromQueue(0) }},
		{"playing a row a drag made queued", "a q+ x c", []model.Track{tracks("a")[0], queued("q"), queued("x"), tracks("b")[0], tracks("c")[0]},
			[]model.Track{tracks("a")[0], queued("q"), tracks("b")[0], tracks("x")[0], tracks("c")[0]},
			func(q *Queue) error { q.state.current = 2; return q.RemoveFromQueue(3) }},
		{"play next of a row a drag made queued", "a q+ x+", []model.Track{tracks("a")[0], queued("q"), queued("x")},
			[]model.Track{tracks("a")[0], queued("q"), tracks("x")[0]},
			func(q *Queue) error {
				q.removeUpcomingDuplicatesLocked(map[string]bool{"x": true}, true)
				q.state.items = slices.Insert(q.state.items, manualBoundary(q.state.items, 0, true), queued("x"))
				q.insertShuffleManualLocked([]model.Track{queued("x")}, true)
				return nil
			}},
		{"an unavailable song dropped from a shuffled queue", "a c", tracks("a", "c", "b"), tracks("a", "b", "c"),
			func(q *Queue) error { q.removeUnavailable(2); return nil }},
	} {
		q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
		q.state.items, q.state.shuffleOrig = test.items, test.saved
		if err := test.do(q); err != nil {
			t.Fatal(test.name, err)
		}
		q.ToggleShuffle()
		if got := row(q.state.items); got != test.want {
			t.Errorf("%s: unshuffled %q, want %q", test.name, got, test.want)
		}
	}
}

// A dropped local file can leave the playhead past the last row: nothing is
// playing then, so no song's saved place is protected.
func TestRemovingWithThePlayheadPastTheEndOfAShuffledQueue(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items, q.state.shuffleOrig = tracks("a", "b", "c"), tracks("a", "b", "c")
	q.state.current = 2
	q.removeUnavailable(2)
	if err := q.RemoveFromQueue(1); err != nil {
		t.Fatal(err)
	}
	q.ToggleShuffle()
	if len(q.state.items) != 1 || q.state.items[0].VideoID != "a" {
		t.Fatalf("items = %v", q.state.items)
	}
}

func TestQueueingPastTheEndOfAShuffledQueueLosesNothing(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	q.state.items, q.state.shuffleOrig = tracks("a", "b", "c"), tracks("a", "b", "c")
	q.state.current = 2
	q.removeUnavailable(2)
	if err := q.enqueue(tracks("a"), nil, true); err != nil {
		t.Fatal(err)
	}
	if got := q.state.shuffleOrig; len(got) != 3 || got[1].VideoID != "b" || got[2].VideoID != "a" {
		t.Fatalf("unshuffled order = %v", got)
	}
}
