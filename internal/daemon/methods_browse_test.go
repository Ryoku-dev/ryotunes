package daemon

import (
	"errors"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

func spotifyShelf(title string) model.Feed {
	return model.Feed{Sections: []model.Shelf{{Title: title, Items: []model.BrowseItem{{Kind: "playlist", ID: "spotify:playlist:x", Title: title}}}}}
}

// SP-3: a YouTube Home failure no longer hides a signed-in Spotify's shelves.
func TestHomeSurvivesYouTubeFailure(t *testing.T) {
	extras := []homeContribution{{id: model.ProviderSpotify, feed: spotifyShelf("Made for you")}}
	feed, err := mergeHome(model.ProviderSpotify, model.Feed{}, errors.New("youtube offline"), extras)
	if err != nil {
		t.Fatalf("Home failed even though Spotify loaded: %v", err)
	}
	if len(feed.Sections) != 1 || feed.Sections[0].Title != "Made for you" {
		t.Fatalf("feed = %+v, want the Spotify shelves", feed)
	}
}

// When everything fails, the selected provider's error is what the user sees.
func TestHomeReportsSelectedFailureWhenAllFail(t *testing.T) {
	extras := []homeContribution{{id: model.ProviderSpotify, err: provider.ErrSignInRequired}}
	_, err := mergeHome(model.ProviderSpotify, model.Feed{}, errors.New("youtube offline"), extras)
	if err == nil {
		t.Fatal("expected an error when every source failed")
	}
}

// With Spotify selected and both loading, Spotify's shelves lead the merged feed.
func TestHomeSelectedSpotifyLeads(t *testing.T) {
	yt := model.Feed{Sections: []model.Shelf{{Title: "YouTube shelf"}}}
	extras := []homeContribution{{id: model.ProviderSpotify, feed: spotifyShelf("Spotify shelf")}}
	feed, err := mergeHome(model.ProviderSpotify, yt, nil, extras)
	if err != nil {
		t.Fatal(err)
	}
	if len(feed.Sections) != 2 || feed.Sections[0].Title != "Spotify shelf" {
		t.Fatalf("feed = %+v, want Spotify first then YouTube", feed)
	}
}

// A YouTube error still surfaces when no signed-in extra succeeds.
func TestHomeYouTubeErrorWhenNoExtras(t *testing.T) {
	_, err := mergeHome(model.ProviderYouTube, model.Feed{}, errors.New("youtube offline"), nil)
	if err == nil {
		t.Fatal("expected the YouTube error when nothing else loaded")
	}
}
