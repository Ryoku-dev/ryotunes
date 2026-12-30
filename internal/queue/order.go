package queue

import (
	"slices"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func cloneTracks(items []model.Track) []model.Track {
	return append([]model.Track(nil), items...)
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cleanQueueFlags(item model.Track) model.Track {
	item.Queued = false
	item.QueuedEnd = false
	item.QueuedFrom = nil
	item.QueuedBy = nil
	item.Autoplay = false
	return item
}

func upcomingManual(items []model.Track, current int) []model.Track {
	if current < -1 {
		current = -1
	}
	var out []model.Track
	for _, item := range items[min(current+1, len(items)):] {
		if item.Queued || item.QueuedEnd {
			out = append(out, item)
		}
	}
	return out
}

func manualBoundary(items []model.Track, current int, playNext bool) int {
	at := min(max(current+1, 0), len(items))
	for at < len(items) {
		item := items[at]
		if playNext {
			if !item.Queued {
				break
			}
		} else if !item.Queued && !item.QueuedEnd {
			break
		}
		at++
	}
	return at
}

func (q *Queue) prepareManualLocked(items []model.Track, from *model.QueueContext, next bool) []model.Track {
	items = cloneTracks(items)
	prevent := q.hooks != nil && q.hooks.PreventDuplicates()
	seen := make(map[string]bool, len(items))
	out := items[:0]
	for _, item := range items {
		if item.VideoID == "" {
			continue
		}
		if prevent && seen[item.VideoID] {
			continue
		}
		seen[item.VideoID] = true
		item.Queued = next
		item.QueuedEnd = !next
		item.Autoplay = false
		if from == nil {
			item.QueuedFrom = nil
		} else {
			value := string(*from)
			item.QueuedFrom = &value
		}
		out = append(out, item)
	}
	q.removeUpcomingDuplicatesLocked(seen, prevent)
	return out
}

func (q *Queue) removeUpcomingDuplicatesLocked(seen map[string]bool, prevent bool) {
	// Radio suggestions move into the manual block even when manual repeats are allowed.
	for i := len(q.state.items) - 1; i > q.state.current; i-- {
		item := q.state.items[i]
		if !seen[item.VideoID] || !(item.Autoplay || prevent && (item.Queued || item.QueuedEnd)) {
			continue
		}
		q.state.items = slices.Delete(q.state.items, i, i+1)
		for j := len(q.state.shuffleOrig) - 1; j >= 0; j-- {
			orig := q.state.shuffleOrig[j]
			if orig.VideoID == item.VideoID && orig.Autoplay == item.Autoplay && orig.Queued == item.Queued && orig.QueuedEnd == item.QueuedEnd {
				q.state.shuffleOrig = slices.Delete(q.state.shuffleOrig, j, j+1)
				break
			}
		}
	}
}

// forgetShuffledLocked takes rows about to leave the queue out of the unshuffled
// order too, or turning shuffle off would bring them back. Call it while the
// queue still holds them; past says they stand before the playing song. The
// playing song's entry is never taken: a copy of it is not it. Of several
// copies, one of the same kind goes first, from the side the row stood on.
// One walk per pass: a clear can take most of a very long queue.
func (q *Queue) forgetShuffledLocked(rows []model.Track, past bool) {
	if q.state.shuffleOrig == nil || len(rows) == 0 {
		return
	}
	orig := q.state.shuffleOrig
	current := q.shuffleCurrentLocked()
	order := make([]int, 0, len(orig))
	for i := current + 1; i < len(orig); i++ {
		order = append(order, i)
	}
	ahead := len(order)
	for i := min(current, len(orig)) - 1; i >= 0; i-- {
		order = append(order, i)
	}
	if past {
		order = append(order[ahead:], order[:ahead]...)
	}
	type kind struct {
		id                          string
		autoplay, queued, queuedEnd bool
	}
	of := func(item model.Track) kind { return kind{item.VideoID, item.Autoplay, item.Queued, item.QueuedEnd} }
	wanted := make(map[kind]int, len(rows))
	for _, row := range rows {
		wanted[of(row)]++
	}
	taken := make([]bool, len(orig))
	for _, i := range order {
		if key := of(orig[i]); wanted[key] > 0 {
			wanted[key]--
			taken[i] = true
		}
	}
	// a drag can change a row's kind without the unshuffled order knowing
	left := make(map[string]int)
	for key, count := range wanted {
		left[key.id] += count
	}
	for _, i := range order {
		if id := orig[i].VideoID; !taken[i] && left[id] > 0 {
			left[id]--
			taken[i] = true
		}
	}
	kept := orig[:0]
	for i, item := range orig {
		if !taken[i] {
			kept = append(kept, item)
		}
	}
	clear(orig[len(kept):])
	q.state.shuffleOrig = kept
}

func (q *Queue) insertShuffleManualLocked(items []model.Track, next bool) {
	if q.state.shuffleOrig != nil {
		at := manualBoundary(q.state.shuffleOrig, q.shuffleCurrentLocked(), next)
		q.state.shuffleOrig = slices.Insert(q.state.shuffleOrig, at, items...)
	}
}

func (q *Queue) shuffleUpcomingLocked() {
	current := q.state.current
	start := min(current+1, len(q.state.items))
	for start < len(q.state.items) && (q.state.items[start].Queued || q.state.items[start].QueuedEnd) {
		start++
	}
	for i := current + 1; i < start; {
		from := q.state.items[i].QueuedFrom
		if from == nil {
			i++
			continue
		}
		end := i + 1
		for end < start && q.state.items[end].QueuedFrom != nil && *q.state.items[end].QueuedFrom == *from {
			end++
		}
		q.rng.Shuffle(end-i, func(a, b int) { q.state.items[i+a], q.state.items[i+b] = q.state.items[i+b], q.state.items[i+a] })
		i = end
	}
	if start >= len(q.state.items) {
		return
	}
	q.rng.Shuffle(len(q.state.items)-start, func(a, b int) {
		q.state.items[start+a], q.state.items[start+b] = q.state.items[start+b], q.state.items[start+a]
	})
	slices.SortStableFunc(q.state.items[start:], func(a, b model.Track) int {
		switch {
		case a.Autoplay == b.Autoplay:
			return 0
		case a.Autoplay:
			return 1
		default:
			return -1
		}
	})
}

func (q *Queue) shuffleCurrentLocked() int {
	orig := q.state.shuffleOrig
	// a dropped local file can leave the playhead past the last row
	if q.state.current < 0 || q.state.current >= len(q.state.items) {
		return min(q.state.current, len(orig)-1)
	}
	playing := q.state.items[q.state.current]
	index := slices.IndexFunc(orig, func(item model.Track) bool {
		return item.VideoID == playing.VideoID && item.Autoplay == playing.Autoplay && item.Queued == playing.Queued && item.QueuedEnd == playing.QueuedEnd
	})
	if index < 0 {
		// a drag changed its kind since shuffle was turned on
		index = slices.IndexFunc(orig, func(item model.Track) bool { return item.VideoID == playing.VideoID })
	}
	if index < 0 {
		return min(q.state.current, len(orig)-1)
	}
	return index
}

func (q *Queue) unshuffleLocked() {
	orig := q.state.shuffleOrig
	index := q.shuffleCurrentLocked()
	heard := make(map[string]struct{}, q.state.current+1)
	for _, item := range q.state.items[:min(q.state.current+1, len(q.state.items))] {
		heard[item.VideoID] = struct{}{}
	}
	items := cloneTracks(orig)
	for i := len(items) - 1; i > index; i-- {
		if _, ok := heard[items[i].VideoID]; ok {
			items = slices.Delete(items, i, i+1)
		}
	}
	tail := cloneTracks(items[index+1:])
	items = items[:index+1]
	for _, item := range tail {
		if item.Queued || item.QueuedEnd {
			items = append(items, item)
		}
	}
	for _, item := range tail {
		if !item.Queued && !item.QueuedEnd {
			items = append(items, item)
		}
	}
	q.state.items = items
	q.state.current = index
	q.state.playedFrom = index
	q.state.shuffleOrig = nil
}

func (q *Queue) nextIndexLocked(manual bool) (int, bool) {
	if len(q.state.items) == 0 {
		return 0, false
	}
	if q.state.repeat == model.RepeatOne && !manual {
		return q.state.current, true
	}
	from := q.state.current
	if manual {
		from = q.targetLocked()
	}
	if q.state.stopAtEnd && from+1 >= len(q.state.items) {
		return 0, false
	}
	autoplay := manual || q.hooks != nil && q.hooks.Autoplay()
	for i := from + 1; i < len(q.state.items); i++ {
		if autoplay || !q.state.items[i].Autoplay {
			return i, true
		}
	}
	if q.state.repeat == model.RepeatAll || (manual && q.state.repeat == model.RepeatOne) {
		for i := 0; i <= from; i++ {
			if autoplay || !q.state.items[i].Autoplay {
				return i, true
			}
		}
	}
	return 0, false
}
