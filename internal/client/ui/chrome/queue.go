package chrome

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/tokens"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/pages/pagesheet"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/widgets"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// Queue row geometry, in dp: the row, its leading column (the numeral, the
// grip on hover, the playing glyph) and the Hub's row cut.
const (
	queueRowTall unit.Dp = 56
	queueLead    unit.Dp = 24
	queueRowCut  unit.Dp = 6
)

// longQueue is how many rows still get their state up front.
const longQueue = 1000

type queueEntryKind uint8

const (
	queueSection queueEntryKind = iota
	queueTrack
)

type queueEntryKey struct {
	videoID    string
	occurrence int
}

type queueEntry struct {
	kind  queueEntryKind
	title string
	count int
	row   state.QueueRow
	key   queueEntryKey
	// ordinal is the absolute queue place (Index+1), matching the bar's
	// facts line; last marks the group's last row, which carries no rule
	ordinal int
	last    bool
	gap     bool
}

type queueRowState struct {
	click       kit.Click
	remove      kit.IconPlaque
	removeGlyph widgets.PressGlyph
	wash        look.RowWash
	selected    look.SelectWash
	drag        queueDrag
	context     queueContextArea
	arrival     anim.Tween
	arrivalSet  bool
	removal     anim.Tween
	removing    bool
	askedAt     time.Time
	lastSeen    uint64
	children    [7]layout.FlexChild
}

// removalStale is how long a removal may wait to be sent. Longer means the list
// was not on screen, and its song may since be in another queue.
const removalStale = 5 * time.Second

// doom starts a row's fold; sendRemovals tells the daemon once it has closed.
func (queue *Queue) doom(gtx layout.Context, e *env.Env, item *queueRowState) {
	item.removing, item.askedAt = true, gtx.Now
	item.removal.Duration = e.Th.Motion.HubUnfold
	item.removal.Ease = e.Th.EaseClose
	item.removal.Set(gtx, 1)
	item.removal.Set(gtx, 0)
	queue.doomed = append(queue.doomed, item)
}

// sendRemovals asks for one removal at a time. The daemon takes a position, and
// each removal moves the ones below it, so the next is read only once the queue
// without the last one is here.
func (queue *Queue) sendRemovals(gtx layout.Context, e *env.Env) {
	if queue.sent != nil {
		if !queue.answered || !queue.failed && queue.builtFrom == queue.sentFrom {
			return
		}
		queue.settle()
	}
	for len(queue.doomed) > 0 {
		item := queue.doomed[0]
		at := slices.IndexFunc(queue.entries, func(entry queueEntry) bool {
			return entry.kind == queueTrack && queue.items[entry.key] == item
		})
		if at >= 0 && gtx.Now.Sub(item.askedAt) < removalStale {
			if item.removal.Value(gtx) > 0.001 {
				return
			}
			queue.doomed = queue.doomed[1:]
			queue.sent, queue.sentFrom, queue.answered, queue.failed = item, queue.builtFrom, false, false
			act.Call[protocol.Null](e, protocol.MethodRemoveFromQueue, protocol.IndexParams{Index: queue.entries[at].row.Index}, func(_ protocol.Null, err error) {
				queue.answered, queue.failed = true, err != nil
				if err != nil && e.Toast != nil {
					e.Toast(err.Error(), env.ToastError)
				}
			})
			return
		}
		item.removing = false
		queue.doomed = queue.doomed[1:]
	}
}

// settle ends the answered removal. Rows are told apart by song and copy
// number, so the copies after a removed one take over the number before theirs.
func (queue *Queue) settle() {
	item := queue.sent
	queue.sent = nil
	item.removing = false
	if queue.failed {
		return
	}
	for key, state := range queue.items {
		if state != item {
			continue
		}
		delete(queue.items, key)
		// a long queue has no state for copies never drawn, so there are gaps
		var later []int
		for other := range queue.items {
			if other.videoID == key.videoID && other.occurrence > key.occurrence {
				later = append(later, other.occurrence)
			}
		}
		slices.Sort(later)
		for _, occurrence := range later {
			from := queueEntryKey{videoID: key.videoID, occurrence: occurrence}
			moved := queue.items[from]
			moved.lastSeen = queue.build
			delete(queue.items, from)
			queue.items[queueEntryKey{videoID: key.videoID, occurrence: occurrence - 1}] = moved
		}
		return
	}
}

type queueDrag struct {
	tag             struct{}
	pressed, active bool
	pointerID       pointer.ID
	start           f32.Point
	offset          image.Point
}

type queueContextArea struct{ tag struct{} }

