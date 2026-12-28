package widgets

import (
	"bufio"
	"context"
	"encoding/json"
	"image"
	"net"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/conn"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// The sidebar dialogs answer the daemon between frames, so these tests press
// through real input against a fake daemon that holds every answer until the
// test delivers it.

// the 640 dp editor card puts Save near the actions row's right edge and
// Delete a little in from its left edge.
const (
	editorSaveX   = (dialogWindowW+640)/2 - 60
	editorDeleteX = 320
)

const (
	dialogWindowW = 900
	dialogWindowH = 760
	// the actions row right-aligns its plaques inside the centered 520 dp
	// card, so a point near the card's right edge lies over the last plaque
	// whatever the style's dialog padding is
	dialogButtonX = (dialogWindowW+520)/2 - 50
	// the first plaque of the editor's row sits at the inner left edge
	dialogFirstX = (dialogWindowW-520)/2 + 60
)

// dialogTestNav records what the dialogs send to the router.
type dialogTestNav struct {
	env.Nav
	pushes []env.Route
	backs  int
	at     string // the playlist on screen, "local:1" when empty
}

func (n *dialogTestNav) Push(r env.Route) { n.pushes = append(n.pushes, r) }

func (n *dialogTestNav) Back() bool { n.backs++; return true }

func (n *dialogTestNav) Current() env.Route {
	id := n.at
	if id == "" {
		id = "local:1"
	}
	return env.Route{Kind: env.RoutePlaylist, ID: id}
}

// gatedDaemon is a fake daemon: hello and subscribe are answered at once, an
// app request is handed to the test and its reply waits until the test writes
// one, so presses can be made while the answer is still awaited.
type gatedDaemon struct {
	held    chan protocol.Request
	respond chan protocol.Response
	done    chan struct{}
	hello   chan struct{}
	client  *conn.Client
}

func newGatedDaemon(t *testing.T) *gatedDaemon {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "ryotunesd.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	d := &gatedDaemon{
		held:    make(chan protocol.Request, 32),
		respond: make(chan protocol.Response, 32),
		done:    make(chan struct{}),
		hello:   make(chan struct{}),
	}
	go d.serve(listener)
	t.Cleanup(func() {
		close(d.done)
		_ = listener.Close()
	})
	d.client = conn.NewPath(socket)
	t.Cleanup(d.client.Close)
	// the first press must not beat the handshake
	select {
	case <-d.hello:
	case <-time.After(5 * time.Second):
		t.Fatal("the client never said hello")
	}
	return d
}

func (d *gatedDaemon) serve(listener net.Listener) {
	connection, err := listener.Accept()
	if err != nil {
		return
	}
	defer connection.Close()
	reader := bufio.NewReader(connection)
	encoder := json.NewEncoder(connection)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return
		}
		var request protocol.Request
		if json.Unmarshal(line, &request) != nil {
			continue
		}
		if request.Method == protocol.MethodHello || request.Method == protocol.MethodSubscribe {
			if encoder.Encode(protocol.Response{ID: request.ID, Result: json.RawMessage("{}")}) != nil {
				return
			}
			if request.Method == protocol.MethodHello {
				select {
				case <-d.hello:
				default:
					close(d.hello)
				}
			}
			continue
		}
		select {
		case d.held <- request:
		case <-d.done:
			return
		}
		select {
		case reply := <-d.respond:
			reply.ID = request.ID
			if encoder.Encode(reply) != nil {
				return
			}
		case <-d.done:
			return
		}
	}
}

// await returns the next app request naming method, failing after within.
func (d *gatedDaemon) await(t *testing.T, method string, within time.Duration) protocol.Request {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		select {
		case request := <-d.held:
			if request.Method == method {
				return request
			}
		case <-time.After(time.Until(deadline)):
			t.Fatalf("timed out waiting for the daemon to receive %s", method)
		}
	}
}

// quiet fails when a request naming method arrives inside quiet.
func (d *gatedDaemon) quiet(t *testing.T, method string, wait time.Duration) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for {
		select {
		case request := <-d.held:
			if request.Method == method {
				t.Fatalf("the daemon received %s while it should have been idle", method)
			}
		case <-time.After(time.Until(deadline)):
			return
		}
	}
}

func createdReply() protocol.Response {
	// a local library answers with the local playlist prefix, which is what
	// decides whether the add chain uses the local endpoint
	return protocol.Response{Result: json.RawMessage(`"` + model.LocalPlaylistPrefix + `1"`)}
}

