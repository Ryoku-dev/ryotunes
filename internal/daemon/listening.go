package daemon

import (
	"context"
	"time"
)

// listeningStep is how often the ledger accrues heard time: five seconds
// is invisible to the disk and loses at most one step when the daemon dies.
const listeningStep = 5 * time.Second

// trackListening keeps the local play ledger honest about time. While a
// song plays it accrues wall time onto that song's newest ledger row in
// five-second steps; pause stops the clock, a new song starts counting for
// its own row, and nothing leaves the machine: the ledger is the recap's
// only source.
func (a *App) trackListening(ctx context.Context) {
	ticker := time.NewTicker(listeningStep)
	defer ticker.Stop()
	var video string
	var since time.Time
	accrue := func(until time.Time) {
		if video == "" || since.IsZero() {
			return
		}
		elapsed := until.Sub(since)
		if elapsed <= 0 {
			return
		}
		if err := a.Store.AddListenMs(video, elapsed.Milliseconds()); err != nil {
			a.Log.Warn("accruing listened time", "error", err)
		}
	}
	for {
		select {
		case <-ctx.Done():
			accrue(time.Now())
			return
		case now := <-ticker.C:
			playback := a.Queue.Playback()
			playing := playback.Now != nil && playback.Advancing()
			if !playing {
				accrue(now)
				video, since = "", time.Time{}
				continue
			}
			id := playback.Now.VideoID
			accrue(now)
			video, since = id, now
		}
	}
}
