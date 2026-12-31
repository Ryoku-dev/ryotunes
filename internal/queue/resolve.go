package queue

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

// networkRetryDelay is the first wait before a resolve that failed on the network is retried;
// each further retry doubles it.
var networkRetryDelay = 400 * time.Millisecond

const networkRetries = 3

// botBlockQuiet is how long YouTube must go without blocking a song before a new block counts
// as a new episode and shows the notice again.
const botBlockQuiet = 10 * time.Minute

const (
	botBlockedMessage = "YouTube is refusing playback from this connection for now. Songs it blocks are skipped."
	offlineMessage    = "Network interrupted playback. Press play to try again once you're back online."
	notPremiumMessage = "Spotify Premium is needed to play this"
)

func (q *Queue) playIndex(ctx context.Context, index int, paused bool) error {
	return q.playIndexAt(ctx, index, paused, nil)
}

func (q *Queue) playIndexAt(ctx context.Context, index int, paused bool, position *float64) error {
	q.mu.Lock()
	if index < 0 || index >= len(q.state.items) {
		q.mu.Unlock()
		return errors.New("queue index out of range")
	}
	if position == nil && q.loading != nil && q.loading.generation == q.generation && q.loading.index == index {
		// already on its way: starting over would only make it slower
		q.loading.paused = paused
		q.mu.Unlock()
		return nil
	}
	ctx, load := q.claimLoadLocked(ctx, index, paused)
	q.mu.Unlock()
	defer q.releaseLoad(load)
	// a song replaced by a newer choice did not fail, so it says nothing
	replaced := func() error {
		if position != nil {
			return context.Canceled
		}
		return nil
	}
	retries := 0
	for {
		q.mu.Lock()
		if q.loading != load {
			q.mu.Unlock()
			return replaced()
		}
		if index < 0 || index >= len(q.state.items) {
			q.mu.Unlock()
			return errors.New("queue index out of range")
		}
		item := q.state.items[index]
		gen := q.generation
		load.index, load.generation = index, gen
		q.mu.Unlock()

		stream, cached, err := q.resolve(ctx, item, true)
		if q.superseded(load) {
			return replaced()
		}
		if err != nil {
			q.log.Info("track resolve failed", "track_id", item.VideoID, "title", item.Title, "error", err)
			if errors.Is(err, provider.ErrSignInRequired) {
				q.bus.Emit(protocol.EventPlaybackError, protocol.MessageEvent{Message: signInMessage(model.ProviderOf(item.VideoID))})
				_ = q.player.Pause()
				return err
			}
			// A Free account cannot play any row; pausing keeps the queue intact.
			if errors.Is(err, provider.ErrNotPremium) {
				q.bus.Emit(protocol.EventPlaybackError, protocol.MessageEvent{Message: notPremiumMessage})
				_ = q.player.Pause()
				return err
			}
			if hold, ok := errors.AsType[*provider.HoldError](err); ok {
				q.holdOn(index, gen, hold.Message)
				return err
			}
			botBlocked := errors.Is(err, provider.ErrBotGated)
			if botBlocked {
				q.noteBotBlock()
			} else if transientNetwork(err) {
				if retries < networkRetries {
					select {
					case <-ctx.Done():
						if q.superseded(load) {
							return replaced()
						}
						return ctx.Err()
					case <-time.After(networkRetryDelay << retries):
					}
					retries++
					q.mu.Lock()
					moved := q.generation != gen
					q.mu.Unlock()
					if moved {
						return replaced()
					}
					continue
				}
				q.holdOn(index, gen, offlineMessage)
				return err
			}
			if position != nil {
				return err
			}
			if model.ProviderOf(item.VideoID) == model.ProviderLocal {
				q.bus.Emit(protocol.EventPlaybackNotice, protocol.MessageEvent{Message: item.Title + " is no longer on your disk"})
				q.removeUnavailable(index)
				q.changed()
				q.mu.Lock()
				hasNext := index < len(q.state.items)
				now := q.nowPlayingLocked()
				empty := now == nil
				if empty {
					q.position = 0
					q.duration = 0
					q.playing = false
					q.streamClient = ""
				}
				q.mu.Unlock()
				if !hasNext {
					if empty {
						_ = q.player.Stop()
						q.bus.Emit(protocol.EventNowPlaying, (*model.PlaybackTrack)(nil))
						q.bus.Emit(protocol.EventPlaybackState, protocol.PlaybackStatePaused)
					}
					return err
				}
				continue
			}
			if !botBlocked {
				q.bus.Emit(protocol.EventPlaybackNotice, protocol.MessageEvent{Message: "Skipped (unavailable): " + item.Title})
			}
			q.mu.Lock()
			if q.generation != gen || index+1 >= len(q.state.items) {
				q.mu.Unlock()
				return err
			}
			index++
			retries = 0
			q.mu.Unlock()
			continue
		}

		q.mu.Lock()
		startAt := 0.0
		if q.pendingSeekID == item.VideoID && q.pendingSeek > 0 {
			startAt = q.pendingSeek
			q.pendingSeek = 0
			q.pendingSeekID = ""
		}
		if position != nil {
			if gen != q.generation {
				q.mu.Unlock()
				return context.Canceled
			}
			startAt = *position
		}
		start := &playbackStart{track: item}
		if q.state.sourceID != nil && !item.Queued && !item.QueuedEnd && !item.Autoplay {
			start.playlistID = *q.state.sourceID
		}
		// armed before Load because mpv can report the file loaded before Load returns
		q.pendingStart = start
		q.silent = true
		q.mu.Unlock()
		err = q.open(ctx, load, stream, startAt)
		if err != nil && cached {
			stream, _, resolveErr := q.resolveFresh(ctx, item)
			if resolveErr == nil {
				err = q.open(ctx, load, stream, startAt)
			}
		}
		if err != nil && q.superseded(load) {
			return replaced()
		}
		if err != nil {
			q.log.Info("track load failed", "track_id", item.VideoID, "title", item.Title, "cached", cached, "error", err)
			q.bus.Emit(protocol.EventPlaybackNotice, protocol.MessageEvent{Message: "Skipped (unavailable): " + item.Title})
			q.mu.Lock()
			if q.pendingStart == start {
				q.pendingStart = nil
			}
			q.silent = false
			if position != nil || index+1 >= len(q.state.items) {
				q.mu.Unlock()
				return err
			}
			index++
			q.mu.Unlock()
			continue
		}

		q.mu.Lock()
		if q.generation != gen {
			q.mu.Unlock()
			return replaced()
		}
		if q.loading == load {
			q.loading = nil
		}
		q.state.current = index
		q.state.playedFrom = min(q.state.playedFrom, index)
		q.position = startAt
		q.duration = 0
		q.ending = false
		q.playedRecorded = false
		q.retriedTrackID = ""
		q.primed = nil
		q.inSpotifyPlayer = stream.InSpotifyPlayer()
		q.streamClient = string(model.ProviderOf(item.VideoID))
		if stream.IsLive {
			q.streamClient = "radio"
		}
		now := q.nowPlayingLocked()
		queueIndex := q.indexLocked()
		q.mu.Unlock()
		q.persistPosition(true)
		q.bus.Emit(protocol.EventNowPlaying, now)
		q.bus.Emit(protocol.EventQueueIndex, queueIndex)
		q.updatePlaying()
		q.persistMove()
		q.start(func(ctx context.Context) { q.prime(ctx, gen) })
		q.start(func(ctx context.Context) { q.extendAutoplayFrom(ctx, autoplayNearTail, &gen) })
		return nil
	}
}

