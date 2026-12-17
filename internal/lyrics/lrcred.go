package lyrics

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

const (
	lrcRedRoot           = "https://lrc.red"
	lrcRedMinSimilarity  = 0.72
	lrcRedLengthSlackSec = 4.0
	lrcRedMaxCandidates  = 2
	lrcRedRetryDefault   = 60 * time.Second
)

var (
	lrcRedISRC         = regexp.MustCompile(`(?i)^[A-Z0-9]{12}$`)
	lrcRedVersionWords = []string{
		"remix", "live", "instrumental", "inst", "acoustic", "karaoke", "cover",
		"sped up", "slowed", "nightcore", "reverb", "8d", "extended",
	}
)

type lrcRedHit struct {
	ISRC     string   `json:"isrc"`
	Title    string   `json:"title"`
	Artist   string   `json:"artist"`
	Album    *string  `json:"album"`
	Duration *float64 `json:"duration"`
	ByModel  bool     `json:"byModel"`
}

type lrcRedSearch struct {
	Hits []lrcRedHit `json:"hits"`
}

func (s *Service) lrcRedCooling(_ context.Context) bool {
	s.lrcRedMu.Lock()
	defer s.lrcRedMu.Unlock()
	return s.now().Before(s.lrcRedRetryAt)
}

func (s *Service) lrcRedBackoff(retryAfter *time.Duration) {
	wait := lrcRedRetryDefault
	if retryAfter != nil && *retryAfter > 0 {
		wait = *retryAfter
	}
	s.lrcRedMu.Lock()
	s.lrcRedRetryAt = s.now().Add(wait)
	s.lrcRedMu.Unlock()
}

// retryAfterDuration reads a server's Retry-After delay in seconds or as an
// HTTP date. Nil means the caller should use its default backoff.
func retryAfterDuration(header http.Header, now time.Time) *time.Duration {
	value := strings.TrimSpace(header.Get("Retry-After"))
	if value == "" {
		return nil
	}
	var wait time.Duration
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return nil
		}
		wait = time.Duration(seconds) * time.Second
	} else if when, err := http.ParseTime(value); err == nil && when.After(now) {
		wait = when.Sub(now)
	} else {
		return nil
	}
	return &wait
}

// lrcRed asks lrc.red for word-timed TTML (then line LRC) by ISRC search.
func (s *Service) lrcRed(ctx context.Context, q query) (fetchOutcome, error) {
	if s.lrcRedCooling(ctx) {
		return fetchOutcome{}, fmt.Errorf("lrc.red cooling down after rate limit")
	}
	if strings.TrimSpace(q.Title) == "" {
		return fetchOutcome{definitive: true}, nil
	}

	primaryArtist := firstArtist(q.Artists)
	primaryQuery := strings.TrimSpace(q.Title + " " + primaryArtist)
	candidates, err := s.lrcRedSearch(ctx, primaryQuery, q)
	if err != nil {
		return fetchOutcome{}, err
	}
	if len(candidates) == 0 && primaryArtist != "" && primaryQuery != q.Title {
		candidates, err = s.lrcRedSearch(ctx, q.Title, q)
		if err != nil {
			return fetchOutcome{}, err
		}
	}
	if len(candidates) == 0 {
		return fetchOutcome{definitive: true}, nil
	}

	limit := lrcRedMaxCandidates
	if len(candidates) < limit {
		limit = len(candidates)
	}
	for _, hit := range candidates[:limit] {
		lyrics, fetchErr := s.lrcRedFetch(ctx, hit.ISRC, q)
		if fetchErr != nil {
			return fetchOutcome{}, fetchErr
		}
		if lyrics != nil {
			return fetchOutcome{lyrics: lyrics, definitive: true}, nil
		}
	}
	return fetchOutcome{definitive: true}, nil
}

func (s *Service) lrcRedSearch(ctx context.Context, term string, q query) ([]lrcRedHit, error) {
	endpoint := lrcRedRoot + "/search.json?" + url.Values{"q": {term}}.Encode()
	var response lrcRedSearch
	status, header, err := s.getJSONResponse(ctx, tier1Timeout, endpoint, map[string]string{
		"Accept": "application/json",
	}, &response)
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		s.lrcRedBackoff(retryAfterDuration(header, s.now()))
		return nil, fmt.Errorf("lrc.red answered %d", status)
	}
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return nil, nil
	}

	wantedTitle := normalizeMatch(q.Title)
	wantedText := " " + normalizeMatch(q.Title) + " "
	wantedAlbum := ""
	if q.Album != nil {
		wantedAlbum = normalizeMatch(*q.Album)
	}

	type ranked struct {
		hit          lrcRedHit
		exactTitle   bool
		albumMatch   bool
		durationDiff float64
		index        int
	}
	var rankedHits []ranked
	for index, hit := range response.Hits {
		if !lrcRedISRC.MatchString(hit.ISRC) {
			continue
		}
		if q.Artists != "" && !artistsOverlap(q.Artists, hit.Artist) {
			continue
		}
		hitText := " " + normalizeMatch(hit.Title) + " "
		if versionWordMismatch(wantedText, hitText) {
			continue
		}
		exactTitle := normalizeMatch(cleanTitle(hit.Title)) == wantedTitle
		if !exactTitle {
			if titleSimilarity(wantedTitle, normalizeMatch(cleanTitle(hit.Title))) < lrcRedMinSimilarity {
				continue
			}
		}
		durationDiff := math.MaxFloat64
		if q.Duration != nil && hit.Duration != nil && *hit.Duration > 0 {
			durationDiff = math.Abs(*hit.Duration - *q.Duration)
			if durationDiff > lrcRedLengthSlackSec && !q.Variant {
				continue
			}
		}
		albumMatch := false
		if wantedAlbum != "" && hit.Album != nil {
			albumMatch = titleSimilarity(wantedAlbum, normalizeMatch(*hit.Album)) >= 0.8
		}
		rankedHits = append(rankedHits, ranked{
			hit: hit, exactTitle: exactTitle, albumMatch: albumMatch,
			durationDiff: durationDiff, index: index,
		})
	}
	sort.SliceStable(rankedHits, func(i, j int) bool {
		a, b := rankedHits[i], rankedHits[j]
		if a.exactTitle != b.exactTitle {
			return a.exactTitle
		}
		if a.hit.ByModel != b.hit.ByModel {
			return !a.hit.ByModel
		}
		if a.albumMatch != b.albumMatch {
			return a.albumMatch
		}
		if a.durationDiff != b.durationDiff {
			return a.durationDiff < b.durationDiff
		}
		return a.index < b.index
	})
	out := make([]lrcRedHit, len(rankedHits))
	for i := range rankedHits {
		out[i] = rankedHits[i].hit
	}
	return out, nil
}

