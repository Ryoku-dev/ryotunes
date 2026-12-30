package queue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

// Queue owns queue ordering and the active player transport.
type Queue struct {
	mu sync.Mutex
	// primeRunMu serializes whole primes, so two never resolve at once or
	// interleave their mpv steps; it is held across the network resolve
	primeRunMu sync.Mutex
	// primeMu guards only the short mpv lookahead steps (clear, prefetch and
	// primed write), so a reprime never waits on an in-flight resolve
	primeMu  sync.Mutex
	player   Transport
	registry *provider.Registry
	persist  Persist
	hooks    Hooks
	ratings  Ratings
	bus      bus.Sink
	log      *slog.Logger
	rng      *rand.Rand
	now      func() time.Time
	state    state

	volume           int
	stopAfterCurrent bool
	autoplayFetch    *uint64
	position         float64
	duration         float64
	playing          bool
	streamClient     string
	pendingSeek      float64
	pendingSeekID    string
	playedRecorded   bool
	retriedTrackID   string
	heard            float64 // seconds listened to of the open song
	heardAt          float64 // position they were last counted from, -1 none
	caching          bool    // the player was told to buffer all of it
	primed           *primedLookahead
	// ending is set in the last endingWithin seconds of a song.
	ending           bool
	inSpotifyPlayer  bool // the current song plays in Spotify's own player
	primeEpoch       uint64
	lastBotBlock     time.Time
	lastPositionSave time.Time
	lastBlobFP       string
	// persistMu keeps a save's snapshot and its writes together, so a slow save
	// of an older queue cannot land on top of a newer one.
	persistMu    sync.Mutex
	generation   uint64
	pendingStart *playbackStart
	// silent is set from the moment a song is opened until it can be heard, and
	// loadingShown is what the last playback state said about it.
	silent       bool
	loadingShown bool
	stateMu      sync.Mutex
	loading      *trackLoad

	ctx         context.Context
	cancel      context.CancelFunc
	lifecycleMu sync.Mutex
	closing     bool
	wg          sync.WaitGroup
	closed      chan struct{}
}

// New restores queue state, applies the saved volume, and starts the player event pump.
func New(o Options) (*Queue, error) {
	if o.Player == nil {
		return nil, errors.New("queue: nil player")
	}
	if o.Registry == nil {
		return nil, errors.New("queue: nil provider registry")
	}
	if o.Bus == nil {
		o.Bus = bus.Discard
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Rand == nil {
		o.Rand = rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), uint64(time.Now().UnixNano()>>1)))
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	queueCtx, cancel := context.WithCancel(context.Background())
	q := &Queue{
		player: o.Player, persist: o.Persist, hooks: o.Hooks, ratings: o.Ratings, bus: o.Bus,
		log: o.Log, rng: o.Rand, now: o.Now, volume: 100,
		state: state{repeat: model.RepeatOff}, ctx: queueCtx, cancel: cancel,
		closed: make(chan struct{}),
	}
	q.registry = o.Registry
	q.restore()
	if err := q.player.SetVolume(q.volume); err != nil {
		cancel()
		return nil, fmt.Errorf("restore volume: %w", err)
	}
	var next *model.Track
	if len(q.state.items) > 0 {
		if index, ok := q.nextIndexLocked(false); ok && index != q.state.current {
			track := q.state.items[index]
			next = &track
		}
	}
	q.start(func(context.Context) { q.pump() })
	q.emitRestored()
	if next != nil && model.ProviderOf(next.VideoID) != model.ProviderSpotify {
		// Only the stream cache is filled: nothing plays yet, so mpv gets no
		// lookahead, and a row that fails now stays in the queue.
		q.start(func(ctx context.Context) { _, _, _ = q.resolve(ctx, *next, true) })
	}
	return q, nil
}

