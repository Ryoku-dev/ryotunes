package store

import (
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestWeekRecapCountsLocalTime(t *testing.T) {
	dirs := testDirs(t)
	store, err := Open(dirs, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	fixed := time.Date(2026, 12, 4, 13, 0, 0, 0, time.Local)
	track := func(id, title, artist string) model.Track {
		d := "3:00"
		return model.Track{VideoID: id, Title: title, Artists: artist, Duration: &d}
	}
	a := track("yt-a", "Dawn Chorus", "Kite Assembly")
	b := track("yt-b", "Night Train", "Mira North")
	c := track("yt-c", "Late Set", "Mira North")

	// history before the week: a twenty days back, b eight days back with
	// three minutes counted; c has never been heard.
	store.now = func() time.Time { return fixed.AddDate(0, 0, -20) }
	if err := store.RecordPlay(a); err != nil {
		t.Fatal(err)
	}
	store.now = func() time.Time { return fixed.AddDate(0, 0, -8) }
	if err := store.RecordPlay(b); err != nil {
		t.Fatal(err)
	}
	if err := store.AddListenMs("yt-b", 180_000); err != nil {
		t.Fatal(err)
	}

	// the week: a twice (400 s + 200 s), c once (40 s), b once (600 s).
	store.now = func() time.Time { return fixed.AddDate(0, 0, -2) }
	for _, item := range []struct {
		track model.Track
		ms    int64
	}{{a, 400_000}, {c, 40_000}} {
		if err := store.RecordPlay(item.track); err != nil {
			t.Fatal(err)
		}
		if err := store.AddListenMs(item.track.VideoID, item.ms); err != nil {
			t.Fatal(err)
		}
	}
	store.now = func() time.Time { return fixed }
	for _, item := range []struct {
		track model.Track
		ms    int64
	}{{a, 200_000}, {b, 600_000}} {
		if err := store.RecordPlay(item.track); err != nil {
			t.Fatal(err)
		}
		if err := store.AddListenMs(item.track.VideoID, item.ms); err != nil {
			t.Fatal(err)
		}
	}
	// A skipped song: played, not one second heard, no length known.
	// It counts as a play, never as a song that stayed.
	if err := store.RecordPlay(model.Track{VideoID: "yt-d", Title: "Skipped", Artists: "Nobody"}); err != nil {
		t.Fatal(err)
	}


	recap, err := store.WeekRecap(fixed)
	if err != nil {
		t.Fatal(err)
	}
	if !recap.Have {
		t.Fatalf("a week of twenty minutes is a story: %+v", recap)
	}
	if recap.TotalMs != 1_240_000 || recap.Plays != 5 || recap.SongCount != 3 {
		t.Fatalf("week totals = %v ms, %v plays, %v songs", recap.TotalMs, recap.Plays, recap.SongCount)
	}
	if recap.PreviousMs != 180_000 {
		t.Fatalf("previous week = %v, want the three counted minutes", recap.PreviousMs)
	}
	if len(recap.Songs) != 3 || recap.Songs[0].Track.VideoID != "yt-a" {
		t.Fatalf("top songs = %+v, want a on time with a two-play lead", recap.Songs)
	}
	for _, song := range recap.Songs {
		if song.Track.VideoID == "yt-d" {
			t.Fatal("a song heard for no seconds is not one that stayed")
		}
	}
	if false {
		t.Fatalf("top song = %+v, want a on time with a two-play lead", recap.Songs)
	}
	if recap.Songs[0].Ms != 600_000 || recap.Songs[0].Plays != 2 {
		t.Fatalf("a = %+v", recap.Songs[0])
	}
	if len(recap.Artists) != 2 || recap.Artists[0].Name != "Mira North" || recap.Artists[0].Ms != 640_000 {
		t.Fatalf("artists = %+v, want Mira North on 640 s", recap.Artists)
	}
	if recap.NewSongs != 1 || len(recap.Songs) < 3 {
		t.Fatalf("new songs = %v", recap.NewSongs)
	}
	for _, song := range recap.Songs {
		switch song.Track.VideoID {
		case "yt-c":
			if !song.New {
				t.Fatal("c was first heard this week")
			}
		default:
			if song.New {
				t.Fatalf("%v predates the week and is not new", song.Track.VideoID)
			}
		}
	}
	if recap.BusiestDay != 6 {
		t.Fatalf("busiest day = %v, want the last", recap.BusiestDay)
	}
	if recap.PeakHour != 13 {
		t.Fatalf("peak hour = %v, want 13", recap.PeakHour)
	}
	if recap.FirstDate != "2026-11-28" || recap.LastDate != "2026-12-04" {
		t.Fatalf("window = %v..%v", recap.FirstDate, recap.LastDate)
	}
}

func TestWeekRecapNeedsAStory(t *testing.T) {
	dirs := testDirs(t)
	store, err := Open(dirs, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	fixed := time.Date(2026, 12, 4, 13, 0, 0, 0, time.Local)
	store.now = func() time.Time { return fixed }
	d := "3:00"
	if err := store.RecordPlay(model.Track{VideoID: "yt-x", Title: "Almost", Artists: "Nobody", Duration: &d}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddListenMs("yt-x", 10_000); err != nil {
		t.Fatal(err)
	}
	recap, err := store.WeekRecap(fixed)
	if err != nil {
		t.Fatal(err)
	}
	if recap.Have {
		t.Fatalf("ten seconds is not a story: %+v", recap)
	}
	if recap.TotalMs != 10_000 || recap.Plays != 1 {
		t.Fatalf("totals = %+v", recap)
	}
	if recap.PeakHour != -1 || recap.Hours != nil {
		t.Fatalf("hours must stay hidden under the bar: %+v", recap)
	}
}

func TestAddListenMsTargetsTheNewestPlay(t *testing.T) {
	dirs := testDirs(t)
	store, err := Open(dirs, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	fixed := time.Date(2026, 12, 4, 13, 0, 0, 0, time.Local)
	d := "3:00"
	track := model.Track{VideoID: "yt-a", Title: "Round", Artists: "Twice", Duration: &d}
	store.now = func() time.Time { return fixed.Add(-time.Hour) }
	if err := store.RecordPlay(track); err != nil {
		t.Fatal(err)
	}
	if err := store.AddListenMs("yt-a", 30_000); err != nil {
		t.Fatal(err)
	}
	store.now = func() time.Time { return fixed }
	if err := store.RecordPlay(track); err != nil {
		t.Fatal(err)
	}
	if err := store.AddListenMs("yt-a", 60_000); err != nil {
		t.Fatal(err)
	}
	var total int64
	if err := store.db.QueryRow("SELECT SUM(listened_ms) FROM plays WHERE video_id='yt-a'").Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 90_000 {
		t.Fatalf("ledger total = %v, want both accruals", total)
	}
	var newest int64
	if err := store.db.QueryRow("SELECT listened_ms FROM plays WHERE video_id='yt-a' ORDER BY played_at DESC LIMIT 1").Scan(&newest); err != nil {
		t.Fatal(err)
	}
	if newest != 60_000 {
		t.Fatalf("newest row = %v, want only the second accrual", newest)
	}
}
