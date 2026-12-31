package state

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestSubsonicShelvesAreTakenInTurn(t *testing.T) {
	items := func(ids ...string) (out []model.BrowseItem) {
		for _, id := range ids {
			out = append(out, model.BrowseItem{ID: id})
		}
		return out
	}
	feed := model.Feed{Sections: []model.Shelf{{Items: items("a", "b", "c")}, {Items: items("x")}}}
	for provider, want := range map[model.Provider]string{model.ProviderSubsonic: "axbc", model.ProviderYouTube: "abcx"} {
		got := ""
		for _, item := range feedItems(feed, provider) {
			got += item.ID
		}
		if got != want {
			t.Errorf("%s: %q, want %q", provider, got, want)
		}
	}
}
