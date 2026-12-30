package chrome

import (
	"context"
	"encoding/json"
	"image"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"

	"github.com/ryoku-dev/ryotunes/internal/client/conn"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

func TestQueueRadioSectionAndContextMenu(t *testing.T) {
	h := newPlayerHarness(t)
	store := state.New(protocol.Snapshot{Queue: model.QueueSnapshot{Items: []model.QueueItem{
		{VideoID: "now", Autoplay: true}, {VideoID: "manual", QueuedEnd: true}, {VideoID: "album"}, {VideoID: "suggestion", Autoplay: true},
	}}})
	var target env.MenuTarget
	e := &env.Env{Th: h.theme, Store: store, Menu: func(m env.MenuTarget) { target = m }}
	var queue Queue
	draw := func(gtx layout.Context) {
		gtx.Constraints = layout.Exact(image.Pt(340, 600))
		queue.Layout(gtx, e)
	}
	h.frame(draw)
	if len(queue.entries) != 8 || queue.entries[6].title != "Recommended" || queue.entries[6].count != 1 || queue.entries[7].row.Index != 3 {
		t.Fatalf("expected only the future suggestion under Recommended, got %d entries", len(queue.entries))
	}
	// Four section heads and three tracks precede the suggestion.
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: f32.Pt(150, float32(4*groupHeadTall+3.5*queueRowTall))})
	h.frame(draw)
	if target.Context != "queue" || target.QueueIndex != 3 || target.Track == nil || target.Track.VideoID != "suggestion" {
		t.Fatalf("right click = %+v", target)
	}
}

// TestQueueRowHoverWashesLeansAndRests drives a real pointer over a queue
// row: it takes the Hub's wash and 2 dp lean and shows its remove control;
// left, it settles back and the queue asks for no more frames.
func TestQueueRowHoverWashesLeansAndRests(t *testing.T) {
	h := newPlayerHarness(t)
	track := func(id string, queued bool) model.Track {
		return model.Track{VideoID: id, Title: id, Artists: "Artist", Queued: queued}
	}
	store := state.New(protocol.Snapshot{
		Provider: model.ProviderYouTube,
		Queue: model.QueueSnapshot{
			Items:        []model.QueueItem{track("a", false), track("b", true), track("c", true)},
			CurrentIndex: 0,
		},
	})
	e := &env.Env{Th: h.theme, Overlays: new(look.Overlays), Store: store}
	var queue Queue
	draw := func(gtx layout.Context) {
		gtx.Constraints = layout.Exact(image.Pt(340, 600))
		queue.Layout(gtx, e)
	}
	h.frame(draw)
	row := queue.items[queueEntryKey{videoID: "b"}]
	if row == nil {
		t.Fatal("the queue has no row for b")
	}

	// "Now playing" head 40, its row 56, "Up next" head 40: b's middle at 164
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(150, 164)})
	h.frame(draw)
	for range 20 {
		h.advance(16 * time.Millisecond)
		h.frame(draw)
	}
	unitScale := layout.Context{Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	if lean := row.wash.Lean(unitScale); lean != 2 {
		t.Fatalf("a hovered row leans 2 dp, got %d", lean)
	}
	if row.remove.Description != "Remove from queue" {
		t.Fatal("a hovered row shows its remove control")
	}

	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(150, 580)})
	h.frame(draw)
	for range 30 {
		h.advance(16 * time.Millisecond)
		h.frame(draw)
	}
	h.advance(time.Millisecond)
	h.frame(draw)
	if row.wash.Lean(unitScale) != 0 || h.wants() {
		t.Fatalf("a row left alone rests and asks for no frame (wants %v)", h.wants())
	}
}

// In Material each queue row's plane is a list row's 56 and its slot adds the 2 between rows,
// so the plane is not cut to 54; the other styles keep their 56 with no gap.
func TestQueueRowsKeepTheirHeightAsGroups(t *testing.T) {
	h := newPlayerHarness(t)
	store := state.New(protocol.Snapshot{
		Provider: model.ProviderYouTube,
		Queue: model.QueueSnapshot{
			Items:        []model.QueueItem{{VideoID: "a", Title: "a"}, {VideoID: "b", Title: "b", Queued: true}},
			CurrentIndex: 0,
		},
	})
	for _, style := range []design.Style{design.Material, design.Lithic} {
		h.theme.Design = style
		e := &env.Env{Th: h.theme, Overlays: new(look.Overlays), Store: store}
		var queue Queue
		h.frame(func(gtx layout.Context) {
			gtx.Constraints = layout.Exact(image.Pt(340, 600))
			queue.Layout(gtx, e)
		})
		want := 56 + map[design.Style]int{design.Material: 2}[style]
		rows := 0
		h.frame(func(gtx layout.Context) {
			gtx.Constraints = layout.Constraints{Max: image.Pt(340, 600)}
			for _, entry := range queue.entries {
				if entry.kind != queueTrack {
					continue
				}
				rows++
				if got := queue.layoutRow(gtx, e, entry).Size.Y; got != want {
					t.Errorf("%s: a queue row's slot = %d, want %d", style, got, want)
				}
			}
		})
		if rows == 0 {
			t.Fatalf("%s: the queue laid out no rows", style)
		}
	}
}

