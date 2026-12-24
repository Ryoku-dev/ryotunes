package webplayer

import (
	"context"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/queue"
)

type fakeOutput struct {
	queue.Transport
	events                  chan player.Event
	loads, stops, lookahead int
}

func (f *fakeOutput) Load(context.Context, model.Stream, float64, bool) error { f.loads++; return nil }
func (f *fakeOutput) Prefetch(model.Stream) bool                              { f.lookahead++; return true }
func (f *fakeOutput) Stop() error                                             { f.stops++; return nil }
func (f *fakeOutput) Events() <-chan player.Event                             { return f.events }
func (f *fakeOutput) SetPositionCadence(time.Duration)                        {}

func TestSwitchPlaysOneAtATime(t *testing.T) {
	mpv, web := &fakeOutput{events: make(chan player.Event)}, &fakeOutput{events: make(chan player.Event)}
	s := NewSwitch(mpv, web)
	file, song := model.Stream{URL: "https://example.com/a"}, StreamFor("spotify:track:a")

	_ = s.Load(context.Background(), file, 0, false)
	if s.Prefetch(song) || !s.Prefetch(file) {
		t.Fatal("a player took a stream it cannot play")
	}
	_ = s.Load(context.Background(), song, 0, false)
	if mpv.stops != 1 || web.loads != 1 || web.stops != 0 {
		t.Fatalf("mpv %+v, web %+v", mpv, web)
	}
	// mpv reports the song it was told to stop: that is not the queue's business
	mpv.events <- player.Event{Kind: player.EndOfFile}
	web.events <- player.Event{Kind: player.FileLoaded}
	if event := <-s.Events(); event.Kind != player.FileLoaded {
		t.Fatalf("got %+v", event)
	}
	close(mpv.events)
	close(web.events)
	if _, open := <-s.Events(); open {
		t.Fatal("events stayed open")
	}
}
