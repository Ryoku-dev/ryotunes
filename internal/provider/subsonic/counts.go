package subsonic

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

// A Subsonic search carries no totals. Fetching every match to count it costs
// megabytes on a large library, so the end of each list is found by asking for
// single results at ever further offsets and then halving the gap. One request
// probes songs, albums and artists together.

const (
	countJump   = 512
	countLimit  = 1 << 24
	countCached = 100
	countFresh  = 5 * time.Minute
)

type countEntry struct {
	counts model.SearchCounts
	at     time.Time
}

// SearchCounts counts the songs, albums and artists a search matches. A new
// count stops the one before it.
func (p *Provider) SearchCounts(ctx context.Context, q string) (model.SearchCounts, error) {
	s, err := p.current()
	if err != nil {
		return model.SearchCounts{}, err
	}
	key := s.Server + "\x00" + s.Salt + "\x00" + strings.ToLower(strings.TrimSpace(q))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p.mu.Lock()
	if p.stopCount != nil {
		p.stopCount()
	}
	p.stopCount = cancel
	cached, ok := p.counts[key]
	p.mu.Unlock()
	if ok && time.Since(cached.at) < countFresh {
		return cached.counts, nil
	}
	counts, err := p.count(ctx, q)
	if err != nil {
		return model.SearchCounts{}, err
	}
	p.mu.Lock()
	if p.counts == nil || len(p.counts) >= countCached {
		p.counts = map[string]countEntry{}
	}
	p.counts[key] = countEntry{counts: counts, at: time.Now()}
	p.mu.Unlock()
	return counts, nil
}

// bound narrows one list's length: there is a result at low-1 and, once high is
// known, none at high-1 or beyond.
type bound struct{ low, high, total int }

// probe is the offset to ask for next, or false once the length is known.
func (b *bound) probe() (int, bool) {
	switch {
	case b.high == 0:
		return max(countJump, b.low*4) - 1, true
	case b.high-b.low > 1:
		return (b.low+b.high)/2 - 1, true
	}
	b.total = b.low
	return 0, false
}

func (p *Provider) count(ctx context.Context, q string) (model.SearchCounts, error) {
	first, err := p.search(ctx, q, 0)
	if err != nil {
		return model.SearchCounts{}, err
	}
	found := first.SearchResult3
	var bounds [3]bound
	for i, n := range []int{len(found.Song), len(found.Album), len(found.Artist)} {
		// a page that is not full is the whole list
		bounds[i] = bound{low: n, high: n + 1}
		if n >= searchPage {
			bounds[i].high = 0
		}
	}
	names := [3]string{"song", "album", "artist"}
	for {
		values := url.Values{"query": {q}}
		var asked [3]int
		open := false
		for i := range bounds {
			offset, more := bounds[i].probe()
			count := "0"
			if more {
				asked[i], open, count = offset+1, true, "1"
			}
			values.Set(names[i]+"Count", count)
			values.Set(names[i]+"Offset", strconv.Itoa(offset))
		}
		if !open {
			return model.SearchCounts{Songs: bounds[0].total, Albums: bounds[1].total, Artists: bounds[2].total}, nil
		}
		out, err := p.api(ctx, "search3", values)
		if err != nil {
			return model.SearchCounts{}, err
		}
		got := out.SearchResult3
		for i, n := range []int{len(got.Song), len(got.Album), len(got.Artist)} {
			switch {
			case asked[i] == 0:
			case n > 0 && asked[i] >= countLimit:
				// a server that ignores the offset would answer for ever
				return model.SearchCounts{}, errors.New("the Subsonic server's search has no end")
			case n > 0:
				bounds[i].low = asked[i]
			default:
				bounds[i].high = asked[i]
			}
		}
	}
}

var _ baseprovider.SearchCounter = (*Provider)(nil)