func TestQueueDragReordersAdjacentRows(t *testing.T) {
	for _, style := range []design.Style{design.Lithic, design.Material, design.Adwaita, design.Fluent} {
		t.Run(style.String()+"/main", func(t *testing.T) { testQueueDrag(t, style, false) })
		t.Run(style.String()+"/sidebar", func(t *testing.T) { testQueueDrag(t, style, true) })
	}
}

func testQueueDrag(t *testing.T, style design.Style, sidebar bool) {
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "q.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	requests := make(chan protocol.Request, 16)
	go serveUndoTest(listener, requests)
	client := conn.NewPath(listener.Addr().String())
	t.Cleanup(client.Close)
	waitForUndoRequest(t, requests, protocol.MethodSubscribe)
	h := newPlayerHarness(t)
	h.theme.Design = style
	store := state.New(protocol.Snapshot{Queue: model.QueueSnapshot{Items: []model.Track{{VideoID: "a"}, {VideoID: "b"}, {VideoID: "c"}, {VideoID: "d", Autoplay: true}, {VideoID: "e", Autoplay: true}}, CurrentIndex: 0}})
	e := &env.Env{Th: h.theme, Store: store, Overlays: new(look.Overlays), Conn: client, Go: func(f func(context.Context)) { go f(t.Context()) }}
	var panel RightPanel
	queue := &panel.queue
	nav := newStackNav(env.Route{Kind: env.RouteHome})
	nav.panel = env.PanelQueue
	e.Nav = nav
	surface := queue.Layout
	var top float32
	if sidebar {
		surface = panel.Layout
		top = float32(panelHead)
	}
	draw := func(gtx layout.Context) { gtx.Constraints = layout.Exact(image.Pt(340, 600)); surface(gtx, e) }
	input := func(kind pointer.Kind, x, y float32, buttons pointer.Buttons) {
		h.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: f32.Pt(x, y+top), Buttons: buttons, PointerID: 1})
		h.frame(draw)
	}
	h.frame(draw)
	// Sample beyond the queue's right clip: the deferred preview can reach here.
	w, err := headless.NewWindow(400, 500)
	if err == nil {
		defer w.Release()
	}
	sample := func(y int) uint8 {
		t.Helper()
		img := image.NewRGBA(image.Rectangle{Max: w.Size()})
		if err := w.Frame(&h.ops); err != nil {
			t.Fatal(err)
		}
		if err := w.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		return img.RGBAAt(345, y).A
	}
	// The row centers are one slot apart, below the Now playing and Next headings.
	slot := float32(queueRowTall) + float32(h.theme.RowGap(layout.Context{Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}))
	y := float32(2*groupHeadTall) + 1.5*slot
	for _, drop := range []struct {
		from, to int
		id       string
		y, end   float32
	}{
		{1, 2, "b", y, y + slot}, {2, 1, "c", y + slot, y},
		{0, 3, "a", y - slot - float32(groupHeadTall), y + 2*slot + float32(groupHeadTall)},
		{3, 0, "d", y + 2*slot + float32(groupHeadTall), y - slot - float32(groupHeadTall)},
		{1, 3, "b", y, y + 2*slot + float32(groupHeadTall)},
		{3, 2, "d", y + 2*slot + float32(groupHeadTall), y + slot},
	} {
		input(pointer.Move, 150, drop.y, 0)
		row := queue.items[queueEntryKey{videoID: drop.id}]
		for range 20 {
			h.advance(16 * time.Millisecond)
			h.frame(draw)
		}
		for range 5 {
			input(pointer.Move, 150, drop.y, 0)
			if !row.click.Hovered() || h.router.Cursor() != pointer.CursorGrab {
				t.Fatal("grip lost row hover or cursor")
			}
			h.advance(16 * time.Millisecond)
			h.frame(draw)
		}
		var background uint8
		if w != nil {
			background = sample(int(drop.end + top))
		}
		input(pointer.Press, 150, drop.y, pointer.ButtonPrimary)
		input(pointer.Move, 165, (drop.y+drop.end)/2, pointer.ButtonPrimary)
		if !row.drag.active || row.drag.offset != image.Pt(15, int((drop.end-drop.y)/2)) {
			t.Fatalf("preview didn't follow first move: %v", row.drag.offset)
		}
		input(pointer.Move, 180, drop.end, pointer.ButtonPrimary)
		if !row.drag.active || row.drag.offset != image.Pt(30, int(drop.end-drop.y)) {
			t.Fatalf("preview didn't follow second move: %v", row.drag.offset)
		}
		gap := slices.IndexFunc(queue.preview, func(entry queueEntry) bool { return entry.gap })
		if gap < 0 || queue.preview[gap].key.videoID != drop.id {
			t.Fatal("no landing gap for dragged song")
		}
		var shown []string
		for _, entry := range queue.preview {
			if entry.kind == queueTrack {
				shown = append(shown, entry.key.videoID)
			}
		}
		want := []string{"a", "b", "c", "d", "e"}
		want = slices.Insert(slices.Delete(want, drop.from, drop.from+1), drop.to, drop.id)
		if !slices.Equal(shown, want) {
			t.Fatalf("rows did not move around the gap: got %v want %v", shown, want)
		}
		if w != nil && sample(int(drop.end+top)) == background {
			t.Fatal("preview stayed clipped to the queue")
		}
		input(pointer.Release, 180, drop.end, 0)
		if w != nil && sample(int(drop.end+top)) != background {
			t.Fatal("preview paint remained after release")
		}
		if row.drag.active {
			t.Fatal("preview stayed on screen after drop")
		}
		var req protocol.Request
		select {
		case req = <-requests:
			if req.Method != protocol.MethodMoveInQueue {
				t.Fatalf("drag requested %s instead of a move", req.Method)
			}
		case <-time.After(time.Second):
			t.Fatal("drag did not request a move")
		}
		var move protocol.MoveInQueueParams
		if err := json.Unmarshal(req.Params, &move); err != nil {
			t.Fatal(err)
		}
		if move.From != drop.from || move.To != drop.to {
			t.Fatalf("expected %d → %d, got %+v", drop.from, drop.to, move)
		}
	}
	select {
	case req := <-requests:
		t.Fatalf("unexpected request after dragging: %s", req.Method)
	default:
	}
	input(pointer.Move, 150, y, 0)
	input(pointer.Press, 150, y, pointer.ButtonPrimary)
	input(pointer.Release, 150, y, 0)
	waitForUndoRequest(t, requests, protocol.MethodPlayIndex)
	// A single-song radio queue has no manual or playlist rows ahead.
	store.ApplySnapshot(protocol.Snapshot{Queue: model.QueueSnapshot{CurrentIndex: 1, Items: []model.Track{{VideoID: "a"}, {VideoID: "b", Autoplay: true}, {VideoID: "c", Autoplay: true}}}})
	h.frame(draw)
	past := float32(groupHeadTall) + slot/2
	rec := 3*float32(groupHeadTall) + 2.5*slot
	for _, pair := range [][2]float32{{past, rec}, {rec, past}} {
		input(pointer.Move, 150, pair[0], 0)
		input(pointer.Press, 150, pair[0], pointer.ButtonPrimary)
		input(pointer.Move, 150, pair[1], pointer.ButtonPrimary)
		gap := slices.IndexFunc(queue.preview, func(e queueEntry) bool { return e.gap })
		wantSection := "Earlier"
		if pair[0] == past {
			wantSection = "Recommended"
		}
		head := gap - 1
		for head >= 0 && queue.preview[head].kind == queueTrack {
			head--
		}
		if head < 0 || queue.preview[head].title != wantSection {
			t.Fatalf("want %s at gap %d", wantSection, gap)
		}
		input(pointer.Release, 150, pair[1], 0)
		waitForUndoRequest(t, requests, protocol.MethodMoveInQueue)
	}

}