func nullReply() protocol.Response {
	return protocol.Response{Result: json.RawMessage("null")}
}

func failedReply(message string) protocol.Response {
	return protocol.Response{Error: &protocol.Error{Code: protocol.ErrorFailed, Message: message}}
}

// dialogHarness lays one widget in a window with a pointer router, the way
// the shell lays the sidebar dialogs at window level.
type dialogHarness struct {
	e      *env.Env
	ops    op.Ops
	router input.Router
	now    time.Time
}

func newDialogHarness(t *testing.T) *dialogHarness {
	t.Helper()
	anim.SetReduce(true)
	t.Cleanup(func() { anim.SetReduce(false) })
	theme := look.NewTheme(palette.Signature(true), libtheme.Comfortable)
	theme.Class = look.Expanded
	e := &env.Env{Th: theme, Overlays: new(look.Overlays), Nav: &dialogTestNav{}}
	e.Go = func(run func(context.Context)) { go run(context.Background()) }
	return &dialogHarness{e: e, now: time.Unix(100, 0)}
}

func (h *dialogHarness) frame(draw layout.Widget) {
	h.ops.Reset()
	h.now = h.now.Add(16 * time.Millisecond)
	gtx := layout.Context{
		Ops: &h.ops, Source: h.router.Source(), Now: h.now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(dialogWindowW, dialogWindowH)),
	}
	// the shell delivers daemon answers at the start of every frame
	act.PendingClipboard(gtx)
	draw(gtx)
	h.router.Frame(&h.ops)
}

// frames lays draw count times; a tap needs one pass to find its target and
// the next to land the release on it.
func (h *dialogHarness) frames(draw layout.Widget, count int) {
	for range count {
		h.frame(draw)
	}
}

// settle keeps laying until ready reports true or a real second passes.
func (h *dialogHarness) settle(draw layout.Widget, ready func() bool) {
	deadline := time.Now().Add(time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			return
		}
		h.frame(draw)
	}
}

// until lays frames until the fake daemon receives method: answers are
// delivered at the start of a frame, so a reply that triggers the next
// request needs frames to run while the test waits for it.
func (h *dialogHarness) until(t *testing.T, d *gatedDaemon, method string, draw layout.Widget) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.frame(draw)
		select {
		case request := <-d.held:
			if request.Method == method {
				return
			}
		default:
		}
	}
	t.Fatalf("the daemon never received %s", method)
}

// tap queues a full mouse click at at and lays the frames that carry it.
func (h *dialogHarness) tap(draw layout.Widget, at image.Point) {
	position := f32.Pt(float32(at.X)+.5, float32(at.Y)+.5)
	h.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Buttons: pointer.ButtonPrimary, Position: position},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Position: position},
	)
	h.frames(draw, 2)
}

// move queues a mouse motion to at and lays the frames that carry it.
func (h *dialogHarness) move(draw layout.Widget, at image.Point) {
	position := f32.Pt(float32(at.X)+.5, float32(at.Y)+.5)
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 1, Position: position})
	h.frames(draw, 2)
}

// locate moves along the column at x (up from the bottom, or down from the
// top) until hover reports the wanted control under the pointer. It never
// presses, so the sweep can create, add, delete, or close nothing.
func locate(t *testing.T, h *dialogHarness, draw layout.Widget, x int, up bool, hover func() bool) image.Point {
	t.Helper()
	y, step := 200, 6
	if up {
		y, step = dialogWindowH-100, -6
	}
	for y >= 200 && y <= dialogWindowH-100 {
		h.move(draw, image.Pt(x, y))
		if hover() {
			return image.Pt(x, y)
		}
		y += step
	}
	t.Fatalf("nothing along the column at x=%d ever took a hover", x)
	return image.Point{}
}

func testTracks(n int) []model.Track {
	tracks := make([]model.Track, n)
	for i := range tracks {
		tracks[i] = model.Track{VideoID: string(rune('a' + i)), Title: "Song"}
	}
	return tracks
}

func testPlaylists(n int) []model.BrowseItem {
	items := make([]model.BrowseItem, n)
	for i := range items {
		items[i] = model.BrowseItem{ID: model.LocalPlaylistPrefix + string(rune('1'+i)), Title: "List", Kind: "playlist"}
	}
	return items
}

// newPlaylistCreatePoint sweeps the live sidebar dialog for its Create
// plaque, on the scanner connection, and rewinds the probe's press.
func newPlaylistCreatePoint(t *testing.T, h *dialogHarness, draw layout.Widget, dialog *NewPlaylistDialog) image.Point {
	t.Helper()
	return locate(t, h, draw, dialogButtonX, true, func() bool { return dialog.add.create.Hovered() })
}