// RestoreAutoplayMetadata repairs saved mixes from before queue bylines were parsed.
func (q *Queue) RestoreAutoplayMetadata(fetch func(context.Context, []string) ([]model.Track, error)) {
	q.mu.Lock()
	var ids []string
	for _, t := range q.state.items {
		if t.Autoplay && t.Artists == "" && model.ProviderOf(t.VideoID) == model.ProviderYouTube {
			ids = append(ids, t.VideoID)
		}
	}
	q.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	q.start(func(ctx context.Context) {
		for batch := range slices.Chunk(ids, autoplayBatch) {
			rows, err := fetch(ctx, batch)
			if err != nil {
				q.log.Info("could not restore autoplay metadata", "error", err)
				return
			}
			byID := make(map[string]model.Track, len(rows))
			for _, t := range rows {
				byID[t.VideoID] = t
			}
			q.mu.Lock()
			changed, current := false, false
			for index, items := range [][]model.Track{q.state.items, q.state.shuffleOrig} {
				for i := range items {
					t := &items[i]
					m := byID[t.VideoID]
					if !t.Autoplay || t.Artists != "" || m.Artists == "" {
						continue
					}
					t.Artists, t.ArtistID, t.ArtistRuns = m.Artists, m.ArtistID, m.ArtistRuns
					t.Album, t.AlbumID = cmp.Or(t.Album, m.Album), cmp.Or(t.AlbumID, m.AlbumID)
					t.PlayCount, t.Likes = cmp.Or(t.PlayCount, m.PlayCount), cmp.Or(t.Likes, m.Likes)
					t.Duration, t.Thumbnail = cmp.Or(t.Duration, m.Duration), cmp.Or(t.Thumbnail, m.Thumbnail)
					changed = true
					current = current || index == 0 && i == q.state.current
				}
			}
			q.mu.Unlock()
			if changed {
				q.changed()
			}
			if current {
				q.bus.Emit(protocol.EventNowPlaying, q.Playback().Now)
			}
		}
	})
}

// Close cancels and joins every queue-owned background operation.
func (q *Queue) Close() {
	q.persistPosition(true)
	q.lifecycleMu.Lock()
	if q.closing {
		q.lifecycleMu.Unlock()
		q.wg.Wait()
		return
	}
	q.closing = true
	q.cancel()
	close(q.closed)
	q.lifecycleMu.Unlock()
	q.wg.Wait()
}

func (q *Queue) start(fn func(context.Context)) {
	q.lifecycleMu.Lock()
	if q.closing {
		q.lifecycleMu.Unlock()
		return
	}
	q.wg.Add(1)
	q.lifecycleMu.Unlock()
	go func() {
		defer q.wg.Done()
		fn(q.ctx)
	}()
}

// Snapshot returns a detached complete queue snapshot.
func (q *Queue) Snapshot() model.QueueSnapshot {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.snapshotLocked()
}

// Playback returns the current transport snapshot.
func (q *Queue) Playback() model.PlaybackSnapshot {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.playbackLocked()
}

// Play replaces the context with one seed while retaining upcoming manual rows.
func (q *Queue) Play(ctx context.Context, item model.Track) error {
	return q.play(ctx, item, false, nil)
}

// PlayAt starts at the handoff position on the first audible frame.
func (q *Queue) PlayAt(ctx context.Context, item model.Track, position float64) error {
	if !(position >= 0 && position <= 1e8) {
		return errors.New("invalid playback position")
	}
	return q.play(ctx, item, false, &position)
}

func (q *Queue) play(ctx context.Context, item model.Track, paused bool, position *float64) error {
	if item.VideoID == "" {
		return errNothingToPlay
	}
	q.mu.Lock()
	manual := upcomingManual(q.state.items, q.state.current)
	q.generation++
	q.state = state{items: append([]model.Track{cleanQueueFlags(item)}, manual...), repeat: q.state.repeat, radioSeed: item.VideoID, radio: model.ProviderOf(item.VideoID) == model.ProviderRadio}
	q.stopAfterCurrent = false
	q.primed = nil
	q.mu.Unlock()
	q.player.ClearLookahead()
	q.changed()
	return q.playIndexAt(ctx, 0, paused, position)
}

