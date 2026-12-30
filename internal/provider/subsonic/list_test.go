package subsonic

import (
	"strings"
	"testing"
)

func TestALongListKeepsEveryIDAndTheFirstSongs(t *testing.T) {
	const reply = `{"subsonic-response":{"status":"ok","playlist":{"id":"p1","name":"Mix","entry":[{"id":"a","title":"A"},{"id":"b"},{"id":"c"}],"public":true}}}`
	list := &songList{max: 2}
	out, err := list.decode(strings.NewReader(reply))
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != "ok" || out.Playlist.Name != "Mix" || !out.Playlist.Public {
		t.Fatalf("reply %+v", out)
	}
	if len(list.ids) != 3 || len(list.songs) != 2 || list.songs[0].Title != "A" {
		t.Fatalf("ids %v songs %v", list.ids, list.songs)
	}
	if got := listCount(list); got != "First 2 of 3 tracks" {
		t.Fatalf("listCount = %q", got)
	}
	if got := *listTotal(list); got != 3 {
		t.Fatalf("listTotal = %d", got)
	}
	if _, err := list.decode(strings.NewReader(reply[:len(reply)-20])); err == nil {
		t.Fatal("a cut reply passed")
	}
}