// TestTheSidebarNewPlaylistClosesOnceMade walks the live report: press New
// playlist, press Create twice before the answer (one call), see the dialog
// close on the frame after the answer, press the empty space where Create was
// (no call), and open it again fresh.
func TestTheSidebarNewPlaylistClosesOnceMade(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	h.e.Conn = scanner.client
	nav := h.e.Nav.(*dialogTestNav)
	dialog := &NewPlaylistDialog{}
	draw := func(gtx layout.Context) layout.Dimensions { dialog.Layout(gtx, h.e); return layout.Dimensions{} }

	// the sidebar button opens it
	dialog.Open = true
	h.settle(draw, func() bool { return dialog.add.Open })
	if !dialog.add.Open {
		t.Fatal("opening the sidebar dialog did not open the inner dialog")
	}
	create := newPlaylistCreatePoint(t, h, draw, dialog)

	h.e.Conn = daemon.client
	h.tap(draw, create)
	h.tap(draw, create)
	daemon.await(t, protocol.MethodCreatePlaylist, 3*time.Second)
	if !dialog.add.busy {
		t.Fatal("Create did not mark the dialog busy while the answer was awaited")
	}
	if !dialog.add.create.Busy {
		t.Fatal("the Create plaque does not show it is busy")
	}
	daemon.quiet(t, protocol.MethodCreatePlaylist, 300*time.Millisecond)

	// the answer comes: closed on the next frame
	daemon.respond <- createdReply()
	h.settle(draw, func() bool { return !dialog.Open })
	if dialog.add.Open || dialog.Open {
		t.Fatalf("the answer left the dialog open: inner %v outer %v", dialog.add.Open, dialog.Open)
	}
	if len(nav.pushes) != 1 || nav.pushes[0].Kind != env.RoutePlaylist {
		t.Fatalf("making the playlist pushed %v, want the new playlist route once", nav.pushes)
	}

	// pressing the empty space where Create was calls nothing
	h.tap(draw, create)
	h.frames(draw, 2)
	daemon.quiet(t, protocol.MethodCreatePlaylist, 300*time.Millisecond)

	// the sidebar can open it again and it starts fresh
	dialog.Open = true
	h.settle(draw, func() bool { return dialog.add.Open })
	if !dialog.add.Open {
		t.Fatal("the dialog did not reopen")
	}
	if dialog.add.busy || dialog.add.createErr != "" {
		t.Fatalf("the reopened dialog kept state: busy %v notice %q", dialog.add.busy, dialog.add.createErr)
	}
	if text := dialog.add.newTitle.Text(); text != "New playlist" {
		t.Fatalf("the reopened dialog kept the title %q", text)
	}
	create = newPlaylistCreatePoint(t, h, draw, dialog)
	h.e.Conn = daemon.client
	h.tap(draw, create)
	daemon.await(t, protocol.MethodCreatePlaylist, 3*time.Second)
	daemon.respond <- createdReply()
	h.settle(draw, func() bool { return !dialog.Open })
	if dialog.Open {
		t.Fatal("the dialog stayed open after the second playlist was made")
	}
	if len(nav.pushes) != 2 {
		t.Fatalf("pushed %d routes, want one per playlist made", len(nav.pushes))
	}
}

// TestANewPlaylistErrorStaysOpenWithTheNotice: a failed answer keeps the
// dialog open with its notice, and the next press calls again.
func TestANewPlaylistErrorStaysOpenWithTheNotice(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	h.e.Conn = scanner.client
	dialog := &NewPlaylistDialog{Open: true}
	draw := func(gtx layout.Context) layout.Dimensions { dialog.Layout(gtx, h.e); return layout.Dimensions{} }
	h.settle(draw, func() bool { return dialog.add.Open })
	create := newPlaylistCreatePoint(t, h, draw, dialog)

	h.e.Conn = daemon.client
	h.tap(draw, create)
	daemon.await(t, protocol.MethodCreatePlaylist, 3*time.Second)
	daemon.respond <- failedReply("the library is read-only")
	h.settle(draw, func() bool { return dialog.add.createErr != "" })
	if !dialog.Open || !dialog.add.Open {
		t.Fatal("a failed create closed the dialog")
	}
	if notice := dialog.add.createErr; notice != "the library is read-only" {
		t.Fatalf("the dialog shows notice %q, want the daemon's message", notice)
	}

	// the notice moves the actions row; sweep it again, then Create works
	// again and a success closes
	h.e.Conn = scanner.client
	create = newPlaylistCreatePoint(t, h, draw, dialog)
	h.e.Conn = daemon.client
	h.tap(draw, create)
	daemon.await(t, protocol.MethodCreatePlaylist, 3*time.Second)
	daemon.respond <- createdReply()
	h.settle(draw, func() bool { return !dialog.Open })
	if dialog.Open {
		t.Fatal("the dialog stayed open after the retried create")
	}
}