// PlayPlaylist replaces the context with a collection and optionally walks its continuation.
func (q *Queue) PlayPlaylist(ctx context.Context, items []model.Track, start *int, sourceID, sourceName *string, shuffle bool, continuation *string) error {
	if len(items) == 0 {
		return errors.New("playlist has no tracks")
	}
	index := 0
	if start != nil {
		index = *start
	}
	if index < 0 || index >= len(items) {
		return errors.New("queue index out of range")
	}
	items, index, _ = dropUnplayable(cloneTracks(items), index, index)
	random := shuffle && start == nil
	if random && len(items) > 0 {
		index = 0 // picked under the lock, which guards the rng
	}
	if index < 0 {
		return errNothingToPlay
	}
	for i := range items {
		items[i] = cleanQueueFlags(items[i])
	}
	q.mu.Lock()
	if random {
		// no row picked: a shuffle opens on a random song, as 1.x did
		index = q.rng.IntN(len(items))
	}
	manual := upcomingManual(q.state.items, q.state.current)
	ordered := slices.Insert(cloneTracks(items), index+1, manual...)
	if random {
		// the opener goes first so every other song is still ahead of it
		opener := items[index]
		items = slices.Insert(slices.Delete(items, index, index+1), 0, opener)
		index = 0
	}
	items = slices.Insert(items, index+1, manual...)
	q.generation++
	gen := q.generation
	q.lastBlobFP = "" // saved below, but a move may get there first
	q.state = state{items: items, current: index, playedFrom: index, repeat: q.state.repeat, sourceID: cloneString(sourceID), sourceName: cloneString(sourceName)}
	if sourceID != nil {
		q.state.radioSeed = *sourceID
	} else if len(items)-len(manual) == 1 && (continuation == nil || *continuation == "") {
		q.state.radioSeed = items[index].VideoID
	}
	if shuffle {
		q.state.shuffleOrig = ordered
		q.shuffleUpcomingLocked()
	}
	q.stopAfterCurrent = false
	q.primed = nil
	q.mu.Unlock()
	q.player.ClearLookahead()
	q.changed()
	if continuation != nil && *continuation != "" {
		q.start(func(ctx context.Context) { q.fillContinuation(ctx, gen, *continuation, false, nil) })
	}
	return q.playIndex(ctx, index, false)
}

// PlayIndex starts one existing queue row.
func (q *Queue) PlayIndex(ctx context.Context, index int) error {
	return q.playIndex(ctx, index, false)
}

// PlayNext inserts tracks at the FIFO play-next boundary.
func (q *Queue) PlayNext(items []model.Track, from *model.QueueContext) error {
	q.mu.Lock()
	wasEmpty := len(q.state.items) == 0
	q.mu.Unlock()
	if err := q.enqueue(items, from, true); err != nil {
		return err
	}
	if wasEmpty && len(items) > 0 {
		return q.playIndex(q.ctx, 0, false)
	}
	return nil
}

// AddToQueue inserts tracks at the back of the manual block and walks an optional continuation.
func (q *Queue) AddToQueue(ctx context.Context, items []model.Track, from *model.QueueContext, continuation *string) error {
	q.mu.Lock()
	wasEmpty := len(q.state.items) == 0
	q.mu.Unlock()
	if err := q.enqueue(items, from, false); err != nil {
		return err
	}
	q.mu.Lock()
	gen := q.generation
	q.mu.Unlock()
	if continuation != nil && *continuation != "" {
		q.start(func(ctx context.Context) { q.fillContinuation(ctx, gen, *continuation, true, from) })
	}
	if wasEmpty && len(items) > 0 {
		return q.playIndex(ctx, 0, false)
	}
	return nil
}

func (q *Queue) enqueue(items []model.Track, from *model.QueueContext, next bool) error {
	if len(items) == 0 {
		return nil
	}
	q.mu.Lock()
	items = q.prepareManualLocked(items, from, next)
	if len(items) == 0 {
		q.mu.Unlock()
		return nil
	}
	at := manualBoundary(q.state.items, q.state.current, next)
	q.state.items = slices.Insert(q.state.items, at, items...)
	q.insertShuffleManualLocked(items, next)
	q.generation++
	gen := q.generation
	q.mu.Unlock()
	q.start(func(context.Context) { q.changed() })
	q.reprime(gen)
	return nil
}

// reprime drops the stale lookahead at once, then primes the new next row, so
// mpv cannot start a song the queue just moved, removed or shuffled away. It
// bumps the prime epoch to retire an in-flight resolve and takes only primeMu,
// never primeRunMu, so queue edits do not wait on the network.
func (q *Queue) reprime(generation uint64) {
	q.primeMu.Lock()
	q.mu.Lock()
	q.primeEpoch++
	q.primed = nil
	q.mu.Unlock()
	q.player.ClearLookahead()
	q.primeMu.Unlock()
	q.start(func(ctx context.Context) { q.prime(ctx, generation) })
}