// Queue renders the editable grouped playback queue as the Hub's ruled
// list: ruled group heads ("UP NEXT ---- 06"), rows numbered in the
// smallest mono with a vein rule between them, the Hub's row wash and lean
// on hover and press, and the selection wash on the row that plays.
type Queue struct {
	scroll    look.Scroller
	clear     kit.Plaque
	more      kit.IconPlaque
	moreGlyph widgets.PressGlyph
	menu      kit.Menu
	items     map[queueEntryKey]*queueRowState
	// removals wait in doomed; sent is the one the daemon has not settled yet
	doomed           []*queueRowState
	sent             *queueRowState
	sentFrom         uint64
	answered, failed bool
	seen             map[string]int
	entries          []queueEntry
	preview          []queueEntry
	dragRow          *queueRowState
	dragKey          queueEntryKey
	dragOriginY      int
	dragViewportY    int
	viewY            int
	scrollAt         time.Time
	build            uint64
	builtFrom        uint64 // QueueGroups.Revision
	builtSource      string
	initialized      bool
	menuTag          struct{}
	// lastQueueKey remembers the last collection the panel anchored for, so a
	// track change can re-anchor without yanking a user who scrolled history.
	lastQueueKey string

	loadingMore                 pagesheet.More
	fetchingMore, askedAtBottom bool
	retryMore                   bool
	requestedTail               queueTailKey
	clearedTail                 queueTailKey
	lastScroll                  time.Time
	stretch                     anim.Spring
	resume                      kit.Plaque
	resumeScroll                struct{}
	overflow                    float32
	overflowAt                  time.Time
	leftPausedBottom            bool
}

type queueTailKey struct {
	size    int
	videoID string
}

// Layout draws the queue body used by the right panel.
func (queue *Queue) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	return queue.LayoutList(gtx, e, layout.Inset{Bottom: 13, Left: 13, Right: 13})
}

// LayoutList draws the queue rows inside rows, or the empty state, which owns
// its spacing, in the whole area.
func (queue *Queue) LayoutList(gtx layout.Context, e *env.Env, rows layout.Inset) layout.Dimensions {
	current := e.Store.Snapshot()
	snapshot := current.Queue
	groups := e.Store.QueueGroups()
	source := ""
	if snapshot.SourceName != nil {
		source = strings.TrimSpace(*snapshot.SourceName)
	}
	queue.buildEntries(gtx, e.Th, e.Th.Motion.Notch, groups, i18n.Name(source))
	queue.sendRemovals(gtx, e)
	queue.anchorToPlaying(snapshot)
	if len(queue.entries) == 0 {
		queue.dragRow = nil
		return widgets.EmptyState(e, look.Icon.Queue, i18n.T("Nothing queued"), i18n.T("Play something and the next tracks show here."))(gtx)
	}
	allowMore := e.Conn != nil && e.Go != nil && current.Settings[string(model.SettingAutoplay)] != "false" &&
		snapshot.Repeat != model.RepeatAll && snapshot.Repeat != model.RepeatOne
	return rows.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return queue.layoutEntries(gtx, e, snapshot, allowMore)
	})
}

