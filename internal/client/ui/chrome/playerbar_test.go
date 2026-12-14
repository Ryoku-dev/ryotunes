package chrome

import (
	"image"
	"strconv"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

func barFitMetrics() playerBarFitMetrics {
	return playerBarFitMetrics{
		Plaque: 32, SmallGap: 4, MajorGap: 13, MajorGapMax: 26, CompactGap: 8,
		ScrubberMax: 96, MinScrubber: 72, MinLead: 48, TransportMin: 220,
		SideMin: 240, CentreMax: 720,
	}
}

func TestFitPlayerBar(t *testing.T) {
	metrics := barFitMetrics()
	tests := []struct {
		name             string
		interior         int
		wantSide         int
		wantCentre       int
		wantScrubber     int
		wantGap          int
		wantShowNow      bool
		wantTrailingSize int
	}{
		// 30 % a side leaves a 520 dp centre; the scrubber caps at 96 and
		// MinLead keeps air before the right cluster.
		{name: "room to spare", interior: 1300, wantSide: 390, wantCentre: 520, wantScrubber: 96, wantGap: 13, wantShowNow: true, wantTrailingSize: 339},
		// the cluster no longer fits: "now playing" goes, then the gaps tighten
		{name: "drop now playing", interior: 900, wantSide: 270, wantCentre: 360, wantScrubber: 72, wantGap: 8, wantShowNow: false, wantTrailingSize: 264},
		// tighter still: the last rung borrows from the centre, which keeps it
		// on the bar's centre because both sides grow together
		{name: "grow both side zones last", interior: 800, wantSide: 264, wantCentre: 272, wantScrubber: 72, wantGap: 8, wantShowNow: false, wantTrailingSize: 264},
		// a wide bar spreads some of its spare room into the groups
		{name: "spread the gaps", interior: 2518, wantSide: 899, wantCentre: 720, wantScrubber: 96, wantGap: 26, wantShowNow: true, wantTrailingSize: 378},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := fitPlayerBar(test.interior, metrics)
			if got.Side != test.wantSide || got.Centre != test.wantCentre || got.Scrubber != test.wantScrubber || got.Gap != test.wantGap || got.ShowNow != test.wantShowNow || got.TotalWidth != test.wantTrailingSize {
				t.Fatalf("fitPlayerBar(%d) = %+v", test.interior, got)
			}
			if 2*got.Side+got.Centre != test.interior || got.Slack != 0 {
				t.Fatalf("fitPlayerBar(%d) leaves the bar unfilled: %+v", test.interior, got)
			}
		})
	}
}

// TestPlayerBarFillsWidth is the invariant the footer was breaking: at every
// window width the three zones add up to the interior between the bar's
// insets, so nothing is stranded at the right end and the transport stays on
// the bar's centre.
func TestPlayerBarFillsWidth(t *testing.T) {
	metrics := barFitMetrics()
	for _, width := range []int{720, 860, 1024, 1280, 1440, 1600, 1920, 2560} {
		t.Run(strconv.Itoa(width)+" dp", func(t *testing.T) {
			interior := width - 42
			got := fitPlayerBar(interior, metrics)
			if 2*got.Side+got.Centre != interior {
				t.Fatalf("%d dp: zones %d+%d+%d leave %d of %d", width, got.Side, got.Centre, got.Side, interior-2*got.Side-got.Centre, interior)
			}
			if got.Slack != 0 {
				t.Fatalf("%d dp: %d dp slack", width, got.Slack)
			}
			if got.Scrubber < metrics.MinScrubber || got.Scrubber > metrics.ScrubberMax {
				t.Fatalf("%d dp: scrubber %d outside [%d, %d]", width, got.Scrubber, metrics.MinScrubber, metrics.ScrubberMax)
			}
			if width >= 860 && got.TotalWidth > got.Side {
				t.Fatalf("%d dp: cluster %d wider than its zone %d", width, got.TotalWidth, got.Side)
			}
			if width == 1600 {
				// the window the screenshots were taken in: a short scrubber and
				// at least MinLead of air before the right cluster
				if got.Scrubber != 96 || got.Side != 467 || got.Centre != 624 || got.Gap != 26 {
					t.Fatalf("1600 dp fit = %+v", got)
				}
				if spare := got.Side - got.TotalWidth; spare < metrics.MinLead {
					t.Fatalf("1600 dp spare %d < MinLead %d: %+v", spare, metrics.MinLead, got)
				}
			}
		})
	}
}