// MoveInQueue keeps playback attached to the same track across a move.
func (q *Queue) MoveInQueue(from, to int) error {
	q.mu.Lock()
	if from < 0 || to < 0 || from >= len(q.state.items) || to >= len(q.state.items) {
		q.mu.Unlock()
		return errors.New("queue index out of range")
	}
	item := q.state.items[from]
	current := q.state.current
	target := q.state.items[to]
	if from < current && to == current {
		target = model.Track{Queued: true}
	}
	if from != current && to >= current && (item.Queued != target.Queued || item.QueuedEnd != target.QueuedEnd || item.Autoplay != target.Autoplay) {
		if !target.Queued && !target.QueuedEnd {
			item.QueuedFrom, item.QueuedBy = nil, nil
		}
		item.Queued, item.QueuedEnd, item.Autoplay = target.Queued, target.QueuedEnd, target.Autoplay
	}
	q.state.items = slices.Delete(q.state.items, from, from+1)
	q.state.items = slices.Insert(q.state.items, to, item)
	switch {
	case from == current:
		q.state.current = to
		for i := to + 1; i <= current; i++ {
			t := &q.state.items[i]
			t.Queued, t.QueuedEnd, t.Autoplay = true, false, false
		}
	case from < current && to >= current:
		q.state.current--
	case from > current && to <= current:
		q.state.current++
	}
	switch {
	case from < q.state.playedFrom && to >= q.state.playedFrom:
		q.state.playedFrom--
	case from >= q.state.playedFrom && to < q.state.playedFrom:
		q.state.playedFrom++
	}
	q.state.playedFrom = min(q.state.playedFrom, max(0, q.state.current))
	q.generation++
	gen := q.generation
	q.mu.Unlock()
	q.changed()
	q.reprime(gen)
	return nil
}

// RemoveFromQueue removes a non-current row and adjusts queue pointers.
func (q *Queue) RemoveFromQueue(index int) error {
	q.mu.Lock()
	if index < 0 || index >= len(q.state.items) || index == q.state.current {
		q.mu.Unlock()
		return errors.New("current queue item cannot be removed")
	}
	// or turning shuffle off would bring it back
	removed := q.state.items[index].VideoID
	if at := slices.IndexFunc(q.state.shuffleOrig, func(item model.Track) bool { return item.VideoID == removed }); at >= 0 {
		q.state.shuffleOrig = slices.Delete(q.state.shuffleOrig, at, at+1)
	}
	q.state.items = slices.Delete(q.state.items, index, index+1)
	if index < q.state.current {
		q.state.current--
	}
	if index < q.state.playedFrom {
		q.state.playedFrom--
	}
	q.generation++
	gen := q.generation
	q.mu.Unlock()
	q.changed()
	q.reprime(gen)
	return nil
}

// StopQueueHere retains the selected row and makes the shortened queue finite.
func (q *Queue) StopQueueHere(index int, videoID string) error {
	return q.trimAfter(index, videoID, true)
}

// ClearQueueFromHere removes the tail and waits for the listener to resume refills.
func (q *Queue) ClearQueueFromHere(index int, videoID string) error {
	return q.trimAfter(index, videoID, false)
}

func (q *Queue) trimAfter(index int, videoID string, stop bool) error {
	q.mu.Lock()
	if index < 0 || index >= len(q.state.items) || index < q.state.current || videoID == "" || q.state.items[index].VideoID != videoID {
		q.mu.Unlock()
		return errors.New("That queue row is no longer current or upcoming")
	}
	q.state.items = slices.Delete(q.state.items, index+1, len(q.state.items))
	if q.state.shuffleOrig != nil {
		kept := make(map[string]int, len(q.state.items))
		for _, item := range q.state.items {
			kept[item.VideoID]++
		}
		q.state.shuffleOrig = slices.DeleteFunc(q.state.shuffleOrig, func(item model.Track) bool {
			if kept[item.VideoID] == 0 {
				return true
			}
			kept[item.VideoID]--
			return false
		})
	}
	q.state.stopAtEnd, q.state.refillPaused = stop, !stop
	q.generation++
	gen := q.generation
	q.mu.Unlock()
	q.reprime(gen)
	q.changed()
	return nil
}

// ClearQueued removes all upcoming manually queued rows.
func (q *Queue) ClearQueued() {
	q.mu.Lock()
	start := min(max(q.state.current+1, 0), len(q.state.items))
	prefix := cloneTracks(q.state.items[:start])
	for _, item := range q.state.items[start:] {
		if !item.Queued && !item.QueuedEnd {
			prefix = append(prefix, item)
		}
	}
	q.state.items = prefix
	q.generation++
	gen := q.generation
	q.mu.Unlock()
	q.changed()
	q.reprime(gen)
}

