package daemon

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func matchSong(title, artists, clock string) model.Track {
	track := model.Track{Title: title, Artists: artists}
	if clock != "" {
		track.Duration = &clock
	}
	return track
}

func TestSpotifyDownloadMatch(t *testing.T) {
	const ms = 200000 // 3:20
	tests := []struct {
		name      string
		title     string
		artists   string
		sourceMS  int64
		candidate model.Track
		want      bool
	}{
		{"exact match", "Song Title", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:20"), true},
		{"remaster", "Song Title", "Artist Name", ms, matchSong("Song Title (Remastered 2011)", "Artist Name", "3:21"), true},
		{"official video suffix", "Song Title", "Artist Name", ms, matchSong("Song Title (Official Music Video)", "Artist Name", "3:20"), true},
		{"live take", "Song Title", "Artist Name", ms, matchSong("Song Title (Live at Wembley)", "Artist Name", "3:20"), false},
		{"remix", "Song Title", "Artist Name", ms, matchSong("Song Title (Remix)", "Artist Name", "3:20"), false},
		{"sped up", "Song Title", "Artist Name", ms, matchSong("Song Title (Sped Up)", "Artist Name", "2:40"), false},
		{"nightcore", "Song Title", "Artist Name", ms, matchSong("Song Title (Nightcore)", "Artist Name", "3:20"), false},
		{"cover artist", "Song Title", "Artist Name", ms, matchSong("Song Title", "Cover Band", "3:20"), false},
		{"cover label", "Song Title", "Artist Name", ms, matchSong("Song Title (Cover)", "Artist Name", "3:20"), false},
		{"source asks for live", "Song Title (Live)", "Artist Name", ms, matchSong("Song Title (Live)", "Artist Name", "3:20"), true},
		{"wrong song", "Song Title", "Artist Name", ms, matchSong("Other Song", "Artist Name", "3:20"), false},
		{"unrelated title", "Song Title", "Artist Name", ms, matchSong("Another Anthem", "Artist Name", "3:20"), false},
		{"duration too far", "Song Title", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:30"), false},
		{"duration within tolerance", "Song Title", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:22"), true},
		{"unknown source duration", "Song Title", "Artist Name", 0, matchSong("Song Title", "Artist Name", "4:00"), true},
		{"unknown candidate duration", "Song Title", "Artist Name", ms, matchSong("Song Title", "Artist Name", ""), true},
		{"accents", "Café Song", "Motörhead", ms, matchSong("Cafe Song", "Motorhead", "3:20"), true},
		{"lead artist among credits", "Song Title", "Artist Name, Other Person", ms, matchSong("Song Title", "Other Person, Artist Name", "3:20"), true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := spotifyDownloadMatch(test.title, test.artists, test.sourceMS, test.candidate); got != test.want {
				t.Fatalf("spotifyDownloadMatch(%q, %q, %d, %q by %q) = %v, want %v",
					test.title, test.artists, test.sourceMS, test.candidate.Title, test.candidate.Artists, got, test.want)
			}
		})
	}
}