// TestAnOldAnswerLeavesTheReopenedDialogAlone: close while the answer is
// awaited, open again, and the old answer must not close the new dialog or
// move the person to another page; the new answer still works.
func TestAnOldAnswerLeavesTheReopenedDialogAlone(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	h.e.Conn = scanner.client
	nav := h.e.Nav.(*dialogTestNav)
	said := recordToasts(h)
	dialog := &NewPlaylistDialog{Open: true}
	draw := func(gtx layout.Context) layout.Dimensions { dialog.Layout(gtx, h.e); return layout.Dimensions{} }
	h.settle(draw, func() bool { return dialog.add.Open })
	create := newPlaylistCreatePoint(t, h, draw, dialog)

	h.e.Conn = daemon.client
	h.tap(draw, create)
	daemon.await(t, protocol.MethodCreatePlaylist, 3*time.Second)
	// the person cancels outside the card and asks again before the answer
	h.tap(draw, image.Pt(40, 40))
	h.frames(draw, 3)
	if dialog.Open {
		t.Fatal("pressing outside the card did not close the dialog")
	}
	dialog.Open = true
	h.settle(draw, func() bool { return dialog.add.Open })
	if !dialog.add.Open {
		t.Fatal("the dialog did not reopen")
	}
	daemon.respond <- createdReply()
	h.settle(draw, func() bool { return len(*said) > 0 })
	h.frames(draw, 4)
	if !dialog.Open || !dialog.add.Open {
		t.Fatal("the old answer closed the reopened dialog")
	}
	if len(*said) != 1 || (*said)[0] != "Playlist created" {
		t.Fatalf("the person was told %q, want the playlist made", *said)
	}
	if len(nav.pushes) != 0 {
		t.Fatalf("the old answer pushed %v, want the person to stay put", nav.pushes)
	}
	h.e.Conn = scanner.client
	create = newPlaylistCreatePoint(t, h, draw, dialog)
	h.e.Conn = daemon.client
	h.tap(draw, create)
	daemon.await(t, protocol.MethodCreatePlaylist, 3*time.Second)
	if len(nav.pushes) != 0 {
		t.Fatalf("the new dialog pushed %v before its own answer", nav.pushes)
	}
	daemon.respond <- createdReply()
	h.settle(draw, func() bool { return !dialog.Open })
	if dialog.Open {
		t.Fatal("the new answer did not close the dialog")
	}
	if len(nav.pushes) != 1 {
		t.Fatalf("pushed %v, want exactly the new playlist", nav.pushes)
	}
}

// addScanPoints sweeps the live songs dialog for the first playlist row
// (top-down) and the Create plaque (bottom-up).
func addScanPoints(t *testing.T, h *dialogHarness, draw layout.Widget, dialog *AddToPlaylistDialog) (create, row image.Point) {
	t.Helper()
	first := dialog.playlists[0].ID
	row = locate(t, h, draw, dialogButtonX-160, false, func() bool { return dialog.rows[first].click.Hovered() })
	create = locate(t, h, draw, dialogButtonX, true, func() bool { return dialog.create.Hovered() })
	return create, row
}

