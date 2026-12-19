package state

import "testing"

func TestParseSpotifyLink(t *testing.T) {
	tests := []struct {
		name  string
		input string
		ok    bool
		kind  string
		id    string
	}{
		{"track url", "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC", true, "track", "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"album url", "https://open.spotify.com/album/1DFixLWuPkv3KT3TnV35m3", true, "album", "spotify:album:1DFixLWuPkv3KT3TnV35m3"},
		{"playlist url", "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M", true, "playlist", "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M"},
		{"artist url", "https://open.spotify.com/artist/0OdUWJ0sBjDrqHygGUXeCF", true, "artist", "spotify:artist:0OdUWJ0sBjDrqHygGUXeCF"},
		{"intl prefix", "https://open.spotify.com/intl-de/track/4uLU6hMCjMI75M1A2tKUQC", true, "track", "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"scheme-less track", "open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC?si=x", true, "track", "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"scheme-less album", "open.spotify.com/album/1DFixLWuPkv3KT3TnV35m3", true, "album", "spotify:album:1DFixLWuPkv3KT3TnV35m3"},
		{"scheme-less uppercase host", "OPEN.SPOTIFY.COM/track/4uLU6hMCjMI75M1A2tKUQC", true, "track", "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"embed track", "https://open.spotify.com/embed/track/4uLU6hMCjMI75M1A2tKUQC", true, "track", "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"embed playlist", "https://open.spotify.com/embed/playlist/37i9dQZF1DXcBWIGoYBM5M", true, "playlist", "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M"},
		{"intl embed track", "https://open.spotify.com/intl-de/embed/track/4uLU6hMCjMI75M1A2tKUQC", true, "track", "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"query and fragment", "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC?si=abc123&utm_source=copy", true, "track", "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"track uri", "spotify:track:4uLU6hMCjMI75M1A2tKUQC", true, "track", "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"album uri", "spotify:album:1DFixLWuPkv3KT3TnV35m3", true, "album", "spotify:album:1DFixLWuPkv3KT3TnV35m3"},
		{"plain words", "kite assembly mineral lines", false, "", ""},
		{"empty", "", false, "", ""},
		{"other host", "https://example.com/track/4uLU6hMCjMI75M1A2tKUQC", false, "", ""},
		{"youtube host", "https://music.youtube.com/playlist?list=PL123", false, "", ""},
		{"unknown kind", "https://open.spotify.com/episode/4uLU6hMCjMI75M1A2tKUQC", false, "", ""},
		{"show path", "https://open.spotify.com/show/4uLU6hMCjMI75M1A2tKUQC", false, "", ""},
		{"no item", "https://open.spotify.com/", false, "", ""},
		{"bad id", "https://open.spotify.com/track/not a valid id!", false, "", ""},
		{"uri too few parts", "spotify:track", false, "", ""},
		{"uri unknown kind", "spotify:episode:4uLU6hMCjMI75M1A2tKUQC", false, "", ""},
		{"userinfo", "https://user:pass@open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC", false, "", ""},
		{"short link not resolved", "https://spotify.link/abc123", false, "", ""},
		{"scheme-less other host", "example.com/track/4uLU6hMCjMI75M1A2tKUQC", false, "", ""},
		{"embed without item", "https://open.spotify.com/embed/", false, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseSpotifyLink(tt.input)
			if got.OK != tt.ok {
				t.Fatalf("OK = %v (reason %q, message %q), want %v", got.OK, got.Reason, got.Message, tt.ok)
			}
			if !tt.ok {
				return
			}
			if got.Kind != tt.kind || got.ID != tt.id {
				t.Fatalf("Kind/ID = %q/%q, want %q/%q", got.Kind, got.ID, tt.kind, tt.id)
			}
		})
	}
}
