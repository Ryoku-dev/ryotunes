package library

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// The library page's Liked songs card opens TIDAL's favorites list, the way it
// opens Spotify's Liked Songs.
func TestLikedPlaylistForTidal(t *testing.T) {
	if got := likedPlaylistFor(model.ProviderTidal); got != "tidal:playlist:liked" {
		t.Fatalf("likedPlaylistFor(tidal) = %q", got)
	}
	if got := likedPlaylistFor(model.ProviderSoundCloud); got != "" {
		t.Fatalf("likedPlaylistFor(soundcloud) = %q", got)
	}
}