// While a row is held, input stays at its original viewport position; the
// virtual list only rearranges its presentation. The daemon sees one drop.
func (queue *Queue) layoutEntries(gtx layout.Context, e *env.Env, snapshot model.QueueSnapshot, allowMore bool) layout.Dimensions {
	rowHeight, headHeight := gtx.Dp(queueRowTall)+e.Th.RowGap(gtx), gtx.Dp(groupHeadTall)
	width := gtx.Constraints.Max.X
	entries := queue.entries
	queue.preview = queue.preview[:0]
	if item := queue.dragRow; item != nil {
		from := slices.IndexFunc(entries, func(entry queueEntry) bool { return entry.kind == queueTrack && entry.key == queue.dragKey })
		dropped := item.drag.update(gtx)
		if from < 0 {
			item.drag.pressed, item.drag.active = false, false
			dropped = false
		}
		if item.drag.active || dropped {
			if item.drag.active {
				mouseY := queue.dragOriginY + int(item.drag.start.Y) + item.drag.offset.Y
				// Scroll through the same virtual list when holding near a viewport edge.
				edge := gtx.Dp(24)
				if !gtx.Now.Before(queue.scrollAt) {
					if mouseY < edge && queue.viewY > 0 {
						queue.viewY = max(0, queue.viewY-gtx.Dp(12))
					}
					if mouseY > gtx.Constraints.Max.Y-edge && queue.scroll.Position.BeforeEnd {
						queue.viewY += gtx.Dp(12)
					}
					queue.scrollAt = gtx.Now.Add(time.Second / 60)
				}
				if mouseY < edge && queue.viewY > 0 || mouseY > gtx.Constraints.Max.Y-edge && queue.scroll.Position.BeforeEnd {
					gtx.Execute(op.InvalidateCmd{At: queue.scrollAt})
				}
			}
			center := queueEntryTop(entries, from, rowHeight, headHeight) + rowHeight/2 + item.drag.offset.Y + queue.viewY - queue.dragViewportY
			to := queueDropTarget(entries, center, rowHeight, headHeight)
			if to >= 0 && dropped && from != to {
				callVoid(e, protocol.MethodMoveInQueue, protocol.MoveInQueueParams{From: entries[from].row.Index, To: entries[to].row.Index})
			}
			if !dropped && to >= 0 {
				queue.preview = queuePreviewSections(queue.preview, entries, from, to, snapshot.CurrentIndex)
				entries = queue.preview
			}
		}
		if !item.drag.pressed {
			queue.dragRow = nil
		}
	}
	if len(queue.preview) > 0 {
		at, y := 0, queue.viewY
		for at < len(entries)-1 {
			height := queueEntryHeight(entries[at], rowHeight, headHeight)
			if y < height {
				break
			}
			y -= height
			at++
		}
		queue.scroll.AnchorTo(at, -y)
	}
	paused := snapshot.StopAtEnd || snapshot.RefillPaused
	tail := queueTailKey{size: len(snapshot.Items)}
	if tail.size != 0 {
		tail.videoID = snapshot.Items[tail.size-1].VideoID
	}
	if !snapshot.RefillPaused || tail != queue.clearedTail {
		queue.leftPausedBottom = false
		queue.clearedTail = tail
	}
	if queue.retryMore && tail != queue.requestedTail {
		queue.retryMore = false
	}
	offerPull := snapshot.StopAtEnd || snapshot.RefillPaused && !queue.leftPausedBottom || queue.retryMore
	count := len(entries)
	if paused || allowMore || queue.retryMore || queue.fetchingMore {
		count++
	}
	dims := fadeEdges(gtx, &queue.scroll, func(gtx layout.Context) layout.Dimensions {
		return queue.scroll.Layout(gtx, e.Th, count, func(gtx layout.Context, index int) layout.Dimensions {
			if index == len(entries) {
				if offerPull && !queue.fetchingMore {
					if len(queue.preview) > 0 {
						gtx = gtx.Disabled()
					}
					return queue.layoutResume(gtx, e, queue.retryMore)
				}
				return queue.loadingMore.Layout(gtx, e.Th, queue.fetchingMore, i18n.T("Loading more songs…"))
			}
			entry := entries[index]
			if entry.gap {
				size := image.Pt(gtx.Constraints.Max.X, rowHeight)
				look.FillPart(gtx, e.Th, image.Rectangle{Max: size}, gtx.Dp(queueRowCut), e.Th.Spec().Corner.Row, palette.WithAlpha(e.Th.Accent.Ink, .16))
				return layout.Dimensions{Size: size}
			}
			if len(queue.preview) > 0 {
				gtx = gtx.Disabled()
			}
			if entry.kind == queueSection {
				return queue.layoutSection(gtx, e, entry)
			}
			return queue.layoutRow(gtx, e, entry)
		})
	})
	previousY := queue.viewY
	queue.viewY = queueEntryTop(entries, queue.scroll.Position.First, rowHeight, headHeight) + queue.scroll.Position.Offset
	scrolled := queue.scroll.UserScrolled()
	atBottom := !queue.scroll.Position.BeforeEnd
	enabled := queue.dragRow == nil && !queue.fetchingMore
	elastic := enabled && offerPull && atBottom
	limit := 0
	if atBottom {
		limit = 1
	}
	if elastic {
		limit = 10000
	}
	wheel, delta := queue.bottomWheel(gtx, dims.Size, limit)
	fresh := gtx.Now.Sub(queue.lastScroll) >= queueScrollIdle
	if scrolled || wheel {
		queue.lastScroll = gtx.Now
	}
	if scrolled && queue.viewY < previousY && !atBottom && enabled {
		queue.askedAtBottom = false
		if snapshot.RefillPaused && !queue.leftPausedBottom {
			queue.leftPausedBottom = true
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	// An appended page must not turn momentum from the same gesture into another fetch.
	inputAtEnd := scrolled || delta > 0
	if fresh && inputAtEnd && tail.size > queue.requestedTail.size && enabled {
		queue.askedAtBottom = false
	}
	pulled := queue.updatePull(gtx, elastic, delta)
	method := protocol.MethodExtendQueue
	if paused {
		method = protocol.MethodResumeQueue
	}
	switch {
	case enabled && offerPull && (queue.resume.Clicked(gtx) || pulled):
		queue.fetchMore(gtx, e, method, tail)
	case enabled && !offerPull && atBottom && inputAtEnd && !queue.askedAtBottom && (allowMore || paused):
		queue.fetchMore(gtx, e, method, tail)
	}
	if item := queue.dragRow; item != nil && item.drag.pressed {
		move := op.Offset(image.Pt(0, queue.dragOriginY)).Push(gtx.Ops)
		item.drag.input(gtx, image.Pt(max(0, width-gtx.Dp(48)), rowHeight))
		move.Pop()
		if item.drag.active {
			for _, entry := range queue.entries {
				if entry.kind == queueTrack && entry.key == queue.dragKey {
					drawQueueDragPreview(gtx, e, entry.row.Item, image.Pt(width, rowHeight), item.drag.offset.Add(image.Pt(0, queue.dragOriginY)))
					break
				}
			}
		}
	}
	return dims
}

func (queue *Queue) fetchMore(gtx layout.Context, e *env.Env, method string, tail queueTailKey) {
	if e.Conn == nil || e.Go == nil {
		return
	}
	queue.askedAtBottom, queue.fetchingMore, queue.requestedTail = true, true, tail
	queue.overflow = 0
	queue.stretch.Snap(0)
	gtx.Execute(op.InvalidateCmd{})
	act.Call[int](e, method, protocol.Null{}, func(added int, err error) {
		queue.fetchingMore = false
		queue.retryMore = err != nil
		if e.Toast == nil {
			return
		}
		if err != nil {
			e.Toast(err.Error(), env.ToastError)
		} else if method == protocol.MethodResumeQueue && added == 0 {
			e.Toast(i18n.T("No more songs found"), env.ToastInfo)
		}
	})
}

const queueScrollIdle = 240 * time.Millisecond

// Observe the wheel without stealing normal scrolling. At the end, consume just
// enough to tell direction, or the full downward travel when the footer can pull.
func (queue *Queue) bottomWheel(gtx layout.Context, size image.Point, limit int) (wheel bool, delta float32) {
	filter := pointer.Filter{Target: &queue.resumeScroll, Kinds: pointer.Scroll, ScrollY: pointer.ScrollRange{Max: limit}}
	for {
		raw, ok := gtx.Event(filter)
		if !ok {
			break
		}
		wheel = true
		// One coarse wheel tick must not cross the release threshold.
		delta += min(raw.(pointer.Event).Scroll.Y, float32(gtx.Dp(48)))
	}
	pass := pointer.PassOp{}.Push(gtx.Ops)
	region := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	event.Op(gtx.Ops, &queue.resumeScroll)
	region.Pop()
	pass.Pop()
	return wheel, delta
}

func (queue *Queue) updatePull(gtx layout.Context, active bool, delta float32) bool {
	if !active {
		queue.overflow = 0
		queue.stretch.Snap(0)
		return false
	}
	if queue.overflow > 0 && gtx.Now.Sub(queue.overflowAt) >= queueScrollIdle {
		queue.overflow = 0
		queue.stretch.Set(0)
		gtx.Execute(op.InvalidateCmd{})
	}
	if delta <= 0 {
		return false
	}
	threshold := float32(gtx.Dp(96))
	queue.overflow = min(threshold, queue.overflow+delta)
	queue.overflowAt = gtx.Now
	if !anim.Reduced() {
		queue.stretch = anim.Spring{Omega: 4 / .240, Rest: .25}
		queue.stretch.Snap(float32(gtx.Dp(24)) * queue.overflow / (threshold + queue.overflow))
		gtx.Execute(op.InvalidateCmd{})
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(queueScrollIdle)})
	return queue.overflow >= threshold
}

func (queue *Queue) layoutResume(gtx layout.Context, e *env.Env, retry bool) layout.Dimensions {
	queue.resume.Kind, queue.resume.Label = kit.PlaqueQuiet, i18n.T("Resume queue")
	hint := i18n.T("Scroll down to resume queue")
	if retry {
		queue.resume.Label, hint = i18n.T("Retry"), i18n.T("Scroll down to retry")
	}
	offset := op.Offset(image.Pt(0, -int(queue.stretch.Value(gtx)))).Push(gtx.Ops)
	defer offset.Pop()
	return layout.Inset{Top: e.Th.Sp.S2, Bottom: e.Th.Sp.S2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle, Spacing: layout.SpaceSides}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(16), gtx.Dp(16)))
						return look.Icon.ChevronDown.Layout(gtx, e.Th.R.Fg2)
					}),
					layout.Rigid(layout.Spacer{Width: e.Th.Sp.S1}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return kit.Label{Style: e.Th.T.Caption, Color: e.Th.R.Fg2}.Layout(gtx, e.Th.Theme, hint)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return queue.resume.Layout(gtx, e.Th.Theme) }),
		)
	})
}