func (q *Queue) resolve(ctx context.Context, track model.Track, allowCache bool) (model.Stream, bool, error) {
	kind := model.ProviderOf(track.VideoID)
	downloaded := kind == model.ProviderYouTube || kind == model.ProviderSoundCloud || kind == model.ProviderSubsonic
	if allowCache && q.hooks != nil && downloaded {
		if stream, ok := q.hooks.DownloadedStream(track.VideoID); ok {
			if cached, found := q.hooks.StreamCacheGet(track.VideoID); found {
				stream.LoudnessDB = cached.LoudnessDB
			}
			return stream, true, nil
		}
	}
	if allowCache && q.hooks != nil && kind != model.ProviderSpotify && kind != model.ProviderTidal && kind != model.ProviderSubsonic && kind != model.ProviderLocal {
		if stream, ok := q.hooks.StreamCacheGet(track.VideoID); ok && cacheAlive(stream, q.now()) {
			return stream, true, nil
		}
	}
	return q.resolveFresh(ctx, track)
}

func (q *Queue) resolveFresh(ctx context.Context, track model.Track) (model.Stream, bool, error) {
	p, ok := q.registry.ForTrack(track.VideoID)
	if !ok {
		return model.Stream{}, false, fmt.Errorf("%w: provider for %s", provider.ErrNotFound, track.VideoID)
	}
	quality := model.QualityAuto
	if q.hooks != nil {
		quality = q.hooks.Quality()
	}
	stream, err := p.Resolve(ctx, track, quality)
	if errors.Is(err, provider.ErrBotGated) && q.hooks != nil && q.hooks.HealIdentity() {
		stream, err = p.Resolve(ctx, track, quality)
	}
	if err != nil {
		return model.Stream{}, false, err
	}
	kind := model.ProviderOf(track.VideoID)
	// a cancelled resolve may return a link nobody checked
	if ctx.Err() == nil && q.hooks != nil && kind != model.ProviderSpotify && kind != model.ProviderTidal && kind != model.ProviderSubsonic && kind != model.ProviderLocal && cacheAlive(stream, q.now()) {
		q.hooks.StreamCachePut(track.VideoID, stream)
	}
	return stream, false, nil
}

