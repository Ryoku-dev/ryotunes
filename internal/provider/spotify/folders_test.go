package spotify

import (
	"slices"
	"strings"
	"testing"

	playlist4pb "github.com/devgianlu/go-librespot/proto/spotify/playlist4"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"google.golang.org/protobuf/proto"
)

func rootlistOf(uris ...string) *playlist4pb.SelectedListContent {
	list := &playlist4pb.ListItems{}
	for _, uri := range uris {
		list.Items = append(list.Items, &playlist4pb.Item{Uri: proto.String(uri)})
		list.MetaItems = append(list.MetaItems, &playlist4pb.MetaItem{Attributes: &playlist4pb.ListAttributes{
			Name: proto.String(strings.TrimPrefix(uri, "spotify:playlist:")),
		}})
	}
	return &playlist4pb.SelectedListContent{Contents: list}
}

// drawn writes each card as its folder titles and its own title.
func drawn(cards []model.BrowseItem) []string {
	out := []string{}
	for _, card := range cards {
		path := ""
		for _, folder := range card.Folders {
			path += folder.Title + "/"
		}
		if card.IsFolder() {
			path += "[" + card.Title + "]"
		} else {
			path += card.Title
		}
		out = append(out, path)
	}
	return out
}

func TestMapRootlistFolders(t *testing.T) {
	cases := []struct {
		name string
		uris []string
		want []string
	}{
		{"nested, names form-encoded, order kept", []string{
			"spotify:playlist:top",
			"spotify:start-group:a:Party+%26+Fun",
			"spotify:playlist:outer",
			"spotify:start-group:b:Old%3A+80s",
			"spotify:playlist:inner",
			"spotify:end-group:b",
			"spotify:playlist:after",
			"spotify:end-group:a",
			"spotify:playlist:last",
		}, []string{"top", "Party & Fun/outer", "Party & Fun/Old: 80s/inner", "Party & Fun/after", "last"}},
		{"empty folders stay", []string{
			"spotify:start-group:a:A", "spotify:end-group:a",
			"spotify:start-group:b:B", "spotify:start-group:c:C", "spotify:end-group:c", "spotify:end-group:b",
		}, []string{"[A]", "B/[C]"}},
		{"stray end ignored", []string{"spotify:end-group:zzz", "spotify:playlist:x"}, []string{"x"}},
		{"unclosed folder reaches the end", []string{"spotify:start-group:a:A", "spotify:playlist:x"}, []string{"A/x"}},
		{"unclosed empty folder", []string{"spotify:playlist:x", "spotify:start-group:a:A"}, []string{"x", "[A]"}},
		{"outer end closes an unclosed inner", []string{
			"spotify:start-group:a:A", "spotify:start-group:b:B", "spotify:playlist:x",
			"spotify:end-group:a", "spotify:playlist:y",
		}, []string{"A/B/x", "y"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := drawn(mapRootlist(rootlistOf(test.uris...), "user")); !slices.Equal(got, test.want) {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

// The change ops index the raw rootlist, so folder markers count.
func TestRootlistIndexCountsFolderMarkers(t *testing.T) {
	root := rootlistOf("spotify:start-group:a:A", "spotify:playlist:x", "spotify:end-group:a", "spotify:playlist:y")
	if x, y, none := rootlistIndex(root, "spotify:playlist:x"), rootlistIndex(root, "spotify:playlist:y"), rootlistIndex(root, "spotify:playlist:z"); x != 1 || y != 3 || none != -1 {
		t.Fatalf("indexes = %d %d %d, want 1 3 -1", x, y, none)
	}
}
