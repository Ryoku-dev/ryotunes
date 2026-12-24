package look

import (
	"math"
	"testing"
	"time"

	"gioui.org/text"
)

// A card's lyric is sung with the song: each word lights over its own
// time, and nothing lights before it is sung.
func TestSungRunesFollowsWordTimes(t *testing.T) {
	line := cardTimes([]CardLine{{
		Text: "Be humble (Hol' up)", Start: 77.5, End: 79.1,
		Words: []CardWord{{"Be", 77.5, 77.8}, {"hum", 77.8, 78}, {"ble", 78, 78.5}, {"(Hol'", 78.5, 78.7}, {"up)", 78.7, 79.1}},
	}})[0]
	for _, c := range []struct {
		at   float64
		want float64
	}{
		{77, 0}, {77.5, 0}, {77.8, 3}, {78, 6}, {78.25, 7.5}, {78.5, 10}, {79.1, 19}, {90, 19},
	} {
		if got := sungRunes(line, c.at); math.Abs(got-c.want) > .01 {
			t.Errorf("at %.2f s: %.2f runes sung, want %.2f", c.at, got, c.want)
		}
	}
}

// A lyric timed only by line (LRCLIB gives the whole line as one word of
// no length) is spread over the line, not lit all at once.
func TestLineTimedLyricSpreadsOverTheLine(t *testing.T) {
	lines := cardTimes([]CardLine{
		{Text: "Dreams of living life like rappers do", Start: 41, Words: []CardWord{{"Dreams of living life like rappers do", 41, 41}}},
		{Text: "Back when condom wrappers wasn't cool", Start: 44.2},
	})
	first := lines[0]
	if first.End <= first.Start || first.End > 44.2 {
		t.Fatalf("first line ends at %.2f, want after 41 and by 44.2", first.End)
	}
	mid := sungRunes(first, (first.Start+first.End)/2)
	if total := float64(len(first.Text)); mid < total*.3 || mid > total*.7 {
		t.Fatalf("half way through the line %.1f of %.0f runes are sung", mid, total)
	}
}

// A line before a long break ends when it is sung, not when the next
// line starts a minute later.
func TestLineBeforeABreakEndsByItsLength(t *testing.T) {
	lines := cardTimes([]CardLine{{Text: "short line", Start: 10}, {Text: "after the solo", Start: 70}})
	if lines[0].End > 16 {
		t.Fatalf("line ends at %.1f s", lines[0].End)
	}
}

func TestLineAt(t *testing.T) {
	lines := []CardLine{{Text: "a", Start: 1}, {Text: "b", Start: 3}, {Text: "c", Start: 5}}
	for at, want := range map[float64]int{0: -1, 1: 0, 2.9: 0, 3: 1, 9: 2} {
		if got := lineAt(lines, at); got != want {
			t.Errorf("at %.1f: line %d, want %d", at, got, want)
		}
	}
}

// A picture is drawn when the line it quotes is sung through, before the
// next moves in. Lines sung back to back still show the first.
func TestStillShowsTheLineSungThrough(t *testing.T) {
	tight := CardSong{Position: 61.5, Lines: []CardLine{{Text: "Be humble", Start: 61, End: 64}, {Text: "Sit down", Start: 64, End: 67}}}
	if s := tight.Position + CardStillAt(CardLyrics, tight).Seconds(); shownAt(cardTimes(tight.Lines), s) != 0 {
		t.Fatalf("still at %.2f s shows the next line", s)
	}
	song := CardSong{Position: 61.5, Lines: []CardLine{{Text: "Be humble", Start: 61, End: 63.3}, {Text: "Sit down", Start: 64, End: 67}}}
	at := CardStillAt(CardLyrics, song)
	s := song.Position + at.Seconds()
	lines := cardTimes(song.Lines)
	if shownAt(lines, s) != 0 || sungRunes(lines[0], s) < float64(len("Be humble"))-.5 {
		t.Fatalf("still at %v (%.2f s) does not show the first line sung through", at, s)
	}
	if at <= 0 || at >= CardLoop {
		t.Fatalf("still at %v, outside the loop", at)
	}
	if got := CardStillAt(CardLyrics, CardSong{}); got != 4500*time.Millisecond {
		t.Fatalf("a card with no lyric is still at %v", got)
	}
}

func TestRarityAndScoreClimbWithPlays(t *testing.T) {
	for plays, want := range map[int]CardRarity{0: RarityCommon, 2: RarityCommon, 3: RarityRare, 6: RarityEpic, 12: RarityLegendary, 24: RarityLegendary, 25: RarityMythic, 400: RarityMythic} {
		if got := RarityOf(plays); got != want {
			t.Errorf("%d plays: %s, want %s", plays, got.Name(), want.Name())
		}
	}
	last := 0
	for plays := range 200 {
		score := ScoreOf(plays)
		if score < last || score < 100 || score > 999 {
			t.Fatalf("%d plays score %d after %d", plays, score, last)
		}
		last = score
	}
}

// A card started just before a chosen line pictures that line sung
// through, not the line before it.
func TestStillOfAChosenLineShowsThatLine(t *testing.T) {
	song := CardSong{Position: 82 - .6, Lines: []CardLine{{Text: "first line", Start: 77.5, End: 79}, {Text: "chosen", Start: 82, End: 84}}}
	s := song.Position + CardStillAt(CardLyrics, song).Seconds()
	lines := cardTimes(song.Lines)
	if shownAt(lines, s) != 1 || sungRunes(lines[1], s) < 5.5 {
		t.Fatalf("still at %.2f s does not show the chosen line sung through", s)
	}
}

// On a wrapped row the singing lights from the row's own first letter,
// not as if the row began the line.
func TestWrappedRowLightsFromItsOwnStart(t *testing.T) {
	row := cardGlyphLine{runes: []int{16, 17, 18}, ends: []float32{20, 40, 60}}
	row.glyphs = make([]text.Glyph, 3)
	row.glyphs[0].Runes = 1
	if got := row.edge(15.1); got > 4 {
		t.Fatalf("a tenth into the row's first letter lights to %.1f px of 20", got)
	}
}

// A line stands in place by the time its first word is sung: a line still
// gliding in as the voice reaches it reads as late.
func TestLineInPlaceWhenSung(t *testing.T) {
	lines := cardTimes([]CardLine{{Text: "one", Start: 10, End: 12}, {Text: "two", Start: 12, End: 14}})
	if shownAt(lines, 12) != 1 || shownAt(lines, 11.4) != 0 {
		t.Fatal("the next line is not the one held as it starts")
	}
	if shownAt(lines, 12-lineLead) != 1 {
		t.Fatal("the next line has not started moving in before it is sung")
	}
}
