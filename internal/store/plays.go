package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

const playRetention = 30 * 24 * time.Hour

// TrackPlay pairs a track with its aggregate play count.
type TrackPlay struct {
	Track model.Track
	Plays int
}

type playRow struct {
	track    model.Track
	playedAt int64
}

// RecordPlay appends one eligible play and bounds history to the retention window.
func (s *Store) RecordPlay(track model.Track) error {
	if !playEligible(track.VideoID) {
		return nil
	}
	raw, err := json.Marshal(track)
	if err != nil {
		return fmt.Errorf("encode played track: %w", err)
	}
	now := s.now()
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin play write: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO plays(video_id,played_at,song_json) VALUES(?,?,?)", track.VideoID, now.Unix(), string(raw)); err != nil {
		return fmt.Errorf("record play: %w", err)
	}
	if _, err := tx.Exec("DELETE FROM plays WHERE played_at<?", now.Add(-playRetention).Unix()); err != nil {
		return fmt.Errorf("prune plays: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit play write: %w", err)
	}
	return nil
}

// PlayCounts returns grouped counts at or after since.
func (s *Store) PlayCounts(since time.Time) (model.PlayCounts, error) {
	rows, err := s.db.Query("SELECT video_id,COUNT(*) FROM plays WHERE played_at>=? GROUP BY video_id", since.Unix())
	if err != nil {
		return nil, fmt.Errorf("query play counts: %w", err)
	}
	defer rows.Close()
	out := make(model.PlayCounts)
	for rows.Next() {
		var videoID string
		var count int
		if err := rows.Scan(&videoID, &count); err != nil {
			return nil, fmt.Errorf("scan play count: %w", err)
		}
		out[videoID] = count
	}
	return out, rows.Err()
}

// ListeningStats returns the aggregate day, week, or month listening summary.
func (s *Store) ListeningStats(period model.ListeningPeriod) (model.ListeningStats, error) {
	window := 7 * 24 * time.Hour
	if period == model.ListeningDay {
		window = 24 * time.Hour
	} else if period == model.ListeningMonth {
		window = 30 * 24 * time.Hour
	} else if period != model.ListeningWeek {
		period = model.ListeningWeek
	}
	plays, err := s.playRows(s.now().Add(-window), s.now())
	if err != nil {
		return model.ListeningStats{}, err
	}
	stats := model.ListeningStats{Period: period, Plays: len(plays), TopArtists: []model.ArtistPlayCount{}, TopTracks: []model.TrackPlayCount{}}
	artists := make(map[string]int)
	tracks := make(map[string]*model.TrackPlayCount)
	for _, play := range plays {
		artists[play.track.Artists]++
		row := tracks[play.track.VideoID]
		if row == nil {
			row = &model.TrackPlayCount{Title: play.track.Title, Artists: play.track.Artists}
			tracks[play.track.VideoID] = row
		}
		row.Plays++
		stats.KnownDurationSeconds += parseDuration(play.track.Duration)
	}
	for name, count := range artists {
		stats.TopArtists = append(stats.TopArtists, model.ArtistPlayCount{Name: name, Plays: count})
	}
	sort.Slice(stats.TopArtists, func(i, j int) bool {
		if stats.TopArtists[i].Plays != stats.TopArtists[j].Plays {
			return stats.TopArtists[i].Plays > stats.TopArtists[j].Plays
		}
		return stats.TopArtists[i].Name < stats.TopArtists[j].Name
	})
	for _, row := range tracks {
		stats.TopTracks = append(stats.TopTracks, *row)
	}
	sort.Slice(stats.TopTracks, func(i, j int) bool {
		if stats.TopTracks[i].Plays != stats.TopTracks[j].Plays {
			return stats.TopTracks[i].Plays > stats.TopTracks[j].Plays
		}
		return stats.TopTracks[i].Title < stats.TopTracks[j].Title
	})
	if len(stats.TopArtists) > 8 {
		stats.TopArtists = stats.TopArtists[:8]
	}
	if len(stats.TopTracks) > 8 {
		stats.TopTracks = stats.TopTracks[:8]
	}
	return stats, nil
}

// MaxListeningDays is the longest per-day series ListeningDays returns: plays are kept for
// the retention window only.
const MaxListeningDays = int(playRetention / (24 * time.Hour))