// Next advances manually, treating repeat-one as repeat-all so the user can leave the loop.
func (q *Queue) Next(ctx context.Context) error {
	q.mu.Lock()
	index, ok := q.nextIndexLocked(true)
	q.mu.Unlock()
	if ok {
		return q.playIndex(ctx, index, false)
	}
	if q.extendAutoplay(ctx) > 0 {
		q.mu.Lock()
		index = q.targetLocked() + 1
		q.mu.Unlock()
		return q.playIndex(ctx, index, false)
	}
	return q.Stop()
}

// Prev restarts after five seconds; otherwise it moves to the previous row.
func (q *Queue) Prev(ctx context.Context) error {
	q.mu.Lock()
	loading := q.loading != nil
	index := max(0, q.targetLocked()-1)
	q.mu.Unlock()
	// while a skip loads, the position still belongs to the song being left
	if !loading && q.player.Position() >= previousRestart.Seconds() {
		return q.Seek(0)
	}
	return q.playIndex(ctx, index, false)
}

// ToggleShuffle toggles upcoming-row shuffling and returns the resulting state.
func (q *Queue) ToggleShuffle() bool {
	q.mu.Lock()
	if len(q.state.items) == 0 {
		q.mu.Unlock()
		return false
	}
	if q.state.shuffleOrig == nil {
		q.state.shuffleOrig = cloneTracks(q.state.items)
		q.shuffleUpcomingLocked()
	} else {
		q.unshuffleLocked()
	}
	q.generation++
	gen := q.generation
	enabled := q.state.shuffleOrig != nil
	q.mu.Unlock()
	q.changed()
	q.reprime(gen)
	return enabled
}

// SetRepeat changes repeat behavior.
func (q *Queue) SetRepeat(mode model.RepeatMode) error {
	if mode != model.RepeatOff && mode != model.RepeatAll && mode != model.RepeatOne {
		return errors.New("invalid repeat mode")
	}
	q.mu.Lock()
	q.state.repeat = mode
	disarmed := mode == model.RepeatOne && q.stopAfterCurrent
	if disarmed {
		q.stopAfterCurrent = false
	}
	gen := q.generation
	q.mu.Unlock()
	if disarmed {
		q.bus.Emit(protocol.EventStopAfterCurrent, false)
	}
	q.changed()
	// repeat-one loops the current row, so its lookahead must not play on
	q.reprime(gen)
	return nil
}

// SetStopAfterCurrent arms or disarms the one-shot EOF stop.
func (q *Queue) SetStopAfterCurrent(enabled bool) {
	q.mu.Lock()
	q.stopAfterCurrent = enabled
	if enabled && q.state.repeat == model.RepeatOne {
		q.state.repeat = model.RepeatOff
	}
	q.mu.Unlock()
	q.bus.Emit(protocol.EventStopAfterCurrent, enabled)
	q.changed()
}

// the host sends its position several times a second; seeking on each one would stutter
const followDriftSeconds = 2.0

// Follow brings playback to track at position, the way a Listen Together guest follows its host. A
// track already open is never reloaded, since that restarts the song and counts another play, and it
// seeks only when it drifted. A paused host opens the track paused.
func (q *Queue) Follow(ctx context.Context, track model.Track, position float64, playing bool) error {
	if !q.isLoaded(track.VideoID) {
		if err := q.play(ctx, track, !playing, nil); err != nil {
			return err
		}
		if position > 0 {
			if err := q.Seek(position); err != nil {
				return err
			}
		}
	} else if math.Abs(q.Playback().Position-position) > followDriftSeconds {
		if err := q.Seek(position); err != nil {
			return err
		}
	}
	if !playing {
		return q.Pause()
	}
	return q.PlayTransport(ctx)
}

