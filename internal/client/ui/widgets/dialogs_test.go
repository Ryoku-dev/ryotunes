package widgets

import (
	"slices"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// The add-to picker offers Spotify playlists the account owns or can edit, not
// followed or editorial ones; device playlists and other sources stay.
func TestPickerPlaylistsFiltersSpotify(t *testing.T) {
	items := []model.BrowseItem{
		{Kind: "playlist", ID: "spotify:playlist:mine", Title: "Mine", Editable: true},
		{Kind: "playlist", ID: "spotify:playlist:followed", Title: "Followed"},
		{Kind: "playlist", ID: "spotify:playlist:shared", Title: "Shared", Editable: true},
		{Kind: "playlist", ID: model.LocalPlaylistPrefix + "trip", Title: "Road trip"},
		{Kind: "playlist", ID: "VLPL_yt", Title: "YouTube mix"},
		{Kind: "playlist", ID: model.OnRepeatPlaylistID, Title: "On Repeat"},
	}
	var ids []string
	for _, item := range pickerPlaylists(items) {
		ids = append(ids, item.ID)
	}
	want := []string{"spotify:playlist:mine", "spotify:playlist:shared", model.LocalPlaylistPrefix + "trip", "VLPL_yt"}
	if !slices.Equal(ids, want) {
		t.Fatalf("picker = %v, want %v", ids, want)
	}
}