// Keep the Now playing heading with its track, even when it crosses the gap.
func queuePreviewSections(out, entries []queueEntry, from, to, current int) []queueEntry {
	earlier := "Earlier"
	if len(entries) > 1 && entries[1].row.Index < current {
		earlier = entries[0].title
	}
	section, head := "", -1
	before := current >= 0
	for i := range entries {
		j := i
		switch {
		case i == to:
			j = from
		case from <= i && i < to:
			j++
		case to < i && i <= from:
			j--
		}
		entry := entries[j]
		if entry.kind == queueSection {
			section = entry.title
			continue
		}
		entry.gap = i == to
		title := section
		switch {
		case entry.row.Index == current:
			title, before = "Now playing", false
		case before:
			title = earlier
		case section == earlier || section == "Now playing":
			title = "Up next"
		}
		if head < 0 || out[head].title != title {
			head = len(out)
			out = append(out, queueEntry{kind: queueSection, title: title})
		} else {
			out[len(out)-1].last = false
		}
		out[head].count++
		entry.last = true
		out = append(out, entry)
	}
	return out
}

func queueEntryHeight(entry queueEntry, rowHeight, headHeight int) int {
	if entry.kind == queueSection {
		return headHeight
	}
	return rowHeight
}

func queueEntryTop(entries []queueEntry, index, rowHeight, headHeight int) int {
	y := 0
	for i := range min(index, len(entries)) {
		// by index: an entry holds a whole track, too big to copy every frame
		if entries[i].kind == queueSection {
			y += headHeight
		} else {
			y += rowHeight
		}
	}
	return y
}

