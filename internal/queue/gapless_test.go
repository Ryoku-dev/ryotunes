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
