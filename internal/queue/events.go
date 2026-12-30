package queue

import (
	"context"
	"errors"
	"math"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

func (q *Queue) pump() {
	for {
		select {
		case <-q.closed:
			return
		case event, ok := <-q.player.Events():
			if !ok {
				return
			}
			q.handlePlayerEvent(event)
		}
	}
}

func (q *Queue) handlePlayerEvent(event player.Event) {
	switch event.Kind {
	case player.FileLoaded:
		q.mu.Lock()
		if q.pendingStart != nil {
			q.pendingStart.loaded = true
		}
		q.silent = false
		q.mu.Unlock()
		q.updatePlaying()
		q.reportStart()
	case player.Loading:
		q.mu.Lock()
		q.silent = true
		q.mu.Unlock()
		q.updatePlaying()
	case player.Position:
		position := event.Position
		if math.IsNaN(position) || math.IsInf(position, 0) || position < 0 {
			position = 0
		}
		q.mu.Lock()
		q.position = position
		duration := q.duration
		callPlayed := !q.playedRecorded && position >= playedThreshold(duration) && q.state.current >= 0 && q.state.current < len(q.state.items)
		var track model.Track
		if callPlayed {
			q.playedRecorded = true
			track = q.state.items[q.state.current]
		}
		q.mu.Unlock()
		q.bus.Emit(protocol.EventPosition, protocol.PositionEvent{Position: position})
		q.persistPosition(false)
		if callPlayed && q.hooks != nil {
			q.start(func(ctx context.Context) { q.hooks.OnPlayed(ctx, track) })
		}
	case player.Duration:
		duration := event.Duration
		if math.IsNaN(duration) || math.IsInf(duration, 0) || duration < 0 {
			duration = 0
		}
		q.mu.Lock()
		q.duration = duration
		q.mu.Unlock()
		q.bus.Emit(protocol.EventDuration, protocol.DurationEvent{Duration: duration})
	case player.PauseChanged, player.Idle:
		q.updatePlaying()
		q.reportStart()
		if q.player.Paused() {
			q.persistPosition(true)
			q.mu.Lock()
			position := q.position
			q.mu.Unlock()
			q.bus.Emit(protocol.EventPosition, protocol.PositionEvent{Position: position})
		}
	case player.EndOfFile:
		q.handleEOF(event)
	case player.Error:
		q.start(func(ctx context.Context) { q.recoverPlayerFailure(ctx, event.Message) })
	case player.IcyTitle:
		if event.Title == "" {
			return
		}
		q.mu.Lock()
		if q.state.current >= 0 && q.state.current < len(q.state.items) {
			q.state.items[q.state.current].Title = event.Title
			q.lastBlobFP = ""
		}
		now := q.nowPlayingLocked()
		q.mu.Unlock()
		q.bus.Emit(protocol.EventNowPlaying, now)
	}
}

// spotifyInterruptedMessage names the early end of a Spotify stream that the
// queue retries instead of treating as the end of the song.
const spotifyInterruptedMessage = "Spotify playback was interrupted"

// playbackStart is a play the queue asked for that has not been reported yet.
type playbackStart struct {
	track      model.Track
	playlistID string
	loaded     bool
}

// reportStart reports the pending play once its file loaded and it is actually playing,
// so a track skipped before it loads, or opened paused and never played, is never reported.
func (q *Queue) reportStart() {
	if q.hooks == nil {
		return
	}
	q.mu.Lock()
	start := q.pendingStart
	if start == nil || !start.loaded || !q.playing {
		q.mu.Unlock()
		return
	}
	q.pendingStart = nil
	q.mu.Unlock()
	q.start(func(ctx context.Context) { q.hooks.OnPlaybackStart(ctx, start.track, start.playlistID) })
}

func (q *Queue) updatePlaying() {
	// the pump and a load both come here: the last one in must speak last
	q.stateMu.Lock()
	defer q.stateMu.Unlock()
	playing := !q.player.Paused() && !q.player.Idle()
	q.mu.Lock()
	loading := playing && q.silent
	if q.playing == playing && q.loadingShown == loading {
		q.mu.Unlock()
		return
	}
	q.playing, q.loadingShown = playing, loading
	q.mu.Unlock()
	state := protocol.PlaybackStatePaused
	switch {
	case loading:
		state = protocol.PlaybackStateLoading
	case playing:
		state = protocol.PlaybackStatePlaying
	}
	q.bus.Emit(protocol.EventPlaybackState, state)
}

func (q *Queue) handleEOF(event player.Event) {
	q.mu.Lock()
	if q.loading != nil {
		// the song ended while another one loads: that one plays next, and mpv may
		// already have started it from the lookahead
		primed, target, gen := q.primed, q.targetLocked(), q.generation
		q.mu.Unlock()
		if primed != nil && primed.generation == gen && q.adoptPrimed(primed.index, gen) && primed.index == target {
			q.dropLoad(target)
		}
		return
	}
	if q.stopAfterCurrent {
		q.stopAfterCurrent = false
		q.playing = false
		q.mu.Unlock()
		_ = q.player.Stop()
		q.bus.Emit(protocol.EventStopAfterCurrent, false)
		q.bus.Emit(protocol.EventPlaybackState, protocol.PlaybackStatePaused)
		q.persistState()
		return
	}
	// A Spotify body that ends early is a broken stream, not the end of the
	// song: the loopback server can only truncate, which mpv reads as a
	// normal EOF. Retry once per track; a spent retry falls through to the
	// normal advance so repeat and autoplay still work. The event position
	// is mpv's last time-pos without the emit cadence, so a stale sample
	// after a seek to the end cannot fake a truncation.
	position := q.position
	if event.Position > 0 {
		position = event.Position
	}
	if q.state.current >= 0 && q.state.current < len(q.state.items) &&
		model.ProviderOf(q.state.items[q.state.current].VideoID) == model.ProviderSpotify &&
		q.retriedTrackID != q.state.items[q.state.current].VideoID &&
		q.duration > 0 && position < q.duration-2 {
		q.mu.Unlock()
		q.start(func(ctx context.Context) { q.recoverPlayerFailure(ctx, spotifyInterruptedMessage) })
		return
	}
	index, ok := q.nextIndexLocked(false)
	primed := q.primed
	gen := q.generation
	q.mu.Unlock()
	if ok && primed != nil && primed.generation == gen && primed.index == index && q.adoptPrimed(index, gen) {
		return
	}
	if ok {
		_ = q.playIndex(q.ctx, index, false)
		return
	}
	if q.extendAutoplay(q.ctx) > 0 {
		q.mu.Lock()
		index = q.state.current + 1
		q.mu.Unlock()
		_ = q.playIndex(q.ctx, index, false)
		return
	}
	_ = q.player.Stop()
	q.mu.Lock()
	q.playing = false
	q.mu.Unlock()
	q.bus.Emit(protocol.EventPlaybackState, protocol.PlaybackStatePaused)
}

// adoptPrimed follows the lookahead entry mpv already started gaplessly, so
// the song is not reopened from zero. It reports false when the queue moved
// since the EOF was read and the caller must load the row instead.
func (q *Queue) adoptPrimed(index int, generation uint64) bool {
	q.mu.Lock()
	// the row at index may have been reshuffled since the prime; only adopt
	// when it still names the song mpv actually queued
	if generation != q.generation || index < 0 || index >= len(q.state.items) || q.primed == nil || q.primed.index != index ||
		q.state.items[index].VideoID != q.primed.videoID {
		q.mu.Unlock()
		return false
	}
	item := q.state.items[index]
	loudness := q.primed.loudness
	start := &playbackStart{track: item}
	if q.state.sourceID != nil && !item.Queued && !item.QueuedEnd && !item.Autoplay {
		start.playlistID = *q.state.sourceID
	}
	// armed before the file-loaded event, like playIndexAt does for a Load
	q.pendingStart = start
	q.state.current = index
	q.state.playedFrom = min(q.state.playedFrom, index)
	q.position = 0
	q.duration = 0
	q.playedRecorded = false
	q.retriedTrackID = ""
	q.primed = nil
	q.streamClient = string(model.ProviderOf(item.VideoID))
	now := q.nowPlayingLocked()
	queueIndex := q.indexLocked()
	q.mu.Unlock()
	// the gapless start kept the previous track's gain in mpv's af chain
	q.player.SetLoudness(loudness)
	q.persistPosition(true)
	q.bus.Emit(protocol.EventNowPlaying, now)
	q.bus.Emit(protocol.EventQueueIndex, queueIndex)
	q.persistMove()
	q.start(func(ctx context.Context) { q.prime(ctx, generation) })
	q.start(func(ctx context.Context) { q.extendAutoplay(ctx) })
	return true
}

func playedThreshold(duration float64) float64 {
	if duration <= 0 {
		return 30
	}
	return min(duration/2, 30)
}

func (q *Queue) recoverPlayerFailure(ctx context.Context, message string) {
	q.mu.Lock()
	if q.state.current < 0 || q.state.current >= len(q.state.items) {
		q.mu.Unlock()
		q.bus.Emit(protocol.EventPlaybackError, protocol.MessageEvent{Message: message})
		return
	}
	if q.loading != nil {
		// another song is already on its way
		q.mu.Unlock()
		return
	}
	index := q.state.current
	track := q.state.items[index]
	generation := q.generation
	position := q.position
	loadCtx, load := q.claimLoadLocked(ctx, index, false)
	defer q.releaseLoad(load)
	retry := q.retriedTrackID != track.VideoID
	if retry {
		q.retriedTrackID = track.VideoID
	}
	q.mu.Unlock()
	q.log.Info("player reported playback failure", "track_id", track.VideoID, "title", track.Title, "error", message)
	botBlocked := false
	if retry {
		stream, _, err := q.resolveFresh(loadCtx, track)
		if q.superseded(load) {
			return
		}
		if errors.Is(err, provider.ErrSignInRequired) {
			_ = q.player.Pause()
			q.bus.Emit(protocol.EventPlaybackError, protocol.MessageEvent{Message: signInMessage(model.ProviderOf(track.VideoID))})
			return
		}
		if errors.Is(err, provider.ErrNotPremium) {
			_ = q.player.Pause()
			q.bus.Emit(protocol.EventPlaybackError, protocol.MessageEvent{Message: notPremiumMessage})
			return
		}
		hold, held := errors.AsType[*provider.HoldError](err)
		botBlocked = errors.Is(err, provider.ErrBotGated)
		if botBlocked {
			q.noteBotBlock()
		} else if held || transientNetwork(err) {
			message := offlineMessage
			if held {
				message = hold.Message
			}
			q.holdOn(index, generation, message)
			// Play picks the song up where it broke off
			q.mu.Lock()
			q.pendingSeek, q.pendingSeekID = position, track.VideoID
			q.mu.Unlock()
			return
		}
		if err == nil {
			q.mu.Lock()
			valid := generation == q.generation && index == q.state.current
			if valid {
				// Load replaces mpv's whole playlist, lookahead included, so
				// the recorded primed entry no longer exists after it
				q.primed = nil
				q.inSpotifyPlayer = stream.InSpotifyPlayer()
			}
			q.mu.Unlock()
			if valid {
				err := q.open(loadCtx, load, stream, position)
				if err == nil {
					q.start(func(ctx context.Context) { q.prime(ctx, generation) })
					return
				}
				if q.superseded(load) {
					return
				}
			}
		}
	}
	if !botBlocked {
		q.bus.Emit(protocol.EventPlaybackError, protocol.MessageEvent{Message: message})
	}
	q.mu.Lock()
	hasNext := generation == q.generation && index+1 < len(q.state.items)
	q.mu.Unlock()
	if hasNext {
		_ = q.playIndex(ctx, index+1, false)
		return
	}
	_ = q.player.Stop()
}
