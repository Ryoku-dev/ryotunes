package subsonic

import (
	"slices"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestTopMatchesLeadWithTheNamedArtistAndAlbum(t *testing.T) {
	items := func(titles ...string) []model.BrowseItem {
		out := []model.BrowseItem{}
		for _, title := range titles {
			out = append(out, model.BrowseItem{Title: title})
		}
		return out
	}
	artists, albums := items("The Midnight Choirs", "Midnight Choir"), items("Live", "Midnight Choir Live", "Midnight Choir")
	for query, want := range map[string][]string{
		"midnight choir": {"Midnight Choir", "Midnight Choir"},
		"Midnight Ch":    {"Midnight Choir", "Midnight Choir Live"},
		"gypsy":          {},
		"  ":             {},
	} {
		got := []string{}
		for _, item := range topMatches(query, artists, albums) {
			got = append(got, item.Title)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", query, got, want)
		}
	}
}
