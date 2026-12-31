package state

import (
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// A snapshot shares the queue's rows, so nothing may edit them in place, and
// asking for the groups again must not build them again.
func TestSnapshotsShareRowsThatDoNotChange(t *testing.T) {
	store := New(protocol.Snapshot{})
	now := time.Now()
	apply := func(queue string) {
		t.Helper()
		if err := store.ApplyAt(protocol.EventQueueChanged, []byte(queue), now); err != nil {
			t.Fatal(err)
		}
	}
	apply(`{"items":[{"video_id":"a"},{"video_id":"b"}],"current_index":0}`)
	old := store.Snapshot()
	first := store.QueueGroups()
	store.SetVolumeDragging(true)
	if again := store.QueueGroups(); again.Revision != first.Revision {
		t.Fatal("unchanged rows were grouped again")
	}
	apply(`{"items":[{"video_id":"c"},{"video_id":"d"}],"current_index":0}`)
	if old.Queue.Items[0].VideoID != "a" {
		t.Fatal("an earlier snapshot changed")
	}
	if now := store.QueueGroups(); now.Revision == first.Revision || now.NowPlaying.Item.VideoID != "c" {
		t.Fatal("new rows were not grouped")
	}
}
