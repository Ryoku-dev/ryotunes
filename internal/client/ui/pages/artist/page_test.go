package artist

import "testing"

// The Spotify shelves must survive the page's rank filter, keep their order
// and keep their names; the YouTube shelves keep theirs too.
func TestSectionRankKeepsTheArtistShelves(t *testing.T) {
	titles := []string{"Albums", "Singles and EPs", "Compilations", "Appears on", "Featured on", "Fans also like"}
	for i, title := range titles {
		rank := sectionRank(title)
		if rank >= 7 {
			t.Fatalf("%q is filtered out of the page (rank %d)", title, rank)
		}
		if i > 0 && rank <= sectionRank(titles[i-1]) {
			t.Fatalf("%q does not sort after %q", title, titles[i-1])
		}
		if got := sectionTitle(title); got != title {
			t.Fatalf("sectionTitle(%q) = %q", title, got)
		}
	}
	if sectionRank("Videos") <= sectionRank("Singles") || sectionRank("Videos") >= sectionRank("Featured on") {
		t.Fatal("Videos lost its place between Singles and Featured on")
	}
	if sectionRank("Latest mixes") < 7 {
		t.Fatal("an unknown shelf should stay filtered out")
	}
}