func TestFitPlayerBarAt110Percent(t *testing.T) {
	metrics := playerBarFitMetrics{
		Plaque: 35, SmallGap: 4, MajorGap: 14, MajorGapMax: 29, CompactGap: 9,
		ScrubberMax: 106, MinScrubber: 79, MinLead: 53, TransportMin: 242,
		SideMin: 264, CentreMax: 792,
	}
	got := fitPlayerBar(1234, metrics)
	if !got.ShowNow || got.Scrubber < metrics.MinScrubber || got.Scrubber > metrics.ScrubberMax || got.TotalWidth > got.Side {
		t.Fatalf("110%% fit = %+v", got)
	}
	if 2*got.Side+got.Centre != 1234 || got.Slack != 0 {
		t.Fatalf("110%% fit leaves the bar unfilled: %+v", got)
	}
}

// playerBarTestNav records what a press on the bar asked for.
type playerBarTestNav struct {
	topBarTestNav
	sound    image.Rectangle
	opened   bool
	nowPanel env.Panel
	nowOpen  bool
}

func (nav *playerBarTestNav) OpenSound(anchor image.Rectangle) {
	nav.sound = anchor
	nav.opened = true
}

func (nav *playerBarTestNav) OpenNowPlaying(panel env.Panel) {
	nav.nowPanel = panel
	nav.nowOpen = true
}

func (nav *playerBarTestNav) NowPlaying() bool { return nav.nowOpen }

// barRig lays a player bar out at 1600 dp with a real router, a playing track
// long enough to scroll, and a nav that records what presses asked for.
type barRig struct {
	*playerHarness
	e   *env.Env
	nav *playerBarTestNav
	bar *PlayerBar
}

func newBarRig(t *testing.T) *barRig {
	t.Helper()
	h := newPlayerHarness(t)
	now := &model.PlaybackTrack{
		VideoID: "YgKDE5eYNqc",
		Title:   "Sleep Token- RAIN (MAPHRA Vocal Cover Visualizer)",
		Artists: "Sleep Token",
	}
	store := state.New(protocol.Snapshot{
		Provider: model.ProviderYouTube,
		Playback: model.PlaybackSnapshot{Now: now, Paused: true},
		Queue: model.QueueSnapshot{Items: []model.Track{{
			VideoID: now.VideoID, Title: now.Title, Artists: now.Artists, AlbumID: albumID("album-1"),
		}}},
	})
	nav := &playerBarTestNav{topBarTestNav: topBarTestNav{current: env.Route{Kind: env.RouteHome}}}
	e := &env.Env{Th: h.theme, Overlays: new(look.Overlays), Store: store, Nav: nav}
	return &barRig{playerHarness: h, e: e, nav: nav, bar: new(PlayerBar)}
}

func albumID(value string) *string { return &value }

func (rig *barRig) draw(gtx layout.Context) {
	gtx.Constraints = layout.Exact(image.Pt(1600, 88))
	rig.bar.Layout(gtx, rig.e)
}

func (rig *barRig) move(point f32.Point) {
	rig.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 1, Position: point})
	rig.advance(time.Millisecond)
	rig.frame(rig.draw)
}

func (rig *barRig) press(point f32.Point) {
	rig.router.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 1, Buttons: pointer.ButtonPrimary, Position: point},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 1, Position: point},
	)
	rig.advance(time.Millisecond)
	rig.frame(rig.draw)
}

// TestPlayerBarRightZoneEndsAtItsInset presses the bar's last plaque. Only a
// cluster standing against the right inset can be hit there: with the old
// layout the cluster packed left and this press landed on empty pane, 210 dp
// from the plaque it was aiming at.
func TestPlayerBarRightZoneEndsAtItsInset(t *testing.T) {
	rig := newBarRig(t)
	rig.frame(rig.draw)
	rig.press(f32.Pt(1600-21-16, 44))
	if !rig.nav.opened {
		t.Fatal("a press 16 dp inside the right inset missed the last plaque")
	}
}