func queueDropTarget(entries []queueEntry, center, rowHeight, headHeight int) int {
	target, distance, y := -1, 0, 0
	for i, entry := range entries {
		h := queueEntryHeight(entry, rowHeight, headHeight)
		if entry.kind == queueTrack {
			d := center - (y + h/2)
			if d < 0 {
				d = -d
			}
			if target < 0 || d < distance {
				target, distance = i, d
			}
		}
		y += h
	}
	return target
}

func (queue *Queue) buildEntries(gtx layout.Context, th *look.Theme, notch time.Duration, groups state.QueueGroups, source string) {
	if queue.items == nil {
		queue.items = make(map[queueEntryKey]*queueRowState)
		queue.seen = make(map[string]int)
	}
	if groups.Revision != 0 && groups.Revision == queue.builtFrom && source == queue.builtSource {
		return
	}
	queue.builtFrom, queue.builtSource = groups.Revision, source
	// A long queue gets a row's state when the row is first drawn: nobody sees
	// the other fifty thousand arrive.
	long := len(groups.Earlier)+len(groups.UpNextManual)+len(groups.NextIn)+len(groups.Recommended) > longQueue
	clear(queue.seen)
	queue.entries = queue.entries[:0]
	queue.build++
	appendGroup := func(title string, rows []state.QueueRow) {
		if len(rows) == 0 {
			return
		}
		queue.entries = append(queue.entries, queueEntry{kind: queueSection, title: title, count: len(rows)})
		for at, row := range rows {
			videoID := row.Item.VideoID
			occurrence := queue.seen[videoID]
			queue.seen[videoID] = occurrence + 1
			key := queueEntryKey{videoID: videoID, occurrence: occurrence}
			item := queue.items[key]
			if item == nil && !long {
				item = new(queueRowState)
				item.arrival.Duration = notch
				item.arrival.Ease = th.EaseOpen
				if queue.initialized {
					item.arrival.Set(gtx, 0)
					item.arrival.Set(gtx, 1)
					item.arrivalSet = true
				} else {
					item.arrival.Set(gtx, 1)
				}
				queue.items[key] = item
			}
			if item != nil {
				item.lastSeen = queue.build
			}
			queue.entries = append(queue.entries, queueEntry{
				kind: queueTrack, row: row, key: key, ordinal: row.Index + 1, last: at == len(rows)-1,
			})
		}
	}
	earlierTitle := "Earlier"
	if source != "" {
		earlierTitle = i18n.Tf("Earlier in %s", source)
	}
	nextTitle := "Next"
	if source != "" {
		nextTitle = i18n.Tf("Next in %s", source)
	}
	appendGroup(earlierTitle, groups.Earlier)
	if groups.NowPlaying != nil {
		appendGroup("Now playing", []state.QueueRow{*groups.NowPlaying})
	}
	appendGroup("Up next", groups.UpNextManual)
	appendGroup(nextTitle, groups.NextIn)
	appendGroup("Recommended", groups.Recommended)
	for key, item := range queue.items {
		if item.lastSeen != queue.build && !item.removing {
			delete(queue.items, key)
		}
	}
	queue.initialized = true
}

// anchorToPlaying puts the playing row at the top of the viewport when the
// collection or playhead changes, unless the user has scrolled the history.
func (queue *Queue) anchorToPlaying(snapshot model.QueueSnapshot) {
	source := ""
	if snapshot.SourceName != nil {
		source = *snapshot.SourceName
	}
	key := fmt.Sprintf("%s|%d|%d", source, len(snapshot.Items), snapshot.CurrentIndex)
	userScrolled := queue.scroll.UserScrolled()
	if key == queue.lastQueueKey {
		return
	}
	queue.lastQueueKey = key
	if userScrolled {
		return
	}
	for index, entry := range queue.entries {
		if entry.kind == queueTrack && entry.row.Index == snapshot.CurrentIndex {
			queue.scroll.AnchorTo(index, 0)
			return
		}
	}
}

func (queue *Queue) layoutSection(gtx layout.Context, e *env.Env, entry queueEntry) layout.Dimensions {
	var trailing layout.Widget
	lead, count := "", entry.count
	switch entry.title {
	case "Now playing":
		count = -1
		if name := e.Store.Snapshot().Queue.SourceName; name != nil && strings.TrimSpace(*name) != "" {
			lead = i18n.Tf("From %s", i18n.Name(strings.TrimSpace(*name)))
		}
		trailing = func(gtx layout.Context) layout.Dimensions {
			queue.more.Kind = kit.PlaqueQuiet
			queue.more.Description = i18n.T("Queue actions")
			queue.more.Small = true
			dims := queue.moreGlyph.Layout(gtx, e.Th, &queue.more, look.Icon.More)
			if queue.more.Clicked(gtx) && e.Overlays != nil {
				anchor := e.Overlays.AnchorOf(&queue.more.Clickable, dims.Size)
				e.Overlays.Open(&queue.menuTag, anchor, look.Placement{Menu: true, Prefer: look.Below, Align: look.End, Width: 240}, func(gtx layout.Context) layout.Dimensions {
					return queue.layoutMenu(gtx, e)
				})
			}
			return dims
		}
	case "Up next":
		trailing = func(gtx layout.Context) layout.Dimensions {
			queue.clear.Kind = kit.PlaqueQuiet
			queue.clear.Label = i18n.T("Clear")
			queue.clear.Small = true
			dims := queue.clear.Layout(gtx, e.Th.Theme)
			if queue.clear.Clicked(gtx) {
				callVoid(e, protocol.MethodClearQueued, protocol.Null{})
			}
			return dims
		}
	}
	mark := ""
	if count >= 0 {
		mark = look.Count(e.Th, count)
	}
	return ruledHead(gtx, e.Th, i18n.Word(entry.title), lead, mark, groupHeadTall, trailing)
}

