package library

import (
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestPlaylistOrigin(t *testing.T) {
	sub := "2 songs"
	p := Page{provider: model.ProviderYouTube, likedID: "VLLM", playlists: []model.BrowseItem{
		{ID: model.LocalLikedPlaylistID, Title: "Liked songs", Subtitle: &sub},
		{ID: "VLLM", Title: "Liked songs"},
		{ID: model.LocalPlaylistPrefix + "one", Title: "Mix", Subtitle: &sub},
		{ID: "PL123", Title: "Mix", Subtitle: &sub},
		{ID: model.OnRepeatPlaylistID, Title: "On repeat"},
	}}
	p.rebuildPlaylists()
	p.rebuildPlaylists()
	want := []string{"Online · ", "This PC · 2 songs", "This PC · 2 songs", "Online · 2 songs", "This PC"}
	if len(p.playlistItems) != len(want) {
		t.Fatal(p.playlistItems)
	}
	for i, item := range p.playlistItems {
		if !strings.HasPrefix(value(item.Subtitle), want[i]) || item.Title == "" {
			t.Errorf("%s: %q", item.ID, value(item.Subtitle))
		}
	}
	p.provider, p.likedID = model.ProviderLocal, model.LocalLikedPlaylistID
	p.playlists = p.playlists[:1]
	p.rebuildPlaylists()
	if len(p.playlistItems) != 1 || value(p.playlistItems[0].Subtitle) != "This PC · 2 songs" {
		t.Fatal(p.playlistItems)
	}
}