// TestAddingThroughANewPlaylistAnswersOnce: in the songs dialog, Create
// pressed while the answer is awaited makes one playlist, and row presses
// cannot interrupt the add chain its answer starts.
func TestAddingThroughANewPlaylistAnswersOnce(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	h.e.Conn = scanner.client
	h.e.LibraryPlaylists = testPlaylists(4)
	nav := h.e.Nav.(*dialogTestNav)
	dialog := &AddToPlaylistDialog{Open: true, Tracks: testTracks(2)}
	draw := func(gtx layout.Context) layout.Dimensions { dialog.Layout(gtx, h.e); return layout.Dimensions{} }
	h.settle(draw, func() bool { return dialog.loaded })
	create, row := addScanPoints(t, h, draw, dialog)

	h.e.Conn = daemon.client
	h.tap(draw, create)
	h.tap(draw, create)
	daemon.await(t, protocol.MethodCreatePlaylist, 3*time.Second)
	daemon.quiet(t, protocol.MethodCreatePlaylist, 300*time.Millisecond)
	daemon.respond <- createdReply()
	h.until(t, daemon, protocol.MethodAddToLocalPlaylist, draw)
	// pressing a playlist row twice while the chain runs adds nothing extra
	h.tap(draw, row)
	h.tap(draw, row)
	daemon.quiet(t, protocol.MethodAddToLocalPlaylist, 300*time.Millisecond)
	daemon.respond <- nullReply()
	h.until(t, daemon, protocol.MethodAddToLocalPlaylist, draw)
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return !dialog.Open })
	if dialog.Open {
		t.Fatal("the songs dialog stayed open after the playlist was made and filled")
	}
	daemon.quiet(t, protocol.MethodAddToLocalPlaylist, 300*time.Millisecond)
	if len(nav.pushes) != 0 {
		t.Fatalf("adding songs pushed %v, want the dialog to just close", nav.pushes)
	}
}

// TestTwoQuickPressesOnAPlaylistRowAddOnce: a row pressed twice before the
// daemon answers does not add the songs twice.
func TestTwoQuickPressesOnAPlaylistRowAddOnce(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	h.e.Conn = scanner.client
	h.e.LibraryPlaylists = testPlaylists(4)
	dialog := &AddToPlaylistDialog{Open: true, Tracks: testTracks(2)}
	draw := func(gtx layout.Context) layout.Dimensions { dialog.Layout(gtx, h.e); return layout.Dimensions{} }
	h.settle(draw, func() bool { return dialog.loaded })
	_, row := addScanPoints(t, h, draw, dialog)

	h.e.Conn = daemon.client
	h.tap(draw, row)
	h.tap(draw, row)
	daemon.await(t, protocol.MethodAddToLocalPlaylist, 3*time.Second)
	daemon.quiet(t, protocol.MethodAddToLocalPlaylist, 300*time.Millisecond)
	daemon.respond <- nullReply()
	h.until(t, daemon, protocol.MethodAddToLocalPlaylist, draw)
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return !dialog.Open })
	if dialog.Open {
		t.Fatal("adding every song left the songs dialog open")
	}
	daemon.quiet(t, protocol.MethodAddToLocalPlaylist, 300*time.Millisecond)
}

// recordToasts keeps what the person is told.
func recordToasts(h *dialogHarness) *[]string {
	said := new([]string)
	h.e.Toast = func(message string, _ env.ToastKind) { *said = append(*said, message) }
	return said
}

// reopen closes the songs dialog from outside and opens it again.
func reopen(h *dialogHarness, draw layout.Widget, dialog *AddToPlaylistDialog) {
	old := dialog.req
	dialog.Open = false
	h.frames(draw, 4)
	dialog.Open = true
	h.settle(draw, func() bool { return dialog.req > old && dialog.loaded })
}

// TestAnOldAddChainFinishesAndLeavesTheReopenedDialog: closing the songs
// dialog mid-chain and opening it again loses no song and no toast, and the
// old chain cannot close the fresh dialog.
func TestAnOldAddChainFinishesAndLeavesTheReopenedDialog(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	h.e.Conn = scanner.client
	h.e.LibraryPlaylists = testPlaylists(4)
	said := recordToasts(h)
	dialog := &AddToPlaylistDialog{Open: true, Tracks: testTracks(2)}
	draw := func(gtx layout.Context) layout.Dimensions { dialog.Layout(gtx, h.e); return layout.Dimensions{} }
	h.settle(draw, func() bool { return dialog.loaded })
	_, row := addScanPoints(t, h, draw, dialog)

	h.e.Conn = daemon.client
	h.tap(draw, row)
	daemon.await(t, protocol.MethodAddToLocalPlaylist, 3*time.Second)
	reopen(h, draw, dialog)
	daemon.respond <- nullReply()
	h.until(t, daemon, protocol.MethodAddToLocalPlaylist, draw)
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return len(*said) > 0 })
	h.frames(draw, 4)
	if len(*said) != 1 || (*said)[0] != "Added to playlist" {
		t.Fatalf("the person was told %q, want the songs added once", *said)
	}
	if !dialog.Open {
		t.Fatal("the old add chain closed the reopened dialog")
	}
}

