package widgets

import (
	"context"
	"image"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/share"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

// A card's lyric keeps the lyric's own times, in seconds, so the words
// light as the video's sound sings them.
func TestCardLinesKeepTheLyricTimes(t *testing.T) {
	ms := func(v uint64) *uint64 { return &v }
	document := &model.Lyrics{Synced: true, Lines: []model.LyricsLine{
		{TimeMS: ms(1000), Text: "♪"},
		{TimeMS: ms(77511), EndTimeMS: ms(80762), Text: " Be humble ", Words: []model.LyricsWord{{Text: "Be", StartMS: 77511, EndMS: 77795}}},
		{TimeMS: ms(81000), Text: ""},
		{TimeMS: ms(82000), Text: "Sit down"},
	}}
	lines := cardLines(document, 60)
	if len(lines) != 2 || lines[0].Text != "Be humble" || lines[0].Start != 77.511 || lines[0].End != 80.762 || lines[1].Start != 82 {
		t.Fatalf("lines %+v", lines)
	}
	if len(lines[0].Words) != 1 || lines[0].Words[0].End != .795+77 {
		t.Fatalf("words %+v", lines[0].Words)
	}
	plain := cardLines(&model.Lyrics{Lines: []model.LyricsLine{{Text: "one"}, {Text: "two"}}}, 30)
	if plain[0].Start != 30.5 || plain[1].Start != 34.5 {
		t.Fatalf("untimed lines start at %.1f and %.1f", plain[0].Start, plain[1].Start)
	}
}

func TestParseClock(t *testing.T) {
	for in, want := range map[string]float64{"3:57": 237, "1:02:03": 3723, "x": 0, " 0:09 ": 9} {
		if got := parseClock(in); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

// A featured artist moves from the title to the artists, so the card's
// title is the song's own name.
func TestSplitFeature(t *testing.T) {
	for _, c := range [][4]string{
		{"Money Trees (feat. Jay Rock)", "Kendrick Lamar", "Money Trees", "Kendrick Lamar, Jay Rock"},
		{"Get Lucky (feat. Pharrell Williams and Nile Rodgers)", "Daft Punk, Pharrell Williams, Nile Rodgers", "Get Lucky", "Daft Punk, Pharrell Williams, Nile Rodgers"},
		{"Song [ft. Someone]", "A, Someone", "Song", "A, Someone"},
		{"HUMBLE.", "Kendrick Lamar", "HUMBLE.", "Kendrick Lamar"},
	} {
		title, artists := splitFeature(c[0], c[1])
		if title != c[2] || artists != c[3] {
			t.Errorf("%q by %q: %q by %q", c[0], c[1], title, artists)
		}
	}
}

// The card starts where the music is, at the line being sung so no word is
// cut; a song that is not playing starts at its chorus.
func TestCardStartsWhereTheMusicIs(t *testing.T) {
	s := &shareSong{now: 41, soundIn: make(chan struct{})}
	s.song.Lines = []look.CardLine{{Text: "a", Start: 10}, {Text: "b", Start: 40}, {Text: "c", Start: 60}}
	if got := s.firstStart(); got != 40-shareLeadIn {
		t.Errorf("a line just begun starts at %.2f", got)
	}
	s.now = 52
	if got := s.firstStart(); got != 52 {
		t.Errorf("between lines it starts at %.2f", got)
	}
	s.now, s.marks = -1, []float64{33}
	if got := s.firstStart(); got != 33 {
		t.Errorf("a song at rest starts at %.2f", got)
	}
}

// A part let go near a line starts just before it, and a whole part stays
// inside the song.
func TestPartSnapsToALineInsideTheSong(t *testing.T) {
	s := &shareSong{}
	s.song.Lines = []look.CardLine{{Text: "a", Start: 10}, {Text: "b", Start: 40}}
	if got := s.snap(39.1); got != 40-shareLeadIn {
		t.Errorf("near a line: %.2f", got)
	}
	if got := s.snap(25); got != 25 {
		t.Errorf("far from any: %.2f", got)
	}
	for _, c := range [][3]float64{{176, 180, 165}, {-3, 180, 0}, {5, 8, 0}, {90, 0, 90}} {
		if got := clampStart(c[0], 15, c[1]); got != c[2] {
			t.Errorf("start %v in a song of %v: %v, want %v", c[0], c[1], got, c[2])
		}
	}
	if got := clockText(63); got != "1:03" {
		t.Errorf("clock %q", got)
	}
}

// A lyric with no times runs from wherever the card starts.
func TestUntimedLyricFollowsTheStart(t *testing.T) {
	s := &shareSong{untimed: true}
	s.song.Lines = cardLines(&model.Lyrics{Lines: []model.LyricsLine{{Text: "one"}, {Text: "two"}}}, 0)
	if song := s.from(90, time.Second); song.Lines[0].Start != 90.5 || song.Lines[1].Start != 94.5 {
		t.Errorf("lines at %+v", song.Lines)
	}
	if s.song.Lines[0].Start != .5 {
		t.Error("the song's own lines moved")
	}
}

func TestChorusesAreTheLinesThatComeBack(t *testing.T) {
	line := func(text string, at float64) look.CardLine { return look.CardLine{Text: text, Start: at} }
	lines := []look.CardLine{
		line("first verse", 5), line("more of it", 9),
		line("Sing it, loud", 20), line("sing it proud", 24),
		line("second verse", 40), line("sing it loud!", 60), line("Sing it proud", 64), line("the end", 70),
	}
	if got := choruses(lines); len(got) != 2 || got[0] != 20-shareLeadIn || got[1] != 60-shareLeadIn {
		t.Errorf("choruses at %v", got)
	}
	loud := loudest(func(at float64) (float32, bool) {
		if at >= 50 && at < 60 || at >= 100 && at < 110 {
			return 1, true
		}
		return .2, true
	}, 180)
	if len(loud) != 3 || loud[0] > 100 || !near(loud, 50, 2) || !near(loud, 100, 2) {
		t.Errorf("loudest at %v", loud)
	}
}

func near(values []float64, want, by float64) bool {
	for _, v := range values {
		if v >= want-by && v <= want+by {
			return true
		}
	}
	return false
}

// A finish not earned yet cannot be chosen: the dial stays where it was and
// says how far off it is.
func TestLockedFinishSaysWhatItTakes(t *testing.T) {
	var d dial
	gtx := layout.Context{Ops: new(op.Ops), Now: time.Now()}
	d.set(lookChoices(look.RarityRare), 5)
	if d.items[5].rarity != look.RarityRare || d.open() != 7 {
		t.Fatalf("choices %+v", d.items)
	}
	if d.turn(gtx, 7) || d.at != 5 {
		t.Fatalf("a locked finish was chosen: at %d", d.at)
	}
	if name, hint := d.caption(gtx, 4); name != "Epic card" || hint != "2 more plays this month unlock it" {
		t.Fatalf("%q, %q", name, hint)
	}
	if !d.turn(gtx, 0) || d.at != 0 {
		t.Fatalf("an open look was not chosen: at %d", d.at)
	}
}

// A press on the song's line takes a best part when it lands on one, else
// puts the part round the press.
func TestLineTakesTheBestPart(t *testing.T) {
	song := part{length: 15, whole: 200, marks: []float64{50}}
	if got := lineStart(104, 400, 9, song); got != 50 {
		t.Errorf("on a dot: %v", got)
	}
	if got := lineStart(300, 400, 9, song); got != 142.5 {
		t.Errorf("elsewhere: %v", got)
	}
}

// A card that is out says so on the screen, one that is stopped says
// nothing, and one that comes out after the screen is closed is a toast.
func TestShareReportsTheFinishedCard(t *testing.T) {
	make0, copy0 := makeCard, copyCard
	defer func() { makeCard, copyCard = make0, copy0 }()
	copyCard = func(string, share.Kind) error { return nil }
	for _, c := range []struct {
		name          string
		stop, close   bool
		shown, toasts bool
	}{{name: "made", shown: true}, {name: "stopped", stop: true}, {name: "closed", close: true, toasts: true}} {
		toasts := 0
		e := &env.Env{Toast: func(string, env.ToastKind) { toasts++ }, Go: func(fn func(context.Context)) { fn(context.Background()) }}
		d := &ShareStudio{Open: true, set: &shareSong{artIn: true, lyrics: true, uses: 1}}
		d.kindBar.Selected = 2 // a picture has no sound to wait for
		d.dial.set(lookChoices(look.RarityCommon), 0)
		makeCard = func(context.Context, string, share.Kind, share.Card, image.Image, func(float32)) error {
			if c.stop {
				d.job.cancel()
			}
			return nil
		}
		d.share(e)
		d.Open = !c.close
		act.PendingClipboard(layout.Context{Ops: new(op.Ops)})
		if (d.done != nil) != c.shown || (toasts > 0) != c.toasts || d.job != nil {
			t.Errorf("%s: done %v, %d toasts, job %v", c.name, d.done, toasts, d.job)
		}
	}
}
