package daemon

import (
	"context"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

// pagedSongs is a provider that only continues song searches.
type pagedSongs struct {
	provider.Provider
	id model.Provider
}

func (p pagedSongs) ID() model.Provider { return p.id }

func (p pagedSongs) SearchMore(_ context.Context, token string) (model.SearchPage, error) {
	return model.SearchPage{Items: []model.Track{{VideoID: token}}}, nil
}

func TestSongSearchContinuesWhereTheSourcePages(t *testing.T) {
	for id, want := range map[model.Provider]int{
		model.ProviderYouTube: 1, model.ProviderSubsonic: 1, model.ProviderTidal: 0,
	} {
		a := &App{provider: string(id), Providers: provider.NewRegistry(pagedSongs{id: id})}
		page, err := searchPageMore(context.Background(), a, protocol.TokenParams{Token: "next"})
		if err != nil || len(page.Items) != want {
			t.Errorf("%s: %d songs, %v; want %d", id, len(page.Items), err, want)
		}
	}
}