func (s *Service) lrcRedFetch(ctx context.Context, isrc string, q query) (*model.Lyrics, error) {
	ttml, status, header, err := s.getText(ctx, tier1Timeout, lrcRedRoot+"/s/"+isrc+".ttml", map[string]string{
		"Accept": "application/ttml+xml, text/xml;q=0.9, */*;q=0.5",
	})
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		s.lrcRedBackoff(retryAfterDuration(header, s.now()))
		return nil, fmt.Errorf("lrc.red answered %d", status)
	}
	if err != nil {
		return nil, err
	}
	if ttml != "" {
		if lyrics := lyricsFromLines("lrc.red", parseTTML(ttml)); lyrics != nil {
			return s.lrcRedApply(q, lyrics, ttml), nil
		}
	}

	lrc, status, header, err := s.getText(ctx, tier1Timeout, lrcRedRoot+"/s/"+isrc+".lrc", map[string]string{
		"Accept": "text/plain, */*;q=0.5",
	})
	if status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable {
		s.lrcRedBackoff(retryAfterDuration(header, s.now()))
		return nil, fmt.Errorf("lrc.red answered %d", status)
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(lrc) == "" {
		return nil, nil
	}
	lyrics := lyricsFromLines("lrc.red", parseLRC(lrc))
	if lyrics == nil {
		return nil, nil
	}
	return s.lrcRedApply(q, lyrics, ""), nil
}

func (s *Service) lrcRedApply(q query, lyrics *model.Lyrics, ttml string) *model.Lyrics {
	about := candidate{title: q.Title, artists: q.Artists}
	if q.Duration != nil {
		about.duration, about.known = *q.Duration, true
	}
	if ttml != "" {
		if dur, ok := ttmlDuration(ttml); ok {
			about.duration, about.known = dur, true
		}
	}
	_, how, matched := pick(q, []candidate{about}, func(value candidate) candidate { return value })
	if matched {
		return how.apply(lyrics)
	}
	if q.Variant {
		return timing{unsynced: true}.apply(lyrics)
	}
	return nil
}

func firstArtist(artists string) string {
	artists = strings.TrimSpace(artists)
	if artists == "" {
		return ""
	}
	for _, separator := range []string{",", ";", " & ", " feat. ", " feat ", " ft. ", " ft ", " / "} {
		if index := strings.Index(strings.ToLower(artists), strings.ToLower(separator)); index > 0 {
			return strings.TrimSpace(artists[:index])
		}
	}
	return artists
}

func versionWordMismatch(wanted, got string) bool {
	for _, word := range lrcRedVersionWords {
		needle := " " + word + " "
		if strings.Contains(wanted, needle) != strings.Contains(got, needle) {
			return true
		}
	}
	return false
}

// titleSimilarity is a Dice coefficient over letter/digit bigrams of already
// normalized titles. Exact equals score 1; Valen's lrc.red gate is 0.72.
func titleSimilarity(a, b string) float64 {
	if a == b {
		return 1
	}
	if a == "" || b == "" {
		return 0
	}
	aGrams, bGrams := bigrams(a), bigrams(b)
	aCount, bCount := 0, 0
	for _, count := range aGrams {
		aCount += count
	}
	for _, count := range bGrams {
		bCount += count
	}
	if aCount == 0 || bCount == 0 {
		return 0
	}
	overlap := 0
	for gram, count := range aGrams {
		if other := bGrams[gram]; other < count {
			overlap += other
		} else {
			overlap += count
		}
	}
	return 2 * float64(overlap) / float64(aCount+bCount)
}

func bigrams(value string) map[string]int {
	runes := []rune(value)
	if len(runes) < 2 {
		return map[string]int{value: 1}
	}
	out := make(map[string]int, len(runes)-1)
	for i := 0; i < len(runes)-1; i++ {
		out[string(runes[i:i+2])]++
	}
	return out
}
