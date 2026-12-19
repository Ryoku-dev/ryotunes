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
		{"spotify remaster suffix", "Bohemian Rhapsody - Remastered 2011", "Queen", ms, matchSong("Bohemian Rhapsody", "Queen", "3:20"), true},
		{"spotify radio edit suffix", "Song Title - Radio Edit", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:20"), true},
		{"spotify feat suffix", "rockstar (feat. 21 Savage)", "Post Malone", ms, matchSong("rockstar", "Post Malone", "3:20"), true},
		{"spotify with suffix", "Stay (with Justin Bieber)", "The Kid LAROI", ms, matchSong("Stay", "The Kid LAROI", "3:20"), true},
		{"spotify bracket suffix", "Song Title [Remastered 2011]", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:20"), true},
		{"suffix strip keeps wrong song out", "Song Title - Remastered 2011", "Artist Name", ms, matchSong("Other Song", "Artist Name", "3:20"), false},
		{"live suffix still asks for live", "Song Title - Live", "Artist Name", ms, matchSong("Song Title (Live)", "Artist Name", "3:20"), true},
		{"live tail rejects the studio cut", "Song Title - Live", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:20"), false},
		{"remix tail rejects the studio cut", "Song Title - Remix", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:20"), false},
		{"instrumental tail rejects the studio cut", "Song Title - Instrumental", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:20"), false},
		{"acoustic tail rejects the studio cut", "Song Title - Acoustic", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:20"), false},
		{"acapella tail rejects the studio cut", "Song Title - Acapella", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:20"), false},
		{"sped up tail rejects the studio cut", "Song Title - Sped Up", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:20"), false},
		{"nightcore tail rejects the studio cut", "Song Title - Nightcore", "Artist Name", ms, matchSong("Song Title", "Artist Name", "3:20"), false},
		{"live tail without source duration", "Hello - Live at the BBC", "Adele", 0, matchSong("Hello", "Adele", "4:55"), false},
		{"instrumental tail asks for instrumental", "Song Title - Instrumental", "Artist Name", ms, matchSong("Song Title (Instrumental)", "Artist Name", "3:20"), true},
		{"instrumental candidate rejected", "Song Title", "Artist Name", ms, matchSong("Song Title (Instrumental)", "Artist Name", "3:20"), false},
		{"acoustic candidate rejected", "Song Title", "Artist Name", ms, matchSong("Song Title (Acoustic)", "Artist Name", "3:20"), false},
		{"kanji artist romanized candidate", "Lemon", "米津玄師", ms, matchSong("Lemon", "Kenshi Yonezu", "3:20"), true},
		{"kanji title and artist", "残酷な天使のテーゼ", "高橋洋子", ms, matchSong("残酷な天使のテーゼ", "Yoko Takahashi", "3:20"), true},
		{"hangul artist romanized candidate", "노래", "가수", ms, matchSong("노래", "Singer", "3:20"), true},
		{"same script different artist", "Lemon", "Kenshi Yonezu", ms, matchSong("Lemon", "Other Singer", "3:20"), false},
		{"same script kanji different artist", "Lemon", "米津玄師", ms, matchSong("Lemon", "別的歌手", "3:20"), false},
		{"script mismatch without source duration", "Lemon", "米津玄師", 0, matchSong("Lemon", "Kenshi Yonezu", "3:20"), false},
		{"script mismatch duration too far", "Lemon", "米津玄師", ms, matchSong("Lemon", "Kenshi Yonezu", "4:00"), false},
		{"script mismatch needs full title", "Lemon Tree Song", "米津玄師", ms, matchSong("Lemon Tree", "Kenshi Yonezu", "3:20"), false},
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