// transientNetwork reports a failure that says nothing about the track: a dial, DNS or TLS
// error, or a timeout. Any one client failing that way counts, since a dropped connection fails
// them all at once.
func transientNetwork(err error) bool {
	var netErr net.Error
	if errors.Is(err, context.Canceled) {
		return false
	}
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, provider.ErrOffline) || errors.As(err, &netErr)
}

// holdOn keeps a track that could not start selected and stops, so Play retries that track
// instead of the queue moving on without it.
func (q *Queue) holdOn(index int, gen uint64, message string) {
	q.mu.Lock()
	if q.generation != gen || index < 0 || index >= len(q.state.items) {
		q.mu.Unlock()
		return
	}
	q.state.current = index
	q.position = 0
	q.duration = 0
	q.playing = false
	now := q.nowPlayingLocked()
	queueIndex := q.indexLocked()
	q.mu.Unlock()
	_ = q.player.Stop()
	q.bus.Emit(protocol.EventPlaybackError, protocol.MessageEvent{Message: message})
	q.bus.Emit(protocol.EventNowPlaying, now)
	q.bus.Emit(protocol.EventQueueIndex, queueIndex)
	q.bus.Emit(protocol.EventPlaybackState, protocol.PlaybackStatePaused)
	q.persistState()
}

// noteBotBlock shows the bot block notice once per episode: blocks that keep coming within
// botBlockQuiet of each other stay one episode, however many songs they skip.
func (q *Queue) noteBotBlock() {
	q.mu.Lock()
	now := q.now()
	fresh := q.lastBotBlock.IsZero() || now.Sub(q.lastBotBlock) > botBlockQuiet
	q.lastBotBlock = now
	q.mu.Unlock()
	if fresh {
		q.bus.Emit(protocol.EventPlaybackNotice, protocol.MessageEvent{Message: botBlockedMessage})
	}
}

func cacheAlive(stream model.Stream, now time.Time) bool {
	return stream.URL != "" && (stream.ExpiresAt == nil || *stream.ExpiresAt > now.Add(time.Minute).Unix())
}

func signInMessage(kind model.Provider) string {
	switch kind {
	case model.ProviderSpotify:
		return "Sign in to Spotify to play this"
	case model.ProviderTidal:
		return "Sign in to TIDAL to play this"
	case model.ProviderSubsonic:
		return "Sign in to Subsonic to play this"
	case model.ProviderSoundCloud:
		return "Sign in to SoundCloud to play this"
	default:
		return "Sign in to YouTube Music to play this"
	}
}

func (q *Queue) removeUnavailable(index int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if index < 0 || index >= len(q.state.items) {
		return
	}
	if index != q.state.current {
		q.forgetShuffledLocked(q.state.items[index:index+1], index < q.state.current)
	} else if q.state.shuffleOrig != nil {
		// the playing song itself is gone: its own entry goes
		if at := q.shuffleCurrentLocked(); at >= 0 && at < len(q.state.shuffleOrig) && q.state.shuffleOrig[at].VideoID == q.state.items[index].VideoID {
			q.state.shuffleOrig = slices.Delete(q.state.shuffleOrig, at, at+1)
		}
	}
	q.state.items = append(q.state.items[:index], q.state.items[index+1:]...)
	if index < q.state.current {
		q.state.current--
	}
	q.generation++
}

