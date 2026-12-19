package spotify

import (
	"encoding/hex"
	"testing"

	playlist4pb "github.com/devgianlu/go-librespot/proto/spotify/playlist4"
	"google.golang.org/protobuf/proto"
)

// Removing a duplicated song takes the row the client picked (its hex item
// id), not the first row of the same track; with no id it falls back to the
// first row, and an id no row carries means it is already removed.
func TestRemoveIndexPicksThePickedRow(t *testing.T) {
	uri := "spotify:track:x"
	items := []*playlist4pb.Item{
		{Uri: proto.String("spotify:track:y"), Attributes: &playlist4pb.ItemAttributes{ItemId: []byte{7}}},
		{Uri: proto.String(uri), Attributes: &playlist4pb.ItemAttributes{ItemId: []byte{1, 2, 3}}},
		{Uri: proto.String(uri), Attributes: &playlist4pb.ItemAttributes{ItemId: []byte{4, 5, 6}}},
	}
	if got := removeIndex(items, uri, hex.EncodeToString([]byte{4, 5, 6})); got != 2 {
		t.Fatalf("picked row index = %d, want 2", got)
	}
	if got := removeIndex(items, uri, ""); got != 1 {
		t.Fatalf("first row index = %d, want 1", got)
	}
	if got := removeIndex(items, uri, hex.EncodeToString([]byte{9, 9})); got != -1 {
		t.Fatalf("stale id index = %d, want -1 so no other copy is removed", got)
	}
	if got := removeIndex(items, "spotify:track:gone", ""); got != -1 {
		t.Fatalf("absent track index = %d, want -1", got)
	}
}
