package widgets

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestCollectionLinkForArtists(t *testing.T) {
	for _, test := range []struct {
		id   string
		want string
	}{
		{"spotify:artist:0OdUWJ0sBjDrqHygGUXeCF", "https://open.spotify.com/artist/0OdUWJ0sBjDrqHygGUXeCF"},
		{"UCkA2M8xJQ6nR5vT9sP3wL7q", "https://music.youtube.com/channel/UCkA2M8xJQ6nR5vT9sP3wL7q"},
		{"tidal:artist:789", "https://tidal.com/browse/artist/789"},
	} {
		if got := CollectionLink(model.BrowseItem{Kind: "artist", ID: test.id}); got != test.want {
			t.Errorf("CollectionLink(%q) = %q, want %q", test.id, got, test.want)
		}
	}
}
