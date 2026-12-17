package widgets

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

func TestSourceTrackIndexDisambiguatesPlaylistEntries(t *testing.T) {
	t.Parallel()
	first := "set-first"
	second := "set-second"
	source := []model.Track{
		{VideoID: "same-video", SetVideoID: &first},
		{VideoID: "same-video", SetVideoID: &second},
		{VideoID: "standalone"},
	}
	cases := []struct {
		name   string
		target model.Track
		want   int
	}{
		{name: "second playlist occurrence", target: model.Track{VideoID: "same-video", SetVideoID: &second}, want: 1},
		{name: "standalone", target: model.Track{VideoID: "standalone"}, want: 2},
		{name: "missing", target: model.Track{VideoID: "absent"}, want: -1},
	}
	for _, test := range cases {
		if got := sourceTrackIndex(source, test.target); got != test.want {
			t.Errorf("%s: sourceTrackIndex = %d, want %d", test.name, got, test.want)
		}
	}
}

// Issue 54: a song played from search results starts on its own so autoplay's radio follows
// it, where a row of a collection still queues the collection from that row.
func TestTrackTablePlaysASearchResultAloneAndACollectionWhole(t *testing.T) {
	socket, requests := recordingDaemon(t)
	e := &env.Env{Conn: connect(t, socket), Go: func(fn func(context.Context)) { go fn(context.Background()) }}
	items := []model.Track{{VideoID: "dQw4w9WgXcQ", Title: "First"}, {VideoID: "kJQP7kiw5Fk", Title: "Second"}}
	cases := []struct {
		context, method string
	}{
		{context: "search", method: protocol.MethodPlay},
		{context: "PLmix", method: protocol.MethodPlayPlaylist},
	}
	for _, test := range cases {
		var table TrackTable
		table.play(e, items, 1, TrackTableOpts{Context: test.context})
		var request protocol.Request
		for request.Method != protocol.MethodPlay && request.Method != protocol.MethodPlayPlaylist {
			select {
			case request = <-requests:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s: no play request reached the daemon", test.context)
			}
		}
		if request.Method != test.method {
			t.Fatalf("%s: row 1 sent %q, want %q", test.context, request.Method, test.method)
		}
		if test.method == protocol.MethodPlay {
			var params protocol.PlayParams
			if err := json.Unmarshal(request.Params, &params); err != nil {
				t.Fatal(err)
			}
			if params.Item.VideoID != "kJQP7kiw5Fk" {
				t.Fatalf("search played %q, want the clicked song", params.Item.VideoID)
			}
		}
	}
}
