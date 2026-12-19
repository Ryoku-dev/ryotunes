package spotify

import (
	"errors"
	"slices"
	"testing"

	playlist4pb "github.com/devgianlu/go-librespot/proto/spotify/playlist4"
	"github.com/ryoku-dev/ryotunes/internal/model"
	providerapi "github.com/ryoku-dev/ryotunes/internal/provider"
	"google.golang.org/protobuf/proto"
)

// LikedIDs lists the liked song ids from a finished read, and reports an error
// when the Liked Songs section failed so the daemon retries instead of
// stamping every song indifferent from a stale or empty read.
func TestLikedIDs(t *testing.T) {
	entry := libraryEntry{Liked: true, Library: model.Library{Liked: []model.Track{
		{VideoID: "spotify:track:a"}, {VideoID: "spotify:track:b"},
	}}}
	ids, err := likedIDs(entry)
	if err != nil || !slices.Equal(ids, []string{"spotify:track:a", "spotify:track:b"}) {
		t.Fatalf("ids = %v, err %v", ids, err)
	}
	failed := libraryEntry{Liked: false, likedErr: providerapi.ErrUnavailable}
	if _, err := likedIDs(failed); !errors.Is(err, providerapi.ErrUnavailable) {
		t.Fatalf("failed section err = %v, want ErrUnavailable", err)
	}
}

// The rootlist marks a playlist editable when the account owns it or it is
// collaborative, and owned only when the account owns it; a followed
// playlist is neither.
func TestMapRootlistMarksEditable(t *testing.T) {
	root := &playlist4pb.SelectedListContent{Contents: &playlist4pb.ListItems{
		Items: []*playlist4pb.Item{
			{Uri: proto.String("spotify:playlist:mine")},
			{Uri: proto.String("spotify:playlist:shared")},
			{Uri: proto.String("spotify:playlist:followed")},
		},
		MetaItems: []*playlist4pb.MetaItem{
			{OwnerUsername: proto.String("user"), Attributes: &playlist4pb.ListAttributes{Name: proto.String("Mine")}},
			{OwnerUsername: proto.String("someone"), Attributes: &playlist4pb.ListAttributes{Name: proto.String("Shared"), Collaborative: proto.Bool(true)}},
			{OwnerUsername: proto.String("someone"), Attributes: &playlist4pb.ListAttributes{Name: proto.String("Followed")}},
		},
	}}
	cards := mapRootlist(root, "user")
	if len(cards) != 3 {
		t.Fatalf("cards = %d, want 3", len(cards))
	}
	if !cards[0].Editable || !cards[1].Editable || cards[2].Editable {
		t.Fatalf("editable = %v %v %v, want true true false", cards[0].Editable, cards[1].Editable, cards[2].Editable)
	}
	if !cards[0].Owned || cards[1].Owned || cards[2].Owned {
		t.Fatalf("owned = %v %v %v, want true false false", cards[0].Owned, cards[1].Owned, cards[2].Owned)
	}
}

// Spotify playlists sort by title, artist and album; newest keeps the
// newest-first order the rows arrive in, oldest reverses it.
func TestSortPlaylistOrders(t *testing.T) {
	track := func(title, artists, album string) model.Track {
		return model.Track{Title: title, Artists: artists, Album: &album}
	}
	fresh := []model.Track{track("Beta", "Zed", "One"), track("alpha", "Yan", "Two"), track("Gamma", "Xan", "Three")}
	titles := func(items []model.Track) []string {
		out := make([]string, len(items))
		for i, item := range items {
			out[i] = item.Title
		}
		return out
	}
	items := slices.Clone(fresh)
	sortPlaylist(items, model.PlaylistSortTitle, false)
	if !slices.Equal(titles(items), []string{"alpha", "Beta", "Gamma"}) {
		t.Fatalf("title order = %v", titles(items))
	}
	items = slices.Clone(fresh)
	sortPlaylist(items, model.PlaylistSortArtist, false)
	if !slices.Equal(titles(items), []string{"Gamma", "alpha", "Beta"}) {
		t.Fatalf("artist order = %v", titles(items))
	}
	items = slices.Clone(fresh)
	sortPlaylist(items, model.PlaylistSortAlbum, true)
	if !slices.Equal(titles(items), []string{"alpha", "Gamma", "Beta"}) {
		t.Fatalf("album desc order = %v", titles(items))
	}
	items = slices.Clone(fresh)
	sortPlaylist(items, model.PlaylistSortNewest, false)
	if !slices.Equal(titles(items), titles(fresh)) {
		t.Fatalf("newest order = %v, want the arrival order", titles(items))
	}
	items = slices.Clone(fresh)
	sortPlaylist(items, model.PlaylistSortOldest, false)
	if !slices.Equal(titles(items), []string{"Gamma", "alpha", "Beta"}) {
		t.Fatalf("oldest order = %v", titles(items))
	}
}