func (q *Queue) prime(ctx context.Context, generation uint64) {
	// one prime at a time: a second prime must not resolve or interleave its
	// mpv steps with this one, or mpv and q.primed disagree
	q.primeRunMu.Lock()
	defer q.primeRunMu.Unlock()
	q.mu.Lock()
	if generation != q.generation {
		q.mu.Unlock()
		return
	}
	// a reprime bumps the epoch while this prime resolves, retiring it
	epoch := q.primeEpoch
	// one lookahead at most: drop any stale entry before picking the next row
	q.primed = nil
	stop := q.stopAfterCurrent
	index, ok := q.nextIndexLocked(false)
	current := q.state.current
	// a Spotify stream can truncate mid-song; mpv would start the lookahead
	// on its own before the retry reloads, so it gets no lookahead behind it.
	// Spotify's own player does not truncate.
	inSpotifyPlayer := q.inSpotifyPlayer
	spotifyCurrent := !inSpotifyPlayer && current >= 0 && current < len(q.state.items) &&
		model.ProviderOf(q.state.items[current].VideoID) == model.ProviderSpotify
	q.mu.Unlock()
	q.primeMu.Lock()
	q.player.ClearLookahead()
	q.primeMu.Unlock()
	if stop || !ok || index == current || spotifyCurrent {
		return
	}
	for attempts := 0; attempts < 3; attempts++ {
		q.mu.Lock()
		if generation != q.generation || epoch != q.primeEpoch || index < 0 || index >= len(q.state.items) {
			q.mu.Unlock()
			return
		}
		item := q.state.items[index]
		q.mu.Unlock()
		if !inSpotifyPlayer && model.ProviderOf(item.VideoID) == model.ProviderSpotify {
			if p, ok := q.registry.ForTrack(item.VideoID); ok {
				if p, ok := p.(provider.Warmer); ok {
					p.Warm()
				}
			}
			return
		}
		// resolve holds no lock, so queue edits and reprime never wait on it
		stream, _, err := q.resolve(ctx, item, true)
		if err == nil {
			// primeMu excludes reprime's epoch bump, so a valid check here
			// stays valid through the prefetch and the primed write
			q.primeMu.Lock()
			q.mu.Lock()
			valid := generation == q.generation && epoch == q.primeEpoch
			q.mu.Unlock()
			if valid {
				// The player opens the next song straight away unless the current
				// one is a long one that is still held back, see CacheAll. Then it
				// is fetched as the end comes near.
				if q.fetchNow() {
					q.fetchAhead(item.VideoID, stream)
				}
				// a song for the other player is loaded once this one ends
				if q.player.Prefetch(stream) {
					q.mu.Lock()
					q.primed = &primedLookahead{index: index, generation: generation, videoID: item.VideoID, loudness: stream.LoudnessDB, stream: stream}
					q.mu.Unlock()
				}
			}
			q.primeMu.Unlock()
			return
		}
		// An earlier failure of this song is reported once, and asking has now
		// taken it: the server may well be back.
		if errors.Is(err, provider.ErrOffline) && attempts == 0 {
			continue
		}
		// Only an unplayable row leaves the queue; a bot block or a network drop is not the track's fault.
		if _, hold := errors.AsType[*provider.HoldError](err); hold || errors.Is(err, provider.ErrSignInRequired) || errors.Is(err, provider.ErrNotPremium) || errors.Is(err, provider.ErrBotGated) || transientNetwork(err) {
			return
		}
		q.bus.Emit(protocol.EventPlaybackNotice, protocol.MessageEvent{Message: "Skipped (unavailable): " + item.Title})
		q.mu.Lock()
		if generation != q.generation || index <= q.state.current || index >= len(q.state.items) {
			q.mu.Unlock()
			return
		}
		q.forgetShuffledLocked(q.state.items[index:index+1], false)
		q.state.items = append(q.state.items[:index], q.state.items[index+1:]...)
		q.mu.Unlock()
		q.changed()
	}
}

type autoplayMode uint8

const (
	autoplayNearTail autoplayMode = iota
	autoplayOnDemand
	autoplayResume
)

func (q *Queue) extendAutoplay(ctx context.Context) int {
	added, _ := q.extendAutoplayFrom(ctx, autoplayNearTail, nil)
	return added
}