// TestAnOldCreateStillGetsItsSongs: the window is reopened before the create
// answer; the songs still go into the new playlist and the fresh window stays.
func TestAnOldCreateStillGetsItsSongs(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	h.e.Conn = scanner.client
	h.e.LibraryPlaylists = testPlaylists(4)
	said := recordToasts(h)
	dialog := &AddToPlaylistDialog{Open: true, Tracks: testTracks(2)}
	draw := func(gtx layout.Context) layout.Dimensions { dialog.Layout(gtx, h.e); return layout.Dimensions{} }
	h.settle(draw, func() bool { return dialog.loaded })
	create, _ := addScanPoints(t, h, draw, dialog)

	h.e.Conn = daemon.client
	h.tap(draw, create)
	daemon.await(t, protocol.MethodCreatePlaylist, 3*time.Second)
	reopen(h, draw, dialog)
	daemon.respond <- createdReply()
	h.until(t, daemon, protocol.MethodAddToLocalPlaylist, draw)
	daemon.respond <- nullReply()
	h.until(t, daemon, protocol.MethodAddToLocalPlaylist, draw)
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return len(*said) > 0 })
	h.frames(draw, 4)
	if len(*said) != 1 || (*said)[0] != "Added to playlist" {
		t.Fatalf("the person was told %q, want the songs added", *said)
	}
	if !dialog.Open {
		t.Fatal("the old create closed the reopened dialog")
	}
}

// openEditor lays the editor on page and returns where its Save plaque is.
func openEditor(t *testing.T, h *dialogHarness, draw layout.Widget, dialog *EditPlaylistDialog) image.Point {
	t.Helper()
	h.settle(draw, func() bool { return dialog.initialized == dialog.Page })
	return locate(t, h, draw, editorSaveX, true, func() bool { return dialog.save.Hovered() })
}

// TestAFailedSaveAfterReopenStillSaysSo: the error toast comes and the fresh
// editor stays open.
func TestAFailedSaveAfterReopenStillSaysSo(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	said := recordToasts(h)
	h.e.Conn = scanner.client
	dialog := &EditPlaylistDialog{Open: true, Page: editorRoadsPage()}
	draw := func(gtx layout.Context) layout.Dimensions { dialog.Layout(gtx, h.e); return layout.Dimensions{} }
	save := openEditor(t, h, draw, dialog)

	h.e.Conn = daemon.client
	h.tap(draw, save)
	daemon.await(t, protocol.MethodEditPlaylistDetails, 3*time.Second)
	dialog.Open = false
	h.frames(draw, 4)
	dialog.Open = true
	h.frames(draw, 4)
	daemon.respond <- failedReply("the library is read-only")
	h.settle(draw, func() bool { return len(*said) > 0 })
	h.frames(draw, 4)
	if len(*said) != 1 || (*said)[0] != "the library is read-only" {
		t.Fatalf("the person was told %q, want the daemon's message", *said)
	}
	if !dialog.Open {
		t.Fatal("the old save closed the reopened editor")
	}
}

// TestASaveAnswerChangesOnlyItsOwnPage: the editor is reopened on another page
// before the answer; only the saved page changes and the new window stays.
func TestASaveAnswerChangesOnlyItsOwnPage(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	said := recordToasts(h)
	h.e.Conn = scanner.client
	first := editorRoadsPage()
	dialog := &EditPlaylistDialog{Open: true, Page: first}
	draw := func(gtx layout.Context) layout.Dimensions { dialog.Layout(gtx, h.e); return layout.Dimensions{} }
	save := openEditor(t, h, draw, dialog)

	h.e.Conn = daemon.client
	h.tap(draw, save)
	daemon.await(t, protocol.MethodEditPlaylistDetails, 3*time.Second)
	dialog.Open = false
	h.frames(draw, 4)
	second := editorRoadsPage()
	dialog.Page, dialog.Open = second, true
	h.frames(draw, 4)
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return len(*said) > 0 })
	if first.Privacy == nil {
		t.Fatal("the saved page did not take the answer")
	}
	if second.Privacy != nil {
		t.Fatal("the answer was written into another page")
	}
	h.frames(draw, 4)
	if !dialog.Open {
		t.Fatal("the old save closed the reopened editor")
	}
}

