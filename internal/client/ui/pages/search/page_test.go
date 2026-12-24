package search

import "testing"

// A failed search used to be asked again on every frame.
func TestAFailedSearchIsNotAskedAgain(t *testing.T) {
	p := &page{query: "x"}
	for tab := range searchTabs {
		p.selected = tab
		if p.selectedSettled() {
			t.Fatalf("tab %d has no answer yet", tab)
		}
		p.mixed.error, p.tracks.error = "HTTP 403", "HTTP 403"
		for i := range p.cards {
			p.cards[i].error = "HTTP 403"
		}
		if !p.selectedSettled() {
			t.Fatalf("tab %d would ask again on the next frame", tab)
		}
		p.invalidateResults()
	}
}