// ExtendQueue appends one batch when a listener reaches the end of the visible queue.
func (q *Queue) ExtendQueue(ctx context.Context) (int, error) {
	return q.extendAutoplayFrom(ctx, autoplayOnDemand, nil)
}

// ResumeQueue lifts a cutoff and requests one batch, without changing autoplay or repeat settings.
func (q *Queue) ResumeQueue(ctx context.Context) (int, error) {
	return q.extendAutoplayFrom(ctx, autoplayResume, nil)
}

func (q *Queue) extendAutoplayFrom(ctx context.Context, mode autoplayMode, startGeneration *uint64) (added int, err error) {
	q.mu.Lock()
	gen := q.generation
	paused := q.state.stopAtEnd || q.state.refillPaused
	resume := mode == autoplayResume
	stale := startGeneration != nil && *startGeneration != gen
	fetching := q.autoplayFetch != nil && *q.autoplayFetch == gen
	if ctx.Err() != nil || stale || fetching || resume != paused || len(q.state.items) == 0 || q.hooks == nil || !resume && !q.wantsAutoplayLocked() || q.streamClient == "radio" {
		q.mu.Unlock()
		return 0, ctx.Err()
	}
	defer func() {
		q.mu.Lock()
		// A failed resume keeps its cutoff armed for retry.
		emptyResume := resume && err == nil && added == 0 && q.generation == gen
		if emptyResume {
			q.state.stopAtEnd, q.state.refillPaused = false, false
		}
		if q.autoplayFetch == &gen {
			q.autoplayFetch = nil
		}
		q.mu.Unlock()
		if emptyResume {
			q.changed()
		}
	}()
	seed := q.state.items[len(q.state.items)-1]
	// A picked song seeds its own radio even when manual rows follow it, once:
	// going back to it later must not add another batch.
	hasRadio := slices.ContainsFunc(q.state.items, func(item model.Track) bool { return item.Autoplay })
	if startGeneration != nil && !hasRadio && q.state.current == 0 && q.state.radioSeed == q.state.items[0].VideoID {
		seed = q.state.items[0]
	} else if mode == autoplayNearTail && len(q.state.items)-q.targetLocked() > 2 {
		q.mu.Unlock()
		return 0, nil
	}
	// Keep explicit local collections finite, but continue single-song playback.
	kind := model.ProviderOf(seed.VideoID)
	single := len(q.state.items) == 1 || q.state.sourceID == nil && q.state.radioSeed == q.state.items[0].VideoID
	if kind == model.ProviderRadio || kind == model.ProviderLocal && !single {
		q.mu.Unlock()
		return 0, nil
	}
	played := make([]string, 0, len(q.state.items))
	for _, item := range q.state.items {
		played = append(played, item.VideoID)
	}
	q.autoplayFetch = &gen
	q.mu.Unlock()
	p, ok := q.registry.ForTrack(seed.VideoID)
	if !ok {
		return 0, nil
	}
	items, err := p.Next(ctx, seed, played)
	if err != nil {
		if mode == autoplayNearTail {
			return 0, nil
		}
		return 0, err
	}
	q.mu.Lock()
	if q.generation != gen || !resume && !q.wantsAutoplayLocked() || ctx.Err() != nil || q.streamClient == "radio" {
		q.mu.Unlock()
		return 0, ctx.Err()
	}
	existing := make(map[string]struct{}, len(q.state.items))
	for _, item := range q.state.items {
		existing[item.VideoID] = struct{}{}
	}
	appendItems := make([]model.Track, 0, min(len(items), autoplayBatch))
	for _, item := range items {
		if item.VideoID == "" {
			continue
		}
		if _, exists := existing[item.VideoID]; exists {
			continue
		}
		item = cleanQueueFlags(item)
		item.Autoplay = true
		appendItems = append(appendItems, item)
		existing[item.VideoID] = struct{}{}
		if len(appendItems) == autoplayBatch {
			break
		}
	}
	if len(appendItems) == 0 {
		q.mu.Unlock()
		return 0, nil
	}
	if resume {
		q.state.stopAtEnd, q.state.refillPaused = false, false
	}
	if q.state.shuffleOrig != nil {
		q.state.shuffleOrig = append(q.state.shuffleOrig, appendItems...)
		// rows the listener is looking at stay where they were added
		if mode == autoplayNearTail {
			q.rng.Shuffle(len(appendItems), func(i, j int) { appendItems[i], appendItems[j] = appendItems[j], appendItems[i] })
		}
	}
	q.state.items = append(q.state.items, appendItems...)
	q.mu.Unlock()
	q.changed()
	q.start(func(ctx context.Context) { q.prime(ctx, gen) })
	return len(appendItems), nil
}

