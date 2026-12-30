package chrome

import (
	"slices"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestSubsonicTakesASignedOutPlace(t *testing.T) {
	const (
		yt = model.ProviderYouTube
		sp = model.ProviderSpotify
		sc = model.ProviderSoundCloud
		td = model.ProviderTidal
		ss = model.ProviderSubsonic
	)
	var nobody, server, spotifyAndTidal, everyone state.State
	server.Subsonic.SignedIn = true
	spotifyAndTidal.Subsonic.SignedIn, spotifyAndTidal.Spotify.SignedIn, spotifyAndTidal.Tidal.SignedIn = true, true, true
	everyone = spotifyAndTidal
	everyone.Auth.SignedIn, everyone.SoundCloud.SignedIn = true, true
	for name, c := range map[string]struct {
		snapshot state.State
		active   model.Provider
		want     []model.Provider
	}{
		"no server":                 {nobody, yt, []model.Provider{yt, sp, sc, td}},
		"server replaces TIDAL":     {server, yt, []model.Provider{yt, sp, sc, ss}},
		"the chosen source stays":   {server, td, []model.Provider{yt, sc, td, ss}},
		"signed in sources stay":    {spotifyAndTidal, yt, []model.Provider{yt, sp, td, ss}},
		"no place left":             {everyone, yt, []model.Provider{yt, sp, sc, td, ss}},
		"chosen but now signed out": {nobody, ss, []model.Provider{yt, sp, sc, ss}},
	} {
		if got := shownProviders(c.snapshot, c.active); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
