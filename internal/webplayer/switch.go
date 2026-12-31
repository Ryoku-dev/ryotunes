package webplayer

import (
	"context"
	"sync"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/queue"
)

// output is one of the two players behind a Switch.
type output interface {
	queue.Transport
	SetPositionCadence(cadence time.Duration)
}

// Switch is the queue's only player: mpv, or the web player for the streams
// made by StreamFor. One is active at a time and only its events get through.
type Switch struct {
	mpv, web output
	events   chan player.Event

	mu     sync.Mutex
	active output
}

// NewSwitch puts mpv and the web player behind one transport.
func NewSwitch(mpv, web output) *Switch {
	s := &Switch{mpv: mpv, web: web, active: mpv, events: make(chan player.Event, 64)}
	var sources sync.WaitGroup
	for _, source := range []output{mpv, web} {
		sources.Go(func() {
			for event := range source.Events() {
				if s.now() == source {
					s.events <- event
				}
			}
		})
	}
	go func() {
		sources.Wait()
		close(s.events)
	}()
	return s
}

func (s *Switch) now() output {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *Switch) route(stream model.Stream) output {
	if stream.InSpotifyPlayer() {
		return s.web
	}
	return s.mpv
}

// Load plays stream on its player and silences the other one.
func (s *Switch) Load(ctx context.Context, stream model.Stream, startAt float64, paused bool) error {
	next := s.route(stream)
	s.mu.Lock()
	previous := s.active
	s.active = next
	s.mu.Unlock()
	if previous != next {
		_ = previous.Stop()
	}
	return next.Load(ctx, stream, startAt, paused)
}

// Prefetch refuses a stream for the other player: the queue loads it then.
func (s *Switch) Prefetch(stream model.Stream) bool {
	active := s.now()
	return active == s.route(stream) && active.Prefetch(stream)
}

// cacher is the part of a player that buffers ahead.
type cacher interface {
	CacheAll()
	ResumePrefetch()
}

// CacheAll passes on to the player in use, where it buffers at all.
func (s *Switch) CacheAll() {
	if c, ok := s.now().(cacher); ok {
		c.CacheAll()
	}
}

// ResumePrefetch passes on likewise.
func (s *Switch) ResumePrefetch() {
	if c, ok := s.now().(cacher); ok {
		c.ResumePrefetch()
	}
}

// SetVolume keeps both players at the same volume.
func (s *Switch) SetVolume(percent int) error {
	_ = s.web.SetVolume(percent)
	return s.mpv.SetVolume(percent)
}

// SetPositionCadence changes the interval between position events.
func (s *Switch) SetPositionCadence(cadence time.Duration) {
	s.mpv.SetPositionCadence(cadence)
	s.web.SetPositionCadence(cadence)
}

func (s *Switch) ClearLookahead()             { s.now().ClearLookahead() }
func (s *Switch) Play() error                 { return s.now().Play() }
func (s *Switch) Pause() error                { return s.now().Pause() }
func (s *Switch) TogglePause() error          { return s.now().TogglePause() }
func (s *Switch) Stop() error                 { return s.now().Stop() }
func (s *Switch) Seek(position float64) error { return s.now().Seek(position) }
func (s *Switch) SetLoudness(db *float64)     { s.mpv.SetLoudness(db) }
func (s *Switch) Position() float64           { return s.now().Position() }
func (s *Switch) Duration() float64           { return s.now().Duration() }
func (s *Switch) Paused() bool                { return s.now().Paused() }
func (s *Switch) Idle() bool                  { return s.now().Idle() }
func (s *Switch) Events() <-chan player.Event { return s.events }
