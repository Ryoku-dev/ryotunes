package act

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestCanStartRadioSeeds(t *testing.T) {
	for _, test := range []struct {
		provider model.Provider
		kind     string
		want     bool
	}{
		{model.ProviderSpotify, "artist", true},
		{model.ProviderSpotify, "track", true},
		{model.ProviderSpotify, "album", false},
		{model.ProviderYouTube, "artist", true},
		{model.ProviderSubsonic, "album", true},
		{model.ProviderSoundCloud, "artist", false},
	} {
		if got := CanStartRadio(test.provider, test.kind); got != test.want {
			t.Errorf("CanStartRadio(%s, %s) = %v, want %v", test.provider, test.kind, got, test.want)
		}
	}
}
