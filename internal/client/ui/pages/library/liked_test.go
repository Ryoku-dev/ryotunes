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

// An unnamed provider (the first frame, before the daemon's snapshot lands) is not
// YouTube: the library asks for no liked list until it knows the provider.
func TestLikedPlaylistForUnknownProviderAsksForNone(t *testing.T) {
	if got := likedPlaylistFor(""); got != "" {
		t.Fatalf("likedPlaylistFor(\"\") = %q, want none", got)
	}
	if got := likedPlaylistFor(model.ProviderYouTube); got != "VLLM" {
		t.Fatalf("likedPlaylistFor(youtube) = %q", got)
	}
}
