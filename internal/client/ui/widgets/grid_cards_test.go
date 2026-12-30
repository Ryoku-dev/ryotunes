package widgets

import (
	"strconv"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestAGridForgetsCardsLongScrolledPastAndKeepsTheRecent(t *testing.T) {
	var grid Grid
	item := func(i int) model.BrowseItem { return model.BrowseItem{Kind: "album", ID: strconv.Itoa(i)} }
	first := grid.card(item(0))
	for i := 1; i < 10*gridCards; i++ {
		recent := grid.card(item(i))
		// the card before it is still the same one, across a change of generation too
		previous := grid.card(item(i - 1))
		if grid.card(item(i)) != recent || grid.card(item(i-1)) != previous {
			t.Fatalf("card %d changed while in view", i)
		}
	}
	if held := len(grid.cards) + len(grid.older); held > 2*gridCards {
		t.Fatalf("%d cards held, want at most %d", held, 2*gridCards)
	}
	if grid.card(item(0)) == first {
		t.Fatal("a card long scrolled past is still held")
	}
}
