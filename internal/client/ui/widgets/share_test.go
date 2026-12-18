package widgets

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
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

// Choosing a line starts the card, and its sound, just before the line;
// the line playing keeps the moment the dialog opened on.
func TestChosenLineStartsTheCard(t *testing.T) {
	d := &ShareDialog{now: 79, nowLine: 0}
	d.song.Lines = []look.CardLine{{Text: "a", Start: 77.5}, {Text: "b", Start: 82}}
	d.line = 1
	d.startAt()
	if d.song.Position != 82-shareLeadIn {
		t.Fatalf("starts at %.2f", d.song.Position)
	}
	d.line = 0
	d.startAt()
	if d.song.Position != 79 {
		t.Fatalf("playing line starts at %.2f", d.song.Position)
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
		{"Song [ft. Someone]", "A, Someone", "Song", "A, Someone"},
		{"HUMBLE.", "Kendrick Lamar", "HUMBLE.", "Kendrick Lamar"},
	} {
		title, artists := splitFeature(c[0], c[1])
		if title != c[2] || artists != c[3] {
			t.Errorf("%q by %q: %q by %q", c[0], c[1], title, artists)
		}
	}
}

// Dragging the section starts the card there, keeps a whole 12 s inside
// the song, and quotes the line sung from there.
func TestSectionStartsTheCardWhereDragged(t *testing.T) {
	d := &ShareDialog{}
	d.song.Duration = 180
	d.song.Lines = []look.CardLine{{Text: "a", Start: 10}, {Text: "b", Start: 40}, {Text: "c", Start: 175}}
	d.setStart(39.6)
	if d.song.Position != 39.6 || d.line != 1 {
		t.Fatalf("at %.1f, line %d", d.song.Position, d.line)
	}
	d.setStart(176)
	if d.song.Position != 168 {
		t.Fatalf("near the end the card starts at %.1f, want 168", d.song.Position)
	}
	d.setStart(-3)
	if d.song.Position != 0 || d.line != 0 {
		t.Fatalf("before the start: %.1f, line %d", d.song.Position, d.line)
	}
	if got := clockText(63); got != "1:03" {
		t.Fatalf("clock %q", got)
	}
}