// TestPlayerBarPresses holds the two halves of the bar's press apart: the
// pane opens the queue, every control inside it keeps its own press. Each case
// first checks where the pointer landed (the bar's own pane or a control
// drawn over it), so a moved control fails the test instead of passing it by
// accident.
func TestPlayerBarPresses(t *testing.T) {
	rig := newBarRig(t)
	rig.frame(rig.draw)
	points := []struct {
		name string
		at   f32.Point
		pane bool
	}{
		{"above the transport", f32.Pt(800, 3), true},
		{"left of the transport", f32.Pt(520, 44), true},
		{"the cluster's air", f32.Pt(1124, 44), true},
		{"the title", f32.Pt(120, 30), false},
		{"the like plaque", f32.Pt(436, 44), false},
		{"the volume scrubber", f32.Pt(1500, 44), false},
		{"the seek scrubber", f32.Pt(800, 70), false},
	}
	for _, point := range points {
		t.Run(point.name, func(t *testing.T) {
			rig.move(point.at)
			if got := rig.bar.barArea.Hovered(); got != point.pane {
				t.Fatalf("the pointer is over the bar's pane = %v, want %v", got, point.pane)
			}
			rig.nav.nowOpen, rig.nav.nowPanel = false, ""
			rig.press(point.at)
			if rig.nav.nowOpen != point.pane {
				t.Fatalf("the press opened now playing = %v, want %v", rig.nav.nowOpen, point.pane)
			}
			if point.pane && rig.nav.nowPanel != env.PanelQueue {
				t.Fatalf("opened panel = %q, want the queue", rig.nav.nowPanel)
			}
		})
	}
}

func TestFitMiniScrubber(t *testing.T) {
	tests := []struct {
		name      string
		available int
		want      int
	}{
		{name: "preferred fits", available: 334, want: 100},
		{name: "use remaining width", available: 190, want: 68},
		{name: "fit available width", available: 170, want: 48},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := fitMiniScrubber(test.available, 32, 13, 100, 72, true, true); got != test.want {
				t.Fatalf("fitMiniScrubber(%d) = %d, want %d", test.available, got, test.want)
			}
		})
	}
}

func TestFitMiniStageAcrossZoom(t *testing.T) {
	tests := []struct {
		name             string
		remaining, width int
		minimum, maximum int
		wantSide         int
		wantVisible      bool
	}{
		{name: "100 percent", remaining: 185, width: 334, minimum: 96, maximum: 200, wantSide: 185, wantVisible: true},
		{name: "110 percent", remaining: 161, width: 331, minimum: 106, maximum: 220, wantSide: 161, wantVisible: true},
		{name: "125 percent", remaining: 126, width: 328, minimum: 120, maximum: 250, wantSide: 126, wantVisible: true},
		{name: "small window hides stage", remaining: 6, width: 248, minimum: 120, maximum: 250, wantSide: 0, wantVisible: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			side, visible := fitMiniStage(test.remaining, test.width, test.minimum, test.maximum)
			if side != test.wantSide || visible != test.wantVisible {
				t.Fatalf("fitMiniStage() = (%d, %t), want (%d, %t)", side, visible, test.wantSide, test.wantVisible)
			}
		})
	}
}

func TestMiniLayoutSelection(t *testing.T) {
	tests := []struct {
		name          string
		width, height int
		wantLandscape bool
	}{
		{name: "default landscape", width: 520, height: 176, wantLandscape: true},
		{name: "exact landscape boundary", width: 560, height: 400, wantLandscape: true},
		{name: "below landscape boundary", width: 559, height: 400, wantLandscape: false},
		{name: "short portrait falls back to landscape", width: 300, height: 230, wantLandscape: true},
		{name: "portrait", width: 360, height: 420, wantLandscape: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := miniUsesLandscape(test.width, test.height, 251); got != test.wantLandscape {
				t.Fatalf("miniUsesLandscape(%d, %d) = %t, want %t", test.width, test.height, got, test.wantLandscape)
			}
		})
	}
}

