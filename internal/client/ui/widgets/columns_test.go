package widgets

import (
	"image"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

const allColumns = ColArt | ColArtist | ColAlbum | ColPlays | ColAdded

type shownColumns struct{ artist, album, plays, added, length bool }

// columnsAt is what a wide table shows in the frame at now.
func columnsAt(table *TrackTable, now time.Time, context string, shown, source []model.Track) shownColumns {
	gtx := layout.Context{Now: now, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1200, 800))}
	spec := table.tableSpec(gtx, nil, TrackTableOpts{Columns: allColumns, Context: context, DisplayItems: shown, SourceItems: source})
	return shownColumns{spec.showArtist, spec.showAlbum, spec.showPlays, spec.showAdded, spec.showLength}
}

func plainTracks(n int) []model.Track {
	items := make([]model.Track, n)
	for i := range items {
		items[i] = model.Track{VideoID: "v", Title: "t"}
	}
	return items
}

func TestTrackColumnsFollowTheirTracks(t *testing.T) {
	text, blank := "x", "  "
	for _, column := range []struct {
		name string
		set  func(track *model.Track, value *string)
		want shownColumns
	}{
		{"artist", func(track *model.Track, v *string) { track.Artists = *v }, shownColumns{artist: true}},
		{"album", func(track *model.Track, v *string) { track.Album = v }, shownColumns{album: true}},
		{"plays", func(track *model.Track, v *string) { track.Plays = v }, shownColumns{plays: true}},
		{"play count", func(track *model.Track, v *string) { track.PlayCount = v }, shownColumns{plays: true}},
		{"added by", func(track *model.Track, v *string) { track.AddedBy = v }, shownColumns{added: true}},
		{"length", func(track *model.Track, v *string) { track.Duration = v }, shownColumns{length: true}},
	} {
		t.Run(column.name, func(t *testing.T) {
			var table TrackTable
			now := time.Unix(100, 0)
			frame := func(items []model.Track) shownColumns {
				now = now.Add(16 * time.Millisecond)
				return columnsAt(&table, now, "playlist", items, nil)
			}
			with := func(items []model.Track, i int, value *string) []model.Track {
				column.set(&items[i], value)
				return items
			}
			check := func(when string, got, want shownColumns) {
				t.Helper()
				if got != want {
					t.Fatalf("%s: shows %+v, want %+v", when, got, want)
				}
			}
			items := plainTracks(50)
			check("nothing to show", frame(items), shownColumns{})
			check("a blank value", frame(with(items, 3, &blank)), shownColumns{})
			check("filled in later, in place", frame(with(items, 49, &text)), column.want)
			check("emptied in place", frame(with(items, 49, &blank)), shownColumns{})

			// appended, replaced and cut short within one frame
			now = now.Add(time.Second)
			check("before the append", columnsAt(&table, now, "playlist", items, nil), shownColumns{})
			grown := append(items[:50:50], with(plainTracks(1), 0, &text)...)
			check("appended", columnsAt(&table, now, "playlist", grown, nil), column.want)
			check("the old list again", columnsAt(&table, now, "playlist", items, nil), shownColumns{})
			other := with(plainTracks(50), 0, &text)
			check("replaced by one as long", columnsAt(&table, now, "playlist", other, nil), column.want)
			check("cut before the value", columnsAt(&table, now, "playlist", grown[:50], nil), shownColumns{})
		})
	}
}

// One walk a frame: the head and the rows of a frame share it, so a value written between
// two rows waits for the next frame.
func TestTrackColumnsAreWorkedOutOncePerFrame(t *testing.T) {
	var table TrackTable
	items := plainTracks(1000)
	source := plainTracks(1000)
	for i := range source {
		source[i].Artists = "One"
	}
	items[0].Artists = "One"
	now := time.Unix(200, 0)
	first := columnsAt(&table, now, "album", items, source)
	album := "A"
	items[1].Album = &album
	source[1].Artists = "Two"
	for row := range 40 {
		if got := columnsAt(&table, now, "album", items, source); got != first {
			t.Fatalf("row %d walked the list again: %+v then %+v", row, first, got)
		}
	}
	next := columnsAt(&table, now.Add(16*time.Millisecond), "album", items, source)
	if !next.album || !next.artist || first.album || first.artist {
		t.Fatalf("the next frame did not see the edits: %+v then %+v", first, next)
	}
}

func TestTrackColumnsOfTwoTablesDoNotMix(t *testing.T) {
	album, plays := "A", "9"
	withAlbum, withPlays := plainTracks(20), plainTracks(20)
	withAlbum[0].Album = &album
	withPlays[0].Plays = &plays
	var first, second, shared TrackTable
	now := time.Unix(300, 0)
	for range 3 {
		for _, table := range []struct {
			t     *TrackTable
			items []model.Track
			want  shownColumns
		}{
			{&first, withAlbum, shownColumns{album: true}},
			{&second, withPlays, shownColumns{plays: true}},
			// one table asked for both lists in one frame still answers for each
			{&shared, withAlbum, shownColumns{album: true}},
			{&shared, withPlays, shownColumns{plays: true}},
		} {
			if got := columnsAt(table.t, now, "playlist", table.items, nil); got != table.want {
				t.Fatalf("shows %+v, want %+v", got, table.want)
			}
		}
		now = now.Add(16 * time.Millisecond)
	}
}

func TestTrackColumnsOfOneArtistAlbum(t *testing.T) {
	var table TrackTable
	now := time.Unix(400, 0)
	source := plainTracks(8)
	for i := range source {
		source[i].Artists = "One"
	}
	shown := source
	at := func(context string, source []model.Track) bool {
		return columnsAt(&table, now, context, shown, source).artist
	}
	if at("album", source) {
		t.Fatal("an album by one artist names it on every row")
	}
	// another context in the same frame, and back
	if !at("playlist", source) || at("album", source) {
		t.Fatal("the answer for one context stood for another")
	}
	mixed := append(source[:8:8], model.Track{Artists: "Two"})
	if !at("album", mixed) {
		t.Fatal("a second artist appended to the source did not bring the column back")
	}
	now = now.Add(time.Second)
	source[5].Artists = "Two"
	if !at("album", source) {
		t.Fatal("a second artist written in place did not bring the column back")
	}
}
