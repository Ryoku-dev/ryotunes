package model

import "testing"

// TIDAL's Liked songs opens its favorites list, the way Spotify's opens its own.
func TestLikedPlaylistID(t *testing.T) {
	for provider, want := range map[Provider]string{
		ProviderTidal:      "tidal:playlist:liked",
		ProviderSubsonic:   "subsonic:playlist:liked",
		ProviderSoundCloud: "",
		ProviderYouTube:    "VLLM",
		"":                 "",
	} {
		if got := LikedPlaylistID(provider); got != want {
			t.Errorf("LikedPlaylistID(%s) = %q, want %q", provider, got, want)
		}
	}
}