func TestMiniFitAcrossZoom(t *testing.T) {
	for _, zoom := range []int{80, 100, 110, 125, 140} {
		t.Run(strconv.Itoa(zoom)+" percent", func(t *testing.T) {
			dp := func(value int) int { return (value*zoom + 50) / 100 }
			landscape := fitMini(
				dp(520), dp(176), dp(251), dp(13), dp(54),
				dp(120), dp(112), dp(32), dp(4),
				dp(360), dp(72),
			)
			if !landscape.Landscape || landscape.ArtSide != dp(176) || landscape.ColumnWidth != dp(344) {
				t.Fatalf("landscape fit at %d%% = %+v", zoom, landscape)
			}
			if !landscape.ShowLike || !landscape.ShowLyrics || !landscape.ShowVolume || landscape.VolumeScrubber != 0 {
				t.Fatalf("landscape controls at %d%% = %+v", zoom, landscape)
			}

			portrait := fitMini(
				dp(360), dp(420), dp(251), dp(13), dp(54),
				dp(120), dp(112), dp(32), dp(4),
				dp(360), dp(72),
			)
			if portrait.Landscape || portrait.ArtSide != 0 || portrait.ColumnWidth != 0 {
				t.Fatalf("portrait fit at %d%% = %+v", zoom, portrait)
			}
		})
	}
}

func TestMiniVolumeScrubberOnlyWhenItFits(t *testing.T) {
	without := fitMini(559, 200, 251, 13, 54, 120, 112, 32, 4, 360, 72)
	if without.VolumeScrubber != 0 {
		t.Fatalf("359 dp column showed a volume scrubber: %+v", without)
	}
	with := fitMini(560, 200, 251, 13, 54, 120, 112, 32, 4, 360, 72)
	if with.VolumeScrubber != 72 {
		t.Fatalf("360 dp column volume scrubber = %d, want 72: %+v", with.VolumeScrubber, with)
	}
	narrow := fitMini(300, 160, 251, 13, 54, 120, 112, 32, 4, 360, 72)
	if !narrow.CompactTransport || narrow.ShowLike || narrow.ShowLyrics || narrow.ShowVolume {
		t.Fatalf("minimum-width landscape did not shed controls cleanly: %+v", narrow)
	}
}

func TestMiniForcedLandscapeFit(t *testing.T) {
	fit := fitMini(300, 230, 251, 13, 54, 120, 112, 32, 4, 360, 72)
	if !fit.Landscape || fit.ColumnWidth != 70 || fit.ColumnInset != 8 || fit.InnerWidth != 54 {
		t.Fatalf("300x230 forced landscape geometry = %+v", fit)
	}
	if fit.ShowSeek || fit.ShowTransport || fit.ShowLike || fit.ShowLyrics || !fit.ShowVolume {
		t.Fatalf("300x230 forced landscape controls do not fit: %+v", fit)
	}
}

func TestMiniLandscapeHeadingKeyCachesSteadyState(t *testing.T) {
	var mini Mini
	if got := mini.landscapeHeadingKey("demo-track", false, 0); got != "track:demo-track" {
		t.Fatalf("track key = %q", got)
	}
	if allocations := testing.AllocsPerRun(100, func() {
		_ = mini.landscapeHeadingKey("demo-track", false, 0)
	}); allocations != 0 {
		t.Fatalf("steady track key allocated %.1f times", allocations)
	}
	if got := mini.landscapeHeadingKey("demo-track", true, 7); got != "lyrics:7:demo-track" {
		t.Fatalf("lyrics key = %q", got)
	}
	if allocations := testing.AllocsPerRun(100, func() {
		_ = mini.landscapeHeadingKey("demo-track", true, 7)
	}); allocations != 0 {
		t.Fatalf("steady lyrics key allocated %.1f times", allocations)
	}
}

func TestLyricsFollowPlanAndManualPause(t *testing.T) {
	plan := planLyricsFollow(9, 0, 122, false, false)
	if !plan.anchor || plan.anchorIndex != 10 || plan.anchorOffset != 122 || plan.springDelta != 0 {
		t.Fatalf("distant jump plan = %+v", plan)
	}
	plan = planLyricsFollow(10, 244, 122, true, false)
	if plan.anchor || plan.springDelta != 122 {
		t.Fatalf("visible line plan = %+v", plan)
	}

	now := time.Unix(100, 0)
	var deadline time.Time
	deadline = lyricManualDeadline(now, deadline, false)
	if !deadline.IsZero() {
		t.Fatalf("programmatic follow started manual pause at %v", deadline)
	}
	deadline = lyricManualDeadline(now, deadline, true)
	if want := now.Add(lyricsManualHold); !deadline.Equal(want) {
		t.Fatalf("real input deadline = %v, want %v", deadline, want)
	}
}