// ListeningDays returns the plays and known listening time of each of the last days calendar
// days in the store clock's location, oldest first and ending today; days is clamped to
// 1..MaxListeningDays. Days without plays are present with zeros.
func (s *Store) ListeningDays(days int) (model.ListeningDays, error) {
	days = max(1, min(days, MaxListeningDays))
	now := s.now()
	location := now.Location()
	first := time.Date(now.Year(), now.Month(), now.Day()-(days-1), 0, 0, 0, 0, location)
	plays, err := s.playRows(first, now)
	if err != nil {
		return model.ListeningDays{}, err
	}
	out := model.ListeningDays{Days: make([]model.DailyListening, days)}
	index := make(map[string]int, days)
	for day := range days {
		date := time.Date(first.Year(), first.Month(), first.Day()+day, 0, 0, 0, 0, location).Format(time.DateOnly)
		out.Days[day].Date = date
		index[date] = day
	}
	for _, play := range plays {
		day, ok := index[time.Unix(play.playedAt, 0).In(location).Format(time.DateOnly)]
		if !ok {
			continue
		}
		out.Days[day].Plays++
		out.Days[day].KnownDurationSeconds += parseDuration(play.track.Duration)
	}
	return out, nil
}

// TopPlays returns tracks ranked by count and then latest play.
func (s *Store) TopPlays(since time.Time, limit int) ([]TrackPlay, error) {
	plays, err := s.playRows(since, s.now())
	if err != nil {
		return nil, err
	}
	type aggregate struct {
		TrackPlay
		latest int64
	}
	byID := make(map[string]*aggregate)
	for _, play := range plays {
		entry := byID[play.track.VideoID]
		if entry == nil {
			entry = &aggregate{TrackPlay: TrackPlay{Track: play.track}}
			byID[play.track.VideoID] = entry
		}
		entry.Plays++
		if play.playedAt > entry.latest {
			entry.latest = play.playedAt
			entry.Track = play.track
		}
	}
	ranked := make([]*aggregate, 0, len(byID))
	for _, entry := range byID {
		ranked = append(ranked, entry)
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Plays != ranked[j].Plays {
			return ranked[i].Plays > ranked[j].Plays
		}
		return ranked[i].latest > ranked[j].latest
	})
	if limit > 0 && len(ranked) > limit {
		ranked = ranked[:limit]
	}
	out := make([]TrackPlay, len(ranked))
	for i, entry := range ranked {
		out[i] = entry.TrackPlay
	}
	return out, nil
}

// RecentUniquePlays returns the latest track metadata per ID, newest first.
func (s *Store) RecentUniquePlays(since time.Time, limit int) ([]model.Track, error) {
	plays, err := s.playRows(since, s.now())
	if err != nil {
		return nil, err
	}
	sort.Slice(plays, func(i, j int) bool { return plays[i].playedAt > plays[j].playedAt })
	return uniqueTracks(plays, limit), nil
}

// RediscoverPlays returns unique tracks last played in an interval, oldest first.
func (s *Store) RediscoverPlays(older, newer time.Time, limit int) ([]model.Track, error) {
	plays, err := s.playRows(time.Unix(0, 0), s.now())
	if err != nil {
		return nil, err
	}
	latest := make(map[string]playRow)
	for _, play := range plays {
		if current, ok := latest[play.track.VideoID]; !ok || play.playedAt > current.playedAt {
			latest[play.track.VideoID] = play
		}
	}
	rows := make([]playRow, 0, len(latest))
	for _, play := range latest {
		if play.playedAt >= older.Unix() && play.playedAt <= newer.Unix() {
			rows = append(rows, play)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].playedAt < rows[j].playedAt })
	return uniqueTracks(rows, limit), nil
}

func (s *Store) playRows(since, until time.Time) ([]playRow, error) {
	rows, err := s.db.Query("SELECT song_json,played_at FROM plays WHERE played_at>=? AND played_at<=?", since.Unix(), until.Unix())
	if err != nil {
		return nil, fmt.Errorf("query plays: %w", err)
	}
	defer rows.Close()
	var out []playRow
	for rows.Next() {
		var raw string
		var play playRow
		if err := rows.Scan(&raw, &play.playedAt); err != nil {
			return nil, fmt.Errorf("scan play: %w", err)
		}
		if err := json.Unmarshal([]byte(raw), &play.track); err != nil {
			s.log.Warn("ignoring malformed play row", "error", err)
			continue
		}
		out = append(out, play)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read plays: %w", err)
	}
	return out, nil
}