func TestQueueDragScrollsToOffscreenSections(t *testing.T) {
	h := newPlayerHarness(t)
	items := make([]model.Track, 15)
	for i := range items {
		items[i] = model.Track{VideoID: strconv.Itoa(i), Queued: i == 1, Autoplay: i >= 10}
	}
	e := &env.Env{Th: h.theme, Store: state.New(protocol.Snapshot{Queue: model.QueueSnapshot{Items: items, CurrentIndex: 0}}), Overlays: new(look.Overlays)}
	var queue Queue
	draw := func(gtx layout.Context) { gtx.Constraints = layout.Exact(image.Pt(340, 270)); queue.Layout(gtx, e) }
	input := func(kind pointer.Kind, y float32, buttons pointer.Buttons) {
		h.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, PointerID: 1, Position: f32.Pt(150, y), Buttons: buttons})
		h.frame(draw)
	}
	h.frame(draw)
	input(pointer.Press, float32(164-queue.viewY), pointer.ButtonPrimary)
	input(pointer.Move, 252, pointer.ButtonPrimary)
	for range 110 {
		h.advance(time.Second / 60)
		h.frame(draw)
	}
	if queue.dragRow == nil || !queue.dragRow.drag.active || queue.scroll.Position.BeforeEnd {
		t.Fatalf("drag held=%v scroll=%+v view=%d", queue.dragRow != nil, queue.scroll.Position, queue.viewY)
	}
	if last := queue.preview[len(queue.preview)-1]; !last.gap || last.key.videoID != "1" {
		t.Fatalf("preview did not reach the last section: %+v", last)
	}
	input(pointer.Cancel, 252, 0)
	if queue.dragRow != nil || len(queue.preview) != 0 {
		t.Fatal("cancel retained preview")
	}
}