func (queue *Queue) layoutMenu(gtx layout.Context, e *env.Env) layout.Dimensions {
	snapshot := e.Store.Snapshot()
	stopLabel := i18n.T("Stop after this track")
	if snapshot.Playback.StopAfterCurrent {
		stopLabel = i18n.T("Keep playing after this track")
	}
	items := []kit.MenuItem{
		{Icon: look.Icon.Pause, Label: stopLabel},
		{Icon: look.Icon.PlaylistAdd, Label: i18n.T("Save queue as playlist")},
		{Icon: look.Icon.Remove, Label: i18n.T("Clear"), Danger: true},
	}
	dims := queue.menu.Layout(gtx, e.Th.Theme, items)
	if index, clicked := queue.menu.Clicked(gtx); clicked {
		if e.Overlays != nil {
			e.Overlays.Close(&queue.menuTag)
		}
		switch index {
		case 0:
			callVoid(e, protocol.MethodSetStopAfterCurrent, protocol.SetStopAfterCurrentParams{Enabled: !snapshot.Playback.StopAfterCurrent})
		case 1:
			queue.saveAsPlaylist(e, snapshot)
		case 2:
			callVoid(e, protocol.MethodClearQueued, protocol.Null{})
		}
	}
	return dims
}

func (queue *Queue) layoutRow(gtx layout.Context, e *env.Env, entry queueEntry) layout.Dimensions {
	item := queue.items[entry.key]
	if item == nil {
		item = &queueRowState{lastSeen: queue.build}
		item.arrival.Duration, item.arrival.Ease = e.Th.Motion.Notch, e.Th.EaseOpen
		item.arrival.Set(gtx, 1)
		queue.items[entry.key] = item
	}
	row := entry.row
	snapshot := e.Store.Snapshot()
	queueSnapshot := snapshot.Queue
	playing := row.Index == queueSnapshot.CurrentIndex
	if item.context.Pressed(gtx) && e.Menu != nil {
		track := row.Item
		e.Menu(env.MenuTarget{Track: &track, Context: "queue", QueueIndex: row.Index})
	}
	// a segmented style keeps the gap between rows inside the slot, so the plane stays 56
	gap := e.Th.RowGap(gtx)
	rowHeight := gtx.Dp(queueRowTall) + gap
	if item.removing {
		progress := item.removal.Value(gtx)
		rowHeight = int(float32(rowHeight) * progress)
		if rowHeight <= 0 {
			return layout.Dimensions{}
		}
	}
	width := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(width, rowHeight))
	bounds := image.Rect(0, 0, width, rowHeight)
	if !item.removing && queue.dragRow == nil {
		item.drag.update(gtx)
		if item.drag.pressed {
			origin := slices.IndexFunc(queue.entries, func(candidate queueEntry) bool { return candidate.kind == queueTrack && candidate.key == entry.key })
			queue.dragRow, queue.dragKey = item, entry.key
			queue.dragViewportY = queue.viewY
			queue.dragOriginY = queueEntryTop(queue.entries, origin, rowHeight, gtx.Dp(groupHeadTall)) - queue.viewY
			queue.scrollAt = time.Time{}
		}
	}
	rowClip := clip.Rect(bounds).Push(gtx.Ops)

	// where you are, then the hover and press washes over it; a segmented style marks the
	// playing row on its own plane
	cut := gtx.Dp(queueRowCut)
	segmented := e.Th.Segmented()
	if playing && !segmented {
		item.selected.Layout(gtx, e.Th, bounds, 0, cut)
	} else {
		item.selected.Layout(gtx, e.Th, image.Rectangle{}, 0, cut)
	}
	hover, _ := item.wash.Update(gtx, e.Th, item.click.Hovered() || item.drag.active, item.click.Pressed() || item.drag.active)
	item.wash.PaintRow(gtx, e.Th, &item.click, bounds, cut, entry.ordinal == 1, entry.last, playing)

	// the vein rule under the row, from the art to the end, still while the
	// row leans
	if !entry.last && !item.removing && e.Th.Engraved() {
		hair := max(1, gtx.Dp(unit.Dp(tokens.SizeHairline)))
		start := gtx.Dp(8 + queueLead + 8)
		paint.FillShape(gtx.Ops, e.Th.R.Line(), clip.Rect(image.Rect(start, rowHeight-hair, width-gtx.Dp(8), rowHeight)).Op())
	}

	alpha := float32(1)
	if item.drag.active {
		alpha = .45
	}
	opacity := look.PushOpacity(gtx.Ops, alpha)
	lean := item.wash.Lean(gtx)
	leanOffset := op.Offset(image.Pt(lean, 0)).Push(gtx.Ops)
	dims := item.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		defer op.Offset(image.Pt(0, gap/2)).Push(gtx.Ops).Pop()
		return layout.Inset{Top: 8, Right: 8, Bottom: 8, Left: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			item.children[0] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return queue.layoutLead(gtx, e, item, entry, playing, snapshot.Playback.Paused, hover)
			})
			item.children[1] = layout.Rigid(layout.Spacer{Width: 8}.Layout)
			item.children[2] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(gtx.Dp(40), gtx.Dp(40))
				return look.Art(gtx, e.Th, e.Art, optionalString(row.Item.Thumbnail), size, look.Shape{Cut: 3})
			})
			item.children[3] = layout.Rigid(layout.Spacer{Width: 13}.Layout)
			item.children[4] = layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				titleInk, artistInk := e.Th.R.Fg, e.Th.R.Fg2
				switch {
				case playing:
					// keep the select wash's ink
				case row.Item.Autoplay:
					titleInk = e.Th.R.Fg2
				case !row.Played:
					// earlier in the collection, never played
					titleInk = e.Th.R.Fg3
				}
				if playing && segmented {
					titleInk, artistInk = e.Th.RowOnInk(), e.Th.RowOnInk()
				}
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Start}.Layout(gtx,
					layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Row, titleInk, queueTrackTitle(row.Item))),
					layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Caption, artistInk, strings.TrimSpace(row.Item.Artists))),
				)
			})
			item.children[5] = layout.Rigid(layout.Spacer{Width: 8}.Layout)
			item.children[6] = layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				past := row.Index <= queueSnapshot.CurrentIndex
				if !playing && !past && hover > .05 {
					item.remove.Kind = kit.PlaqueQuiet
					item.remove.Description = i18n.T("Remove from queue")
					item.remove.Small = true
					dims := item.removeGlyph.Layout(gtx, e.Th, &item.remove, look.Icon.Remove)
					if item.remove.Clicked(gtx) && !item.removing {
						queue.doom(gtx, e, item)
					}
					return dims
				}
				return kit.Text(e.Th.Theme, e.Th.Num(), e.Th.R.Fg3, optionalString(row.Item.Duration))(gtx)
			})
			// clear the row's minimum height so the length centres on the cover
			gtx.Constraints.Min.Y = 0
			dims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, item.children[:]...)
			// these closures hold the whole snapshot, queue and all
			clear(item.children[:])
			return dims
		})
	})
	leanOffset.Pop()
	opacity.Pop()
	rowClip.Pop()
	if item.click.Clicked(gtx) && !item.drag.active {
		callVoid(e, protocol.MethodPlayIndex, protocol.IndexParams{Index: row.Index})
	}
	if !item.removing && queue.dragRow != item {
		// Keep the remove action out of the drag area.
		item.drag.input(gtx, image.Pt(max(0, width-gtx.Dp(48)), rowHeight))
	}
	item.context.Layout(gtx, bounds.Size())
	if item.arrivalSet {
		arrival := item.arrival.Value(gtx)
		if arrival < 1 && e.Th.Engraved() {
			kit.Notch(gtx.Ops, image.Point{}, gtx.Dp(e.Th.Cut.Notch), palette.WithAlpha(e.Th.Accent.Ink, 1-arrival))
		}
	}
	dims.Size = bounds.Size()
	return dims
}

