package chrome

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestBandAndAlbumOfTheSameNameBothShow(t *testing.T) {
	named := func(kind, title string) model.BrowseItem {
		return model.BrowseItem{Kind: kind, ID: kind + ":" + title, Title: title}
	}
	result := model.SearchAll{Top: []model.BrowseItem{named("artist", "Midnight Choir"), named("album", "Midnight Choir")}}
	for _, title := range []string{"a", "b", "c", "d", "e", "f"} {
		result.Songs = append(result.Songs, named("song", title))
	}
	result.Artists = []model.BrowseItem{named("artist", "Midnight Choir")}
	hits := topSearchHits(result)
	groups := map[string]int{}
	for _, hit := range hits {
		groups[hit.group]++
	}
	if len(hits) != topSearchSuggestions || groups["Artists"] != 1 || groups["Albums"] != 1 || groups["Songs"] != 4 {
		t.Fatalf("groups = %v", groups)
	}
}