func (q *Queue) isLoaded(videoID string) bool {
	if q.player.Idle() {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.state.current >= 0 && q.state.current < len(q.state.items) && q.state.items[q.state.current].VideoID == videoID
}

// PlayTransport resumes playback, loading a restored queue first when needed.
func (q *Queue) PlayTransport(ctx context.Context) error {
	q.mu.Lock()
	has := len(q.state.items) > 0
	index := q.state.current
	loading := q.loading != nil
	if loading {
		q.loading.paused = false
	}
	q.mu.Unlock()
	if q.player.Idle() && has && !loading {
		return q.playIndex(ctx, index, false)
	}
	return q.player.Play()
}

// Pause pauses playback and flushes its restorable position.
func (q *Queue) Pause() error {
	q.mu.Lock()
	if q.loading != nil {
		q.loading.paused = true
	}
	q.mu.Unlock()
	if err := q.player.Pause(); err != nil {
		return err
	}
	q.persistPosition(true)
	return nil
}

// TogglePause toggles playback, loading a restored queue first when needed.
func (q *Queue) TogglePause(ctx context.Context) error {
	if q.player.Idle() {
		return q.PlayTransport(ctx)
	}
	q.mu.Lock()
	if q.loading != nil {
		q.loading.paused = !q.player.Paused()
	}
	q.mu.Unlock()
	return q.player.TogglePause()
}

// Stop stops playback and drops a song that is still loading.
func (q *Queue) Stop() error {
	q.mu.Lock()
	if q.loading != nil {
		q.loading.cancel()
		q.loading = nil
	}
	q.mu.Unlock()
	for _, p := range q.registry.All() {
		if p, ok := p.(provider.Fetcher); ok {
			p.Forget()
		}
	}
	q.persistPosition(true)
	return q.player.Stop()
}

// RemoveIf drops every row whose id matches. The song playing keeps playing if
// its row stays; if not, playback stops on the next row that does. It reports
// whether anything was dropped.
func (q *Queue) RemoveIf(match func(id string) bool) (bool, error) {
	gone := func(item model.Track) bool { return match(item.VideoID) }
	q.mu.Lock()
	if !slices.ContainsFunc(q.state.items, gone) {
		q.mu.Unlock()
		return false, nil
	}
	items := q.state.items
	kept := make([]model.Track, 0, len(items))
	current, playedFrom, lost := 0, 0, false
	for i, item := range items {
		if i == q.state.current {
			current, lost = len(kept), gone(item)
		}
		if gone(item) {
			continue
		}
		if i <= q.state.playedFrom {
			playedFrom = len(kept)
		}
		kept = append(kept, item)
	}
	current = clampIndex(min(current, len(kept)-1), len(kept))
	q.state.items, q.state.current, q.state.playedFrom = kept, current, min(playedFrom, current)
	if q.state.shuffleOrig != nil {
		q.state.shuffleOrig = slices.DeleteFunc(q.state.shuffleOrig, gone)
	}
	if len(kept) == 0 {
		q.state, lost = state{repeat: q.state.repeat}, true
	}
	// whatever is loading, filling or priming for the old rows is now stale
	q.generation++
	gen := q.generation
	q.lastBlobFP = ""
	if lost {
		q.primed, q.pendingStart, q.pendingSeek, q.pendingSeekID = nil, nil, 0, ""
		q.position, q.duration, q.playing, q.streamClient, q.stopAfterCurrent = 0, 0, false, "", false
	}
	now := q.nowPlayingLocked()
	q.mu.Unlock()
	if !lost {
		q.changed()
		q.reprime(gen)
		return true, nil
	}
	err := q.Stop()
	q.bus.Emit(protocol.EventNowPlaying, now)
	q.bus.Emit(protocol.EventPlaybackState, protocol.PlaybackStatePaused)
	q.bus.Emit(protocol.EventPosition, protocol.PositionEvent{})
	q.changed()
	return true, err
}

// Seek seeks to a finite non-negative position.
func (q *Queue) Seek(position float64) error {
	if math.IsNaN(position) || math.IsInf(position, 0) || position < 0 {
		return errors.New("Seek position must be a non-negative finite number.")
	}
	if err := q.player.Seek(position); err != nil {
		return err
	}
	q.mu.Lock()
	q.position = position
	q.mu.Unlock()
	q.persistPosition(true)
	q.bus.Emit(protocol.EventPosition, protocol.PositionEvent{Position: position})
	return nil
}

// SetVolume validates and applies a volume percentage.
func (q *Queue) SetVolume(percent int) error {
	if percent < 0 || percent > 100 {
		return errors.New("Volume must be between 0 and 100.")
	}
	if err := q.player.SetVolume(percent); err != nil {
		return err
	}
	q.mu.Lock()
	q.volume = percent
	q.mu.Unlock()
	if q.persist != nil {
		if err := q.persist.Set(volumeKey, strconv.Itoa(percent)); err != nil {
			q.log.Warn("persisting volume", "error", err)
		}
	}
	q.bus.Emit(protocol.EventVolume, percent)
	return nil
}