// layoutLead draws the row's leading column: the playing glyph in the
// accent on the row that plays, else the row's numeral in the smallest
// mono, fading into the reorder grip as the row is hovered.
func (queue *Queue) layoutLead(gtx layout.Context, e *env.Env, item *queueRowState, entry queueEntry, playing, paused bool, hover float32) layout.Dimensions {
	size := image.Pt(gtx.Dp(queueLead), gtx.Dp(40))
	gtx.Constraints = layout.Exact(size)
	if playing && hover <= .05 {
		ink := e.Th.Accent.Ink
		if paused {
			ink = e.Th.R.Fg3
		}
		side := gtx.Dp(16)
		offset := op.Offset(image.Pt((size.X-side)/2, (size.Y-side)/2)).Push(gtx.Ops)
		look.DrawGlyph(gtx, e.Th, look.Icon.Play, ink, side, 0, 1)
		offset.Pop()
		return layout.Dimensions{Size: size}
	}
	// Every row exposes the same drag affordance.
	grip := hover
	if item.drag.active {
		grip = 1
	}
	if grip < 1 {
		alpha := look.PushOpacity(gtx.Ops, 1-grip)
		numeral := gtx
		numeral.Constraints.Min = image.Point{}
		record := op.Record(gtx.Ops)
		dims := look.Caps(numeral, e.Th, e.Th.NumSm(), e.Th.R.Fg3, 0, look.Count(e.Th, entry.ordinal))
		call := record.Stop()
		offset := op.Offset(image.Pt((size.X-dims.Size.X)/2, (size.Y-dims.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		offset.Pop()
		alpha.Pop()
	}
	if grip > .05 {
		ink := palette.WithAlpha(e.Th.R.Fg2, grip)
		if item.drag.active {
			ink = e.Th.R.Fg
		}
		side := gtx.Dp(18)
		defer op.Offset(image.Pt((size.X-side)/2, (size.Y-side)/2)).Push(gtx.Ops).Pop()
		look.DrawGlyph(gtx, e.Th, look.Icon.Drag, ink, side, 0, 1)
	}
	return layout.Dimensions{Size: size}
}

func queueTrackTitle(track model.Track) string {
	title := strings.TrimSpace(track.Title)
	if title == "" {
		return i18n.T("Untitled track")
	}
	return title
}

func (area *queueContextArea) Pressed(gtx layout.Context) bool {
	pressed := false
	for {
		raw, ok := gtx.Event(pointer.Filter{Target: &area.tag, Kinds: pointer.Press})
		if !ok {
			break
		}
		pointerEvent, ok := raw.(pointer.Event)
		if ok && pointerEvent.Buttons&pointer.ButtonSecondary != 0 {
			pressed = true
		}
	}
	return pressed
}

func (area *queueContextArea) Layout(gtx layout.Context, size image.Point) {
	pass := pointer.PassOp{}.Push(gtx.Ops)
	region := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	event.Op(gtx.Ops, &area.tag)
	region.Pop()
	pass.Pop()
}

// update leaves a click alone until the pointer has moved far enough to drag.
func (drag *queueDrag) update(gtx layout.Context) bool {
	dropped := false
	for {
		raw, ok := gtx.Event(pointer.Filter{Target: &drag.tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			return dropped
		}
		e := raw.(pointer.Event)
		switch e.Kind {
		case pointer.Press:
			if e.Source != pointer.Mouse || e.Buttons&pointer.ButtonPrimary == 0 {
				continue
			}
			drag.pressed, drag.pointerID, drag.start = true, e.PointerID, e.Position
			drag.offset = image.Point{}
		case pointer.Drag, pointer.Release:
			if !drag.pressed || e.PointerID != drag.pointerID {
				continue
			}
			delta := e.Position.Sub(drag.start)
			drag.offset = image.Pt(int(math.Round(float64(delta.X))), int(math.Round(float64(delta.Y))))
			if e.Kind == pointer.Drag && !drag.active && max(math.Abs(float64(delta.X)), math.Abs(float64(delta.Y))) >= float64(gtx.Dp(4)) {
				drag.active = true
				gtx.Execute(pointer.GrabCmd{Tag: &drag.tag, ID: e.PointerID})
			}
			if e.Kind == pointer.Release {
				dropped = drag.active
				drag.pressed, drag.active = false, false
			}
		case pointer.Cancel:
			drag.pressed, drag.active = false, false
		}
	}
}

func (drag *queueDrag) input(gtx layout.Context, size image.Point) {
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &drag.tag)
	if drag.active {
		pointer.CursorGrabbing.Add(gtx.Ops)
	} else {
		pointer.CursorGrab.Add(gtx.Ops)
	}
}

// The preview contains only drawing ops and stays above the scroller and pane clips.
func drawQueueDragPreview(gtx layout.Context, e *env.Env, track model.Track, size, offset image.Point) {
	record := op.Record(gtx.Ops)
	move := op.Offset(offset).Push(gtx.Ops)
	opacity := look.PushOpacity(gtx.Ops, .94)
	look.FillPart(gtx, e.Th, image.Rectangle{Max: size}, gtx.Dp(queueRowCut), e.Th.Spec().Corner.Row, e.Th.Planes().Pane)
	gtx = gtx.Disabled()
	gtx.Constraints = layout.Exact(size)
	layout.Inset{Left: 8 + queueLead + 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return look.Art(gtx, e.Th, e.Art, optionalString(track.Thumbnail), image.Pt(gtx.Dp(40), gtx.Dp(40)), look.Shape{Cut: 3})
			}),
			layout.Rigid(layout.Spacer{Width: 13}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Row, e.Th.R.Fg, queueTrackTitle(track))), layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Caption, e.Th.R.Fg2, track.Artists)))
			}))
	})
	opacity.Pop()
	move.Pop()
	op.Defer(gtx.Ops, record.Stop())
}

func (queue *Queue) saveAsPlaylist(e *env.Env, snapshot state.State) {
	if len(snapshot.Queue.Items) == 0 {
		return
	}
	title := "Queue"
	if snapshot.Queue.SourceName != nil && strings.TrimSpace(*snapshot.Queue.SourceName) != "" {
		title = strings.TrimSpace(*snapshot.Queue.SourceName)
	}
	act.Call[protocol.PlaylistIDResult](e, protocol.MethodCreatePlaylist, protocol.CreatePlaylistParams{Title: title}, func(id protocol.PlaylistIDResult, err error) {
		if err != nil {
			if e.Toast != nil {
				e.Toast(err.Error(), env.ToastError)
			}
			return
		}
		act.AddAllToPlaylist(e, string(id), snapshot.Queue.Items)
	})
}