// TestADeleteAnswerElsewhereDoesNotGoBack: the person has moved on when the
// delete is answered, so they are told and stay where they are.
func TestADeleteAnswerElsewhereDoesNotGoBack(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	said := recordToasts(h)
	nav := h.e.Nav.(*dialogTestNav)
	var accept func()
	h.e.Confirm = func(_, _, _, _ string, run func()) { accept = run }
	h.e.Conn = scanner.client
	dialog := &EditPlaylistDialog{Open: true, Page: editorRoadsPage()}
	draw := func(gtx layout.Context) layout.Dimensions { dialog.Layout(gtx, h.e); return layout.Dimensions{} }
	openEditor(t, h, draw, dialog)
	del := locate(t, h, draw, editorDeleteX, true, func() bool { return dialog.delete.Hovered() })

	h.e.Conn = daemon.client
	h.tap(draw, del)
	accept()
	daemon.await(t, protocol.MethodDeletePlaylist, 3*time.Second)
	nav.at = "local:2"
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return len(*said) > 0 })
	if len(*said) != 1 {
		t.Fatalf("the person was told %q, want the delete once", *said)
	}
	if nav.backs != 0 {
		t.Fatal("the delete answer went back from a page the person had moved to")
	}
}

// TestAWindowClosedByItsAnswerOpensFresh: the menu stops laying a dialog once
// it is closed, and the next opening must still get its own token.
func TestAWindowClosedByItsAnswerOpensFresh(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	h.e.Conn = scanner.client
	h.e.LibraryPlaylists = testPlaylists(4)
	dialog := &AddToPlaylistDialog{Open: true, Tracks: testTracks(1)}
	draw := func(gtx layout.Context) layout.Dimensions {
		if dialog.Open {
			dialog.Layout(gtx, h.e)
		}
		return layout.Dimensions{}
	}
	h.settle(draw, func() bool { return dialog.loaded })
	_, row := addScanPoints(t, h, draw, dialog)
	h.e.Conn = daemon.client
	h.tap(draw, row)
	daemon.await(t, protocol.MethodAddToLocalPlaylist, 3*time.Second)
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return !dialog.Open })
	old := dialog.req
	dialog.Open = true
	h.frames(draw, 2)
	if dialog.req == old {
		t.Fatal("the next opening kept the token of the window the answer closed")
	}

	editor := &EditPlaylistDialog{Open: true, Page: editorRoadsPage()}
	draw = func(gtx layout.Context) layout.Dimensions {
		if editor.Open {
			editor.Layout(gtx, h.e)
		}
		return layout.Dimensions{}
	}
	h.e.Conn = scanner.client
	save := openEditor(t, h, draw, editor)
	h.e.Conn = daemon.client
	h.tap(draw, save)
	daemon.await(t, protocol.MethodEditPlaylistDetails, 3*time.Second)
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return !editor.Open })
	old = editor.req
	editor.Open = true
	h.frames(draw, 2)
	if editor.req == old {
		t.Fatal("the next editor opening kept the old token")
	}
}

// recordedConfirm stands in for the shell's question dialog: it shows the
// real look.Confirm, so a second press hits the overlay instead of the
// button, and keeps the answer for the test to take when it is time.
type recordedConfirm struct {
	dialog        look.Confirm
	title, body   string
	action, proof string
	asked         int
	accept        func()
}

func (c *recordedConfirm) ask(title, body, action, required string, run func()) {
	c.asked++
	c.title, c.body, c.action, c.proof = title, body, action, required
	c.accept = run
	c.dialog.Dialog.Open = true
}

func (c *recordedConfirm) layout(gtx layout.Context, th *libtheme.Theme) {
	if !c.dialog.Dialog.Open {
		return
	}
	if c.dialog.Layout(gtx, th, c.title, c.body, c.action, c.proof) && c.accept != nil {
		run := c.accept
		c.accept = nil
		run()
	}
	if c.dialog.Closed() {
		c.dialog.Dialog.Open = false
	}
}

// editorRoadsPage is the playlist the editor tests point at.
func editorRoadsPage() *model.PlaylistPage {
	title := "Roads"
	return &model.PlaylistPage{Title: &title}
}

