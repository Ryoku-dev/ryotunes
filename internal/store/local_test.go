package store

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider/local"
)

func TestLocalPlaylistExclusionPreservesMembership(t *testing.T) {
	s := testStore(t)
	id := model.LocalPlaylistPrefix + "mix"
	if err := s.CreateLocalPlaylist(model.DevicePlaylist{ID: id, Title: "Mix"}); err != nil {
		t.Fatal(err)
	}
	hidden := local.SongID("/Music/A/Disc/song.m4a")
	neighbor := local.SongID("/Music/AB/song.m4a")
	for _, track := range []string{hidden, neighbor, "online"} {
		if added, err := s.AddLocalPlaylistTrack(id, model.Track{VideoID: track}); !added || err != nil {
			t.Fatal(added, err)
		}
	}
	if err := s.SetExcludedFolders([]string{"/Music/A"}); err != nil {
		t.Fatal(err)
	}
	tracks, err := s.LocalPlaylistTracks(id)
	if err != nil || len(tracks) != 2 || tracks[0].VideoID != neighbor || tracks[1].VideoID != "online" {
		t.Fatal(tracks, err)
	}
	memberships, err := s.LocalPlaylistMemberships()
	if err != nil || len(memberships[hidden]) != 1 || memberships[hidden][0] != id {
		t.Fatal(memberships, err)
	}
	// reordering what is visible keeps the hidden track's place
	if err := s.ReorderLocalPlaylistTrack(id, "online", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetExcludedFolders(nil); err != nil {
		t.Fatal(err)
	}
	tracks, err = s.LocalPlaylistTracks(id)
	if err != nil || len(tracks) != 3 || tracks[0].VideoID != hidden || tracks[1].VideoID != "online" || tracks[2].VideoID != neighbor {
		t.Fatal(tracks, err)
	}
}
