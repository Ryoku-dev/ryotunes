package queue

import (
	"context"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/player"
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
