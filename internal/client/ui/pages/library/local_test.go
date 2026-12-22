package library

import (
	"github.com/ryoku-dev/ryotunes/internal/model"
	"testing"
)

func TestLocalFilterKeepsSourcesSeparate(t *testing.T) {
	p := Page{selected: 4, provider: model.ProviderYouTube, local: model.LocalLibrary{Folders: []string{"/music"}, Playlists: []model.BrowseItem{{Title: "First"}, {Title: "Mix"}}, Songs: []model.Track{{Title: "First"}, {Title: "Mix"}}}, liked: []model.Track{{Title: "Cloud"}}}
	p.rebuildFilter("")
	p.rebuildFilter("mix")
	if len(p.filteredCards) != 1 || p.filteredCards[0].Title != "Mix" || len(p.filteredTracks) != 1 || p.filteredIndices[0] != 1 {
		t.Fatal("missing local matches")
	}
	p.rebuildFilter("")
	if p.filteredCards[0].Title != "First" || p.filteredTracks[0].Title != "First" {
		t.Fatal("filter overwrote the original library")
	}
	if p.lead() == "What you saved on YouTube Music, and the music in your folders." {
		t.Fatal("Local shows cloud heading")
	}
	p.selected = 1
	p.rebuildFilter("")
	if len(p.filteredCards) != 0 || len(p.filteredTracks) != 1 || p.filteredTracks[0].Title != "Cloud" {
		t.Fatal("local matches leaked into cloud library")
	}
}