// Removals are sent one at a time, each with the position the song has by then,
// whether or not its row is still on screen, and no removed row's state sticks
// to the next copy of the song.
func TestRemovalsAreSentOneAtATimeByCurrentPosition(t *testing.T) {
	h := newPlayerHarness(t)
	items := []model.QueueItem{{VideoID: "now"}, {VideoID: "a"}, {VideoID: "b"}, {VideoID: "a"}}
	store := state.New(protocol.Snapshot{Queue: model.QueueSnapshot{Items: items}})
	e := &env.Env{Th: h.theme, Overlays: new(look.Overlays), Store: store}
	var queue Queue
	now := time.Unix(100, 0)
	draw := func(gtx layout.Context) {
		gtx.Constraints = layout.Exact(image.Pt(340, 600))
		gtx.Now = now
		queue.Layout(gtx, e)
	}
	h.frame(draw)
	first, second := queue.items[queueEntryKey{videoID: "a"}], queue.items[queueEntryKey{videoID: "b"}]
	for _, row := range []*queueRowState{first, second} {
		h.frame(func(gtx layout.Context) {
			gtx.Now = now
			queue.doom(gtx, e, row)
		})
	}
	now = now.Add(time.Second)
	h.frame(draw) // folded away: the first is sent, the second waits
	if queue.sent != first || len(queue.doomed) != 1 {
		t.Fatalf("sent the first = %v, %d waiting", queue.sent == first, len(queue.doomed))
	}
	raw, _ := json.Marshal(model.QueueSnapshot{Items: []model.QueueItem{{VideoID: "now"}, {VideoID: "b"}, {VideoID: "a"}}})
	if err := store.Apply(protocol.EventQueueChanged, raw); err != nil {
		t.Fatal(err)
	}
	queue.answered = true
	h.frame(draw)
	if queue.sent != second {
		t.Fatal("the second removal was not sent once the first had landed")
	}
	if row := queue.items[queueEntryKey{videoID: "a"}]; row == nil || row.removing {
		t.Fatal("the remaining copy is still marked as removed")
	}
	// refused: the row comes back
	queue.answered, queue.failed = true, true
	h.frame(draw)
	if queue.sent != nil || second.removing {
		t.Fatal("a refused removal stayed hidden")
	}
	// asked while the list is then left unseen: dropped, not sent to a later queue
	h.frame(func(gtx layout.Context) {
		gtx.Now = now
		queue.doom(gtx, e, second)
	})
	now = now.Add(time.Minute)
	h.frame(draw)
	if queue.sent != nil || second.removing {
		t.Fatal("a stale removal was sent")
	}
}

// Copies of a song that were never drawn leave gaps in the row states.
func TestSettlingARemovalMovesLaterCopiesAcrossGaps(t *testing.T) {
	removed, waiting := &queueRowState{}, &queueRowState{removing: true}
	queue := Queue{sent: removed, items: map[queueEntryKey]*queueRowState{
		{videoID: "a"}:                removed,
		{videoID: "a", occurrence: 3}: waiting,
	}}
	queue.settle()
	if len(queue.items) != 1 || queue.items[queueEntryKey{videoID: "a", occurrence: 2}] != waiting {
		t.Fatalf("items = %v", queue.items)
	}
}