func (q *Queue) wantsAutoplayLocked() bool {
	return q.hooks.Autoplay() && q.state.repeat == model.RepeatOff
}

// Stream resolves a track's audio as playback would, a download first, for
// a share card to cut its sound from.
func (q *Queue) Stream(ctx context.Context, track model.Track) (model.Stream, error) {
	stream, _, err := q.resolve(ctx, track, true)
	if err == nil && stream.InSpotifyPlayer() {
		return model.Stream{}, fmt.Errorf("%w: Spotify keeps the audio of this song to its own player", provider.ErrUnavailable)
	}
	return stream, err
}

// PrefetchStream resolves a track into the shared stream cache without loading it.
func (q *Queue) PrefetchStream(ctx context.Context, track model.Track) {
	if model.ProviderOf(track.VideoID) == model.ProviderSpotify {
		return
	}
	_, _, _ = q.resolve(ctx, track, false)
}

func (q *Queue) fillContinuation(ctx context.Context, generation uint64, token string, queued bool, from *model.QueueContext) {
	p := q.continuationProvider()
	if p == nil {
		return
	}
	var lastEmit time.Time
	pages := 0
	for range maxFillPages {
		if token == "" {
			break
		}
		page, err := p.PlaylistMore(ctx, token)
		if err != nil {
			return
		}
		if len(page.Items) == 0 {
			q.log.Info("playlist continuation ended", "reason", "no playlist members on page", "pages", pages)
			return
		}
		items := cloneTracks(page.Items)
		q.mu.Lock()
		if q.generation != generation {
			q.mu.Unlock()
			return
		}
		incoming := make(map[string]bool, len(items))
		for _, item := range items {
			incoming[item.VideoID] = true
		}
		q.lastBlobFP = "" // rows not yet saved: the next save must be a full one
		q.removeUpcomingDuplicatesLocked(incoming, false)
		if queued {
			for i := range items {
				items[i].QueuedEnd = true
				if from != nil {
					value := string(*from)
					items[i].QueuedFrom = &value
				}
			}
			at := manualBoundary(q.state.items, q.state.current, false)
			q.insertShuffleManualLocked(items, false)
			q.state.items = slices.Insert(q.state.items, at, items...)
		} else {
			if q.state.shuffleOrig != nil {
				q.state.shuffleOrig = append(q.state.shuffleOrig, cloneTracks(items)...)
			}
			q.state.items = append(q.state.items, items...)
			if q.state.shuffleOrig != nil {
				q.shuffleUpcomingLocked()
			}
		}
		// a queued insert always changes the next row; a reshuffle re-primes
		// only when the primed song is no longer next, so shuffled pages do
		// not each pay a fresh network resolve
		reprime := queued
		if !queued && q.state.shuffleOrig != nil && q.primed != nil {
			next, ok := q.nextIndexLocked(false)
			reprime = !ok || q.primed.generation != generation || q.primed.index != next ||
				q.state.items[next].VideoID != q.primed.videoID
		}
		q.mu.Unlock()
		if reprime {
			q.reprime(generation)
		}
		pages++
		if lastEmit.IsZero() || q.now().Sub(lastEmit) >= time.Second {
			q.emitChanged()
			lastEmit = q.now()
		}
		if page.Continuation == nil {
			break
		}
		token = *page.Continuation
	}
	if pages > 0 {
		q.emitChanged()
		q.persistState()
	}
}

func (q *Queue) continuationProvider() provider.Provider {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.state.sourceID != nil {
		if p, ok := q.registry.ForTrack(*q.state.sourceID); ok {
			return p
		}
	}
	p, _ := q.registry.Get(model.ProviderYouTube)
	return p
}

// fetchNow reports that the next song is wanted whole already: the current one
// is ending or short, or is read by the player without holding back.
func (q *Queue) fetchNow() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ending || q.state.current < 0 || q.state.current >= len(q.state.items) {
		return true
	}
	current := q.state.items[q.state.current]
	length := seconds(current.Duration)
	return model.ProviderOf(current.VideoID) != model.ProviderSubsonic || length > 0 && length <= endingWithin
}
