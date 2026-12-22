package queue

import (
	"context"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// trackLoad is a song being resolved and opened. The queue holds one at most: a newer play
// cancels the older one, so a slow song cannot replace the one chosen after it.
type trackLoad struct {
	index      int
	generation uint64
	paused     bool
	cancel     context.CancelFunc
}

// claimLoadLocked makes index the song being loaded and cancels the load before it.
func (q *Queue) claimLoadLocked(ctx context.Context, index int, paused bool) (context.Context, *trackLoad) {
	if q.loading != nil {
		q.loading.cancel()
	}
	ctx, cancel := context.WithCancel(ctx)
	q.loading = &trackLoad{index: index, generation: q.generation, paused: paused, cancel: cancel}
	return ctx, q.loading
}

func (q *Queue) releaseLoad(load *trackLoad) {
	load.cancel()
	q.mu.Lock()
	if q.loading == load {
		q.loading = nil
	}
	q.mu.Unlock()
}

// dropLoad cancels the load of index, whose song the player already started.
func (q *Queue) dropLoad(index int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.loading != nil && q.loading.index == index {
		q.loading.cancel()
		q.loading = nil
	}
}

// superseded reports that a newer play or a stop took over from load.
func (q *Queue) superseded(load *trackLoad) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.loading != load
}

// targetLocked is the row a skip counts from: the one loading, or else the current one.
// An edited queue moves rows, so a load from before the edit no longer names one.
func (q *Queue) targetLocked() int {
	if q.loading != nil && q.loading.generation == q.generation {
		return q.loading.index
	}
	return q.state.current
}

// open hands a resolved stream to the player, paused if that was asked for while it loaded.
// The player call ignores load's own cancellation, so a nil error always means the song opened.
func (q *Queue) open(ctx context.Context, load *trackLoad, stream model.Stream, startAt float64) error {
	q.player.SetLoudness(stream.LoudnessDB)
	q.mu.Lock()
	current, paused := q.loading == load, load.paused
	q.mu.Unlock()
	if !current {
		return context.Canceled
	}
	return q.player.Load(context.WithoutCancel(ctx), stream, startAt, paused)
}