// TestTheEditorSendsOneAnswerPerPress: Save pressed twice calls once and its
// answer closes the editor, and a Delete held until answered is never asked
// of the person twice, which is what used to delete twice and go back twice.
func TestTheEditorSendsOneAnswerPerPress(t *testing.T) {
	h := newDialogHarness(t)
	scanner := newGatedDaemon(t)
	daemon := newGatedDaemon(t)
	page := editorRoadsPage()
	probe := &recordedConfirm{}
	h.e.Confirm = probe.ask
	h.e.Conn = scanner.client
	dialog := &EditPlaylistDialog{Open: true, Page: page}
	draw := func(gtx layout.Context) layout.Dimensions {
		dialog.Layout(gtx, h.e)
		probe.layout(gtx, h.e.Th.Theme)
		return layout.Dimensions{}
	}
	h.settle(draw, func() bool { return dialog.initialized == page })

	save := locate(t, h, draw, editorSaveX, true, func() bool { return dialog.save.Hovered() })

	h.e.Conn = daemon.client
	h.tap(draw, save)
	h.tap(draw, save)
	daemon.await(t, protocol.MethodEditPlaylistDetails, 3*time.Second)
	if !dialog.saveBusy {
		t.Fatal("Save did not mark the editor busy while the answer was awaited")
	}
	if !dialog.save.Busy {
		t.Fatal("the Save plaque does not show it is busy")
	}
	daemon.quiet(t, protocol.MethodEditPlaylistDetails, 300*time.Millisecond)
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return !dialog.Open })
	if dialog.Open {
		t.Fatal("the saved editor stayed open")
	}

	// the Delete plaque sits inside the actions row's left end
	dialog = &EditPlaylistDialog{Open: true, Page: page}
	h.e.Conn = scanner.client
	h.settle(draw, func() bool { return dialog.initialized == page })
	del := locate(t, h, draw, editorDeleteX, true, func() bool { return dialog.delete.Hovered() })
	nav := h.e.Nav.(*dialogTestNav)
	h.e.Conn = daemon.client
	h.tap(draw, del)
	h.tap(draw, del)
	if probe.asked != 1 {
		t.Fatalf("the Delete button asked %d confirmations, want one", probe.asked)
	}
	// the question is answered, and its delete request goes out
	run := probe.accept
	probe.dialog.Dialog.Open = false
	probe.accept = nil
	run()
	h.frames(draw, 2)
	daemon.await(t, protocol.MethodDeletePlaylist, 3*time.Second)
	backs := nav.backs
	h.tap(draw, del)
	if probe.asked != 1 {
		t.Fatal("pressing Delete again while the answer is awaited asked a second question")
	}
	daemon.quiet(t, protocol.MethodDeletePlaylist, 300*time.Millisecond)
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return !dialog.Open })
	if dialog.Open {
		t.Fatal("the deleted playlist left its editor open")
	}
	if nav.backs != backs+1 {
		t.Fatalf("the delete answer went back %d times, want once", nav.backs-backs)
	}
}

// TestOpeningForOtherSongsWhileTheFirstAreAdded: the first chain must not close the window
// that was opened for other songs without closing it in between.
func TestOpeningForOtherSongsWhileTheFirstAreAdded(t *testing.T) {
	h := newDialogHarness(t)
	scanner, daemon := newGatedDaemon(t), newGatedDaemon(t)
	h.e.Conn = scanner.client
	h.e.LibraryPlaylists = testPlaylists(4)
	said := recordToasts(h)
	menu := &ItemMenu{}
	draw := func(gtx layout.Context) layout.Dimensions { menu.LayoutDialogs(gtx, h.e); return layout.Dimensions{} }
	menu.OpenAdd(testTracks(1)...)
	h.settle(draw, func() bool { return menu.add.loaded })
	_, row := addScanPoints(t, h, draw, &menu.add)
	h.e.Conn = daemon.client
	h.tap(draw, row)
	daemon.await(t, protocol.MethodAddToLocalPlaylist, 3*time.Second)
	menu.OpenAdd(testTracks(3)...)
	h.frames(draw, 4)
	daemon.respond <- nullReply()
	h.settle(draw, func() bool { return len(*said) > 0 })
	h.frames(draw, 4)
	if !menu.add.Open {
		t.Fatal("the first songs closed the window for the others")
	}
}

// TestTheSidebarDialogOpensInTheFrameAfterItClosed: an opening asked for at once is not lost.
func TestTheSidebarDialogOpensInTheFrameAfterItClosed(t *testing.T) {
	h := newDialogHarness(t)
	h.e.Conn = newGatedDaemon(t).client
	dialog := &NewPlaylistDialog{Open: true}
	draw := func(gtx layout.Context) layout.Dimensions { return dialog.Layout(gtx, h.e) }
	h.frames(draw, 4)
	position := f32.Pt(5, 5)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Buttons: pointer.ButtonPrimary, Position: position})
	for i := 0; dialog.Open && i < 10; i++ {
		h.frame(draw)
	}
	if dialog.Open {
		t.Fatal("a press outside did not close the dialog")
	}
	dialog.Open = true
	h.frames(draw, 3)
	if !dialog.Open {
		t.Fatal("the next opening was lost")
	}
}
