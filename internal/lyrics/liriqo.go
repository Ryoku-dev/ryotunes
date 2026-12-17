package lyrics

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

const liriqoRoot = "https://api.liriqo-alfarrizi.my.id/v1"

type liriqoTrack struct {
	TTML     string          `json:"ttml"`
	Timed    json.RawMessage `json:"timed"`
	LRC      string          `json:"lrc"`
	Plain    string          `json:"plain"`
	Provider string          `json:"provider"`
	Title    string          `json:"title"`
	Artist   string          `json:"artist"`
	Duration *float64        `json:"duration"`
	Metadata liriqoMeta      `json:"metadata"`
}

type liriqoMeta struct {
	Title    string   `json:"title"`
	Artist   string   `json:"artist"`
	Album    string   `json:"album"`
	Duration *float64 `json:"duration"`
}

type liriqoResponse struct {
	Primary *liriqoTrack  `json:"primary"`
	Tracks  []liriqoTrack `json:"tracks"`
}

// liriqo asks LiriQo for TTML, native timed cues, LRC, or plain lyrics.
func (s *Service) liriqo(ctx context.Context, q query) (fetchOutcome, error) {
	if strings.TrimSpace(q.Title) == "" {
		return fetchOutcome{definitive: true}, nil
	}
	values := url.Values{}
	if strings.TrimSpace(q.Artists) == "" {
		values.Set("Q", q.Title)
	} else {
		values.Set("title", q.Title)
		values.Set("artist", q.Artists)
	}
	if q.Album != nil && strings.TrimSpace(*q.Album) != "" {
		values.Set("album", *q.Album)
	}
	if q.Duration != nil {
		values.Set("duration", strconv.FormatFloat(*q.Duration, 'f', -1, 64))
	}
	if videoID := youtubeVideoID(q.VideoID); videoID != "" {
		values.Set("v", videoID)
	}

	var response liriqoResponse
	status, err := s.getJSON(ctx, tier2Timeout, liriqoRoot+"/lyrics?"+values.Encode(), nil, &response)
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		return fetchOutcome{}, fmt.Errorf("LiriQo answered %d", status)
	}
	if status == http.StatusNotFound {
		return fetchOutcome{definitive: true}, nil
	}
	if err != nil {
		return fetchOutcome{}, err
	}

	candidates := make([]liriqoTrack, 0, 1+len(response.Tracks))
	if response.Primary != nil {
		candidates = append(candidates, *response.Primary)
	}
	candidates = append(candidates, response.Tracks...)
	if len(candidates) == 0 {
		return fetchOutcome{definitive: true}, nil
	}

	hit, how, ok := pick(q, candidates, func(track liriqoTrack) candidate {
		about := candidate{
			title:   firstNonEmpty(track.Metadata.Title, track.Title, q.Title),
			artists: firstNonEmpty(track.Metadata.Artist, track.Artist, q.Artists),
		}
		duration := track.Duration
		if duration == nil {
			duration = track.Metadata.Duration
		}
		if duration != nil && *duration > 0 {
			about.duration, about.known = *duration, true
		}
		return about
	})
	if !ok {
		return fetchOutcome{definitive: true}, nil
	}
	lyrics := liriqoBest(hit)
	if lyrics == nil {
		return fetchOutcome{definitive: true}, nil
	}
	return fetchOutcome{lyrics: how.apply(lyrics), definitive: true}, nil
}

func liriqoBest(track liriqoTrack) *model.Lyrics {
	source := "LiriQo"
	if name := strings.TrimSpace(track.Provider); name != "" {
		source = "LiriQo · " + name
	}
	if strings.TrimSpace(track.TTML) != "" {
		if lyrics := lyricsFromLines(source, parseTTML(track.TTML)); lyrics != nil {
			return lyrics
		}
	}
	if lines := parseLiriqoTimed(track.Timed); len(lines) != 0 {
		return lyricsFromLines(source, lines)
	}
	if strings.TrimSpace(track.LRC) != "" {
		if lyrics := lyricsFromLines(source, parseProviderText(track.LRC)); lyrics != nil {
			return lyrics
		}
	}
	return plainLyrics(track.Plain, source)
}

func parseLiriqoTimed(raw json.RawMessage) []model.LyricsLine {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var asLines []struct {
		Text    string   `json:"text"`
		StartMS *uint64  `json:"startMs"`
		EndMS   *uint64  `json:"endMs"`
		Start   *float64 `json:"start"`
		End     *float64 `json:"end"`
		Time    *float64 `json:"time"`
		Words   []struct {
			Text    string   `json:"text"`
			StartMS *uint64  `json:"startMs"`
			EndMS   *uint64  `json:"endMs"`
			Start   *float64 `json:"start"`
			End     *float64 `json:"end"`
		} `json:"words"`
	}
	if err := json.Unmarshal(raw, &asLines); err != nil || len(asLines) == 0 {
		return nil
	}
	lines := make([]model.LyricsLine, 0, len(asLines))
	for _, entry := range asLines {
		line := model.LyricsLine{Text: strings.TrimSpace(entry.Text)}
		line.TimeMS = firstTime(entry.StartMS, msFromNumber(entry.Start), msFromNumber(entry.Time))
		line.EndTimeMS = firstTime(entry.EndMS, msFromNumber(entry.End))
		for _, word := range entry.Words {
			start := firstTime(word.StartMS, msFromNumber(word.Start))
			end := firstTime(word.EndMS, msFromNumber(word.End))
			if start == nil {
				continue
			}
			endMS := uint64(0)
			if end != nil {
				endMS = *end
			}
			line.Words = append(line.Words, model.LyricsWord{
				Text:    word.Text,
				StartMS: *start,
				EndMS:   endMS,
			})
		}
		if line.Text != "" || len(line.Words) != 0 {
			lines = append(lines, line)
		}
	}
	sortLines(lines)
	return lines
}

// LiriQo's numeric start/end fields arrive in milliseconds.
func msFromNumber(value *float64) *uint64 {
	if value == nil || *value < 0 {
		return nil
	}
	ms := uint64(*value + 0.5)
	return &ms
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func youtubeVideoID(videoID string) string {
	videoID = strings.TrimSpace(videoID)
	if model.ProviderOf(videoID) != model.ProviderYouTube {
		return ""
	}
	if len(videoID) == 11 {
		return videoID
	}
	return ""
}
