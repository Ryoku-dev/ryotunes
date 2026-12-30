package queue

import (
	"context"
	"errors"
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

// A rating does not rewrite the rows at once; quitting does.
func TestARatingIsSavedOnClose(t *testing.T) {
	q, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	store := mapPersist{}
	q.persist = store
	q.state.items = tracks("a", "b")
	q.persistState()
	rows := store[queueJSONKey]
	q.SetRating("b", model.RatingLike)
	if store[queueJSONKey] != rows {
		t.Fatal("the rows were written on the rating")
	}
	q.Close()
	again, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
	again.persist = store
	again.restore()
	if got := again.state.items[1].Rating; got == nil || *got != model.RatingLike {
		t.Fatalf("restored rating %v, want liked", got)
	}
}
