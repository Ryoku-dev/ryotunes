package queue

import (
	"context"
	"errors"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

// Spotify refusing audio keys used to skip through the whole queue in seconds.
func TestHoldKeepsTheQueueAndSaysWhy(t *testing.T) {
	p := &fakeProvider{id: model.ProviderSpotify, resolveErr: &provider.HoldError{Message: "Install Chromium"}}
	q, _ := testQueue(t, p, &fakeHooks{})
	q.state.items = tracks("spotify:track:a", "spotify:track:b", "spotify:track:c")
	var messages []string
	q.bus = bus.SinkFunc(func(event string, data any) {
		if event == protocol.EventPlaybackError || event == protocol.EventPlaybackNotice {
			messages = append(messages, data.(protocol.MessageEvent).Message)
		}
	})
	var hold *provider.HoldError
	if err := q.PlayIndex(context.Background(), 1); !errors.As(err, &hold) {
		t.Fatalf("err = %v", err)
	}
	if s := q.Snapshot(); s.CurrentIndex != 1 || len(s.Items) != 3 || len(messages) != 1 || messages[0] != "Install Chromium" {
		t.Fatalf("current %d, rows %d, messages %q", s.CurrentIndex, len(s.Items), messages)
	}
	// a song that breaks off is held too, and Play goes on from that second
	q.position = 42
	q.recoverPlayerFailure(context.Background(), "broken")
	if s := q.Snapshot(); s.CurrentIndex != 1 || len(messages) != 2 {
		t.Fatalf("current %d, messages %q", s.CurrentIndex, messages)
	}
	p.resolveErr = nil
	if err := q.PlayTransport(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := q.player.(*fakeTransport).startAt; got != 42 {
		t.Fatalf("resumed at %v, want 42", got)
	}
	q.wg.Wait()
	p.resolveErr = hold
	q.prime(context.Background(), q.generation)
	if rows := len(q.Snapshot().Items); rows != 3 {
		t.Fatalf("the lookahead dropped a row: %d left", rows)
	}
}

func TestSpotifyPlayerLooksAhead(t *testing.T) {
	p := &fakeProvider{id: model.ProviderSpotify}
	q, transport := testQueue(t, p, &fakeHooks{})
	q.state.items = tracks("spotify:track:a", "spotify:track:b")
	q.inSpotifyPlayer = true
	q.prime(context.Background(), q.generation)
	if ahead, _ := transport.lookahead(); len(ahead) != 1 || q.primed == nil {
		t.Fatalf("lookahead %v, primed %v", ahead, q.primed)
	}
	// a song the active player cannot take is loaded at the end instead
	transport.refuse = true
	q.prime(context.Background(), q.generation)
	if q.primed != nil {
		t.Fatal("primed a song no player holds")
	}
}
