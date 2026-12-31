package queue

import (
	"slices"
	"strings"
	"testing"
)

// Signing in to another server takes the old one's songs out of the queue, and
// that queue is what a restart finds.
func TestAnotherServersSongsLeaveTheQueue(t *testing.T) {
	elsewhere := func(id string) bool { return strings.HasPrefix(id, "old:") }
	for _, test := range []struct {
		name    string
		rows    []string
		current int
		want    []string
		at      int
		stopped bool
	}{
		{"only the old server's", []string{"old:1", "old:2"}, 1, []string{}, 0, true},
		{"a kept song plays on", []string{"old:1", "yt", "old:2", "local"}, 3, []string{"yt", "local"}, 1, false},
		{"the playing one goes", []string{"yt", "old:1", "local"}, 1, []string{"yt", "local"}, 1, true},
		{"the playing one is last", []string{"yt", "old:1"}, 1, []string{"yt"}, 0, true},
		{"nothing of theirs", []string{"yt"}, 0, []string{"yt"}, 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			q, transport := testQueue(t, &fakeProvider{}, &fakeHooks{})
			store := mapPersist{}
			q.persist = store
			q.state.items, q.state.current = tracks(test.rows...), test.current
			q.persistState()
			removed, err := q.RemoveIf(elsewhere)
			if err != nil || removed != (len(test.want) != len(test.rows)) {
				t.Fatalf("removed = %v, %v", removed, err)
			}
			got := q.Snapshot()
			if !slices.Equal(ids(got.Items), test.want) || got.CurrentIndex != test.at || transport.stopped != test.stopped {
				t.Fatalf("left %v at %d, stopped %v", ids(got.Items), got.CurrentIndex, transport.stopped)
			}
			again, _ := testQueue(t, &fakeProvider{}, &fakeHooks{})
			again.persist = store
			again.restore()
			if !slices.Equal(ids(again.state.items), test.want) || again.state.current != test.at {
				t.Fatalf("restored %v at %d", ids(again.state.items), again.state.current)
			}
		})
	}
}