func uniqueTracks(rows []playRow, limit int) []model.Track {
	seen := make(map[string]struct{})
	out := make([]model.Track, 0, len(rows))
	for _, row := range rows {
		if _, ok := seen[row.track.VideoID]; ok {
			continue
		}
		seen[row.track.VideoID] = struct{}{}
		out = append(out, row.track)
		if limit > 0 && len(out) == limit {
			break
		}
	}
	return out
}

func playEligible(id string) bool {
	// Radio streams have no song identity to count; everything the user
	// actually hears - YouTube, Spotify, SoundCloud, local files - belongs
	// in the local ledger.
	return id != "" && !strings.HasPrefix(id, "RYOTUNES_RADIO:")
}

func parseDuration(value *string) int64 {
	if value == nil {
		return 0
	}
	parts := strings.Split(*value, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	var seconds int64
	for _, part := range parts {
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil || n < 0 {
			return 0
		}
		seconds = seconds*60 + n
	}
	return seconds
}

// AddListenMs accrues heard milliseconds onto the newest ledger row of a
// track. The daemon's listening clock calls it in seconds-long steps while
// a song plays; nothing leaves the machine.
func (s *Store) AddListenMs(videoID string, ms int64) error {
	if ms <= 0 || !playEligible(videoID) {
		return nil
	}
	if _, err := s.db.Exec("UPDATE plays SET listened_ms = listened_ms + ? WHERE id = (SELECT id FROM plays WHERE video_id = ? ORDER BY played_at DESC, id DESC LIMIT 1)", ms, videoID); err != nil {
		return fmt.Errorf("accrue listened time: %w", err)
	}
	return nil
}

// The recap's bars: a week under five minutes is not a story, and the
// hours histogram waits until twenty minutes were counted.
const (
	recapMinMs      = 5 * 60_000
	recapHoursMinMs = 20 * 60_000
	recapTopSongs   = 10
	recapTopArtists = 5
)

// WeekRecap sums the last seven local days from the play ledger: time
// heard, starts, the day bars, the week before, top songs and artists,
// first-heard songs and the hour of day the listening fell in. Everything
// is counted here, locally.
func (s *Store) WeekRecap(now time.Time) (model.WeekRecap, error) {
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	weekStart := midnight.AddDate(0, 0, -6)
	prevStart := weekStart.AddDate(0, 0, -7)
	recap := model.WeekRecap{
		FirstDate:  weekStart.Format(time.DateOnly),
		LastDate:   midnight.Format(time.DateOnly),
		Days:       make([]int64, 7),
		Hours:      make([]int64, 24),
		PreviousMs: -1,
		PeakHour:   -1,
		Songs:      []model.RecapTrack{},
		Artists:    []model.RecapArtist{},
	}
	var countedSince int64
	if err := s.db.QueryRow("SELECT MIN(played_at) FROM plays").Scan(&countedSince); err != nil && err != sql.ErrNoRows {
		return model.WeekRecap{}, fmt.Errorf("read ledger start: %w", err)
	}
	// The pool holds one connection: drain the ledger and close it before
	// the first-heard pass, or the two reads deadlock against each other.
	rows, err := s.db.Query("SELECT video_id,played_at,song_json,listened_ms FROM plays WHERE played_at>=?", prevStart.Unix())
	if err != nil {
		return model.WeekRecap{}, fmt.Errorf("query recap plays: %w", err)
	}
	type recapPlay struct {
		videoID  string
		playedAt int64
		songJSON string
		ms       int64
	}
	var plays []recapPlay
	for rows.Next() {
		var play recapPlay
		if err := rows.Scan(&play.videoID, &play.playedAt, &play.songJSON, &play.ms); err != nil {
			rows.Close()
			return model.WeekRecap{}, fmt.Errorf("scan recap play: %w", err)
		}
		plays = append(plays, play)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return model.WeekRecap{}, fmt.Errorf("read recap plays: %w", err)
	}
	type songAgg struct {
		track model.Track
		ms    int64
		plays int
	}
	songs := make(map[string]*songAgg)
	artists := make(map[string]*model.RecapArtist)
	for _, play := range plays {
		when := time.Unix(play.playedAt, 0)
		ms := play.ms
		if ms == 0 {
			// Rows written before the second counter carry no listened_ms:
			// count the known duration, the same reading Home's charts give
			// an old play, so the two surfaces never disagree about a week.
			var track model.Track
			if json.Unmarshal([]byte(play.songJSON), &track) == nil {
				ms = parseDuration(track.Duration) * 1000
			}
		}
		if play.playedAt < weekStart.Unix() {
			if recap.PreviousMs < 0 {
				recap.PreviousMs = 0
			}
			recap.PreviousMs += ms
			continue
		}
		recap.Plays++
		recap.TotalMs += ms
		day := int(when.Sub(weekStart).Hours()) / 24
		if day >= 0 && day < 7 {
			recap.Days[day] += ms
		}
		recap.Hours[when.Hour()] += ms
		agg := songs[play.videoID]
		if agg == nil {
			var track model.Track
			if err := json.Unmarshal([]byte(play.songJSON), &track); err != nil {
				continue
			}
			agg = &songAgg{track: track}
			songs[play.videoID] = agg
		}
		agg.ms += ms
		agg.plays++
	}
	historyBefore := false
	if countedSince > 0 {
		historyBefore = countedSince < weekStart.Unix()
	}
	for _, agg := range songs {
		if agg.ms <= 0 {
			// Heard for no seconds and no known length: a play, not a
			// song that stayed. It stays out of both rankings.
			continue
		}
		recap.SongCount++
		recap.Songs = append(recap.Songs, model.RecapTrack{Track: agg.track, Ms: agg.ms, Plays: agg.plays})
		var artistID string
		if agg.track.ArtistID != nil {
			artistID = *agg.track.ArtistID
		}
		key := artistID
		if key == "" {
			key = agg.track.Artists
		}
		artist := artists[key]
		if artist == nil {
			artist = &model.RecapArtist{Name: agg.track.Artists, ArtistID: artistID}
			artists[key] = artist
		}
		artist.Ms += agg.ms
		artist.Plays += agg.plays
		artist.Songs++
	}
	firstHeard, err := s.firstHeard()
	if err != nil {
		return model.WeekRecap{}, err
	}
	if historyBefore {
		for index := range recap.Songs {
			if at, known := firstHeard[recap.Songs[index].Track.VideoID]; known && at >= weekStart.Unix() {
				recap.Songs[index].New = true
				recap.NewSongs++
			}
		}
	}
	for _, artist := range artists {
		recap.ArtistCount++
		recap.Artists = append(recap.Artists, *artist)
	}
	sort.Slice(recap.Songs, func(i, j int) bool {
		if recap.Songs[i].Ms != recap.Songs[j].Ms {
			return recap.Songs[i].Ms > recap.Songs[j].Ms
		}
		return recap.Songs[i].Plays > recap.Songs[j].Plays
	})
	sort.Slice(recap.Artists, func(i, j int) bool {
		if recap.Artists[i].Ms != recap.Artists[j].Ms {
			return recap.Artists[i].Ms > recap.Artists[j].Ms
		}
		return recap.Artists[i].Name < recap.Artists[j].Name
	})
	if len(recap.Songs) > recapTopSongs {
		recap.Songs = recap.Songs[:recapTopSongs]
	}
	if len(recap.Artists) > recapTopArtists {
		recap.Artists = recap.Artists[:recapTopArtists]
	}
	busiest := 0
	for day, ms := range recap.Days {
		if ms > recap.Days[busiest] {
			busiest = day
		}
	}
	recap.BusiestDay = busiest
	if recap.TotalMs >= recapHoursMinMs {
		peak := 0
		for hour, ms := range recap.Hours {
			if ms > recap.Hours[peak] {
				peak = hour
			}
		}
		recap.PeakHour = peak
	} else {
		recap.Hours = nil
	}
	recap.Have = recap.TotalMs >= recapMinMs
	return recap, nil
}

// firstHeard maps each ledger track to its earliest play.
func (s *Store) firstHeard() (map[string]int64, error) {
	rows, err := s.db.Query("SELECT video_id,MIN(played_at) FROM plays GROUP BY video_id")
	if err != nil {
		return nil, fmt.Errorf("query first heard: %w", err)
	}
	defer rows.Close()
	out := make(map[string]int64)
	for rows.Next() {
		var videoID string
		var at int64
		if err := rows.Scan(&videoID, &at); err != nil {
			return nil, fmt.Errorf("scan first heard: %w", err)
		}
		out[videoID] = at
	}
	return out, rows.Err()
}
