package widgets

import (
	"strconv"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestAGridForgetsCardsLongScrolledPastAndKeepsTheRecent(t *testing.T) {
	var grid Grid
	item := func(i int) model.BrowseItem { return model.BrowseItem{Kind: "album", ID: strconv.Itoa(i)} }
	// each frame draws a window of cards, scrolled one on from the last
	frame := func(at, shown int) []*Card {
		var out []*Card
		now := time.Unix(int64(at), 0)
		for i := at; i < at+shown; i++ {
			out = append(out, grid.card(item(i), now))
		}
		return out
	}
	// more on screen than a generation holds too
	for _, shown := range []int{40, gridCards + 100} {
		grid = Grid{}
		first := grid.card(item(0), time.Unix(0, 0))
		last := frame(0, shown)
		for at := 1; at < 3*gridCards; at++ {
			next := frame(at, shown)
			for i := range shown - 1 {
				if next[i] != last[i+1] {
					t.Fatalf("%d shown: card %d changed while in view", shown, at+i)
				}
			}
			last = next
		}
		if held := len(grid.cards) + len(grid.older); held > 2*(gridCards+shown) {
			t.Fatalf("%d shown: %d cards held", shown, held)
		}
		if grid.card(item(0), time.Unix(1<<20, 0)) == first {
			t.Fatalf("%d shown: a card long scrolled past is still held", shown)
		}
	}
}
