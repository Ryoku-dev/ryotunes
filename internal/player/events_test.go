package player

import (
	"log/slog"
	"math"
	"testing"
	"time"
	"unsafe"

	mpv "github.com/gen2brain/go-mpv"
)

// The end-file event must carry mpv's last time-pos: the position cadence
// can hold back the final sample, and the queue needs the real end position
// to tell a truncation from a seek to the end.
func TestEndOfFileCarriesLastPosition(t *testing.T) {
	p := &Player{log: slog.Default(), events: make(chan Event, 1)}
	p.position.Store(math.Float64bits(199.5))
	// mirrors go-mpv's unexported eventEndFile layout, which EndFile() casts
	// from Event.Data; Reason 0 is EndFileEOF and Error 0 is success.
	end := struct {
		Reason           int32
		Error            int32
		EntryID          int64
		InsertID         int64
		InsertNumEntries int32
		_                [4]byte
	}{}
	var lastEmit time.Time
	var hasPosition bool
	var lastTitle string
	p.handleMPVEvent(&mpv.Event{EventID: mpv.EventEnd, Data: unsafe.Pointer(&end)}, &lastEmit, &hasPosition, &lastTitle)
	select {
	case event := <-p.events:
		if event.Kind != EndOfFile || event.Position != 199.5 {
			t.Fatalf("event=%+v, want EndOfFile at 199.5", event)
		}
	default:
		t.Fatal("no end-of-file event emitted")
	}
}
