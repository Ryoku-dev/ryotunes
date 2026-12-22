package playlist

import (
	"encoding/json"
	"testing"
	"time"
)

func TestLocalPlaylistReopensAfterRescan(t *testing.T) {
	client, calls := serveLiked(t, func(call int32) json.RawMessage {
		if call == 1 {
			return json.RawMessage(`{"title":"Mix","items":[]}`)
		}
		return json.RawMessage(`{"title":"Mix","items":[{"title":"One","video_id":"LOCAL:/one.mp3"}]}`)
	})
	h := newPageHarness(t, client)
	h.p.route.ID = "LOCALPLAYLIST:/Mix.m3u"
	h.settle(t, func() bool { return calls.Load() == 1 && !h.p.loading }, "initial open")
	h.now = h.now.Add(revisitGap + time.Second)
	h.settle(t, func() bool { return calls.Load() == 2 && !h.p.loading && len(h.p.page.Items) == 1 }, "cached old playlist")
	if playlistKind(h.p.route.ID) != "Local playlist" || playlistEditable(h.p.route.ID, false) {
		t.Fatal("incorrect playlist type")
	}
}
