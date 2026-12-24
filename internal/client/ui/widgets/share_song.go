package widgets

import (
	"context"
	"image"
	"math"
	"math/rand/v2"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"

	"github.com/ryoku-dev/ryotunes/internal/client/conn"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/share"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// shareSong is the song on the share screen: what its card says, its cover,
// its sound and the parts worth sharing. Only the window's goroutine touches
// it, but for what mu guards.
type shareSong struct {
	track  model.Track
	song   look.CardSong
	earned look.CardRarity
	// now is where the song was playing when the screen opened, or -1
	now float64
	// untimed says the lyric has no times, so it runs from wherever the
	// card starts
	untimed bool
	// marks are the starts of the parts worth sharing, in seconds
	marks []float64
	// loudest says marks came from the sound, for a song with no chorus found
	loudest bool

	cover         image.Image
	art           *look.CardArt
	foils         []paint.ImageOp
	artIn, lyrics bool

	// soundIn closes once the song's sound is known, or known to be missing
	soundIn chan struct{}
	mu      sync.Mutex
	sound   *share.Sound
	uses    int
}

// wake runs fn in the window's next frame and asks for one.
func wake(e *env.Env, fn func()) {
	act.Dispatch(fn)
	e.Go(func(context.Context) {})
}

// openShareSong starts reading everything the screen shows of track; each
// part turns up on its own, and changed runs in a frame when one does.
func openShareSong(e *env.Env, track model.Track, changed func()) *shareSong {
	title, artists := splitFeature(track.Title, track.Artists)
	s := &shareSong{
		track: track, now: -1, uses: 1, soundIn: make(chan struct{}),
		// every card gets its own number, as a printed card would
		song: look.CardSong{Title: title, Artists: artists, Serial: rand.IntN(9999) + 1},
	}
	playback := e.Store.Snapshot().Playback
	if playback.Now != nil && playback.Now.VideoID == track.VideoID {
		s.now, s.song.Duration = e.Store.PositionAt(time.Now()), playback.Duration
	}
	if s.song.Duration == 0 && track.Duration != nil {
		s.song.Duration = parseClock(*track.Duration)
	}
	e.Go(func(ctx context.Context) {
		var cover image.Image
		if track.Thumbnail != nil && *track.Thumbnail != "" && e.Art != nil {
			loadCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			if img, err := e.Art.Fetch(loadCtx, *track.Thumbnail, 1024); err == nil {
				cover = img
			}
			cancel()
		}
		art := look.NewCardArt(cover)
		foils := make([]paint.ImageOp, len(look.CardRarities))
		for i, rarity := range look.CardRarities {
			foils[i] = look.CardFinish(art, rarity)
		}
		act.Dispatch(func() {
			s.cover, s.art, s.foils, s.artIn = cover, art, foils, true
			changed()
		})
	})
	params := protocol.LyricsParams{VideoID: track.VideoID, Title: track.Title, Artists: track.Artists, Album: track.Album}
	if duration := s.song.Duration; duration > 0 {
		params.Duration = &duration
	}
	act.Call[*model.Lyrics](e, protocol.MethodGetLyrics, params, func(document *model.Lyrics, err error) {
		s.lyrics = true
		if err == nil && document != nil && !document.Instrumental {
			s.untimed = !document.Synced
			s.song.Lines = cardLines(document, 0)
			if !s.untimed {
				s.marks = choruses(s.song.Lines)
			}
		}
		changed()
	})
	// the rarity is earned by plays in the last 30 days, which is all the
	// play ledger keeps
	act.Call[model.PlayCounts](e, protocol.MethodPlayCounts, protocol.Null{}, func(counts model.PlayCounts, err error) {
		if err == nil {
			s.song.Plays = counts[track.VideoID]
			s.earned = look.RarityOf(s.song.Plays)
			changed()
		}
	})
	e.Go(func(ctx context.Context) { s.openSound(ctx, e, changed) })
	return s
}

// openSound asks the daemon where the song's sound is and starts reading
// it. A song whose source gives none keeps a silent card.
func (s *shareSong) openSound(ctx context.Context, e *env.Env, changed func()) {
	defer close(s.soundIn)
	if e.Conn == nil {
		return
	}
	params := protocol.PrefetchStreamParams{VideoID: s.track.VideoID, Title: s.track.Title, Artists: s.track.Artists}
	if s.track.IsUpload {
		params.IsUpload = &s.track.IsUpload
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	stream, err := conn.Do[protocol.PrefetchStreamParams, model.Stream](ctx, e.Conn, protocol.MethodGetStream, params)
	if err != nil || stream.URL == "" || stream.IsLive {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uses == 0 {
		return
	}
	if sound, err := share.OpenSound(share.Stream{URL: stream.URL, Headers: stream.Headers, UserAgent: stream.UserAgent}, func() { wake(e, changed) }); err == nil {
		s.sound = sound
	}
}

// heard is the song's sound once it is known; settled says whether it is.
func (s *shareSong) heard() (sound *share.Sound, settled bool) {
	select {
	case <-s.soundIn:
		return s.sound, true
	default:
		return nil, false
	}
}

// hold keeps the sound for one more use, such as a video being made after
// the screen closed; every use ends in a release.
func (s *shareSong) hold() {
	s.mu.Lock()
	s.uses++
	s.mu.Unlock()
}

func (s *shareSong) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uses--; s.uses == 0 {
		s.sound.Close()
	}
}

// from is the card's song starting at start and running for length.
func (s *shareSong) from(start float64, length time.Duration) look.CardSong {
	song := s.song
	song.Position, song.Length = start, length
	if s.untimed {
		song.Lines = append([]look.CardLine(nil), song.Lines...)
		for i := range song.Lines {
			song.Lines[i].Start += start
		}
	}
	return song
}

// seconds is how long the song is, as far as anyone knows.
func (s *shareSong) seconds() float64 {
	if s.song.Duration > 0 {
		return s.song.Duration
	}
	sound, _ := s.heard()
	return sound.Seconds()
}

// firstStart is where the card starts before anyone chose: at the line
// playing now, so the sound goes on where it was; else at the chorus.
func (s *shareSong) firstStart() float64 {
	if s.now > 0 {
		if at := nowLine(s.song.Lines, s.now+shareLeadIn); !s.untimed && at >= 0 && s.now-s.song.Lines[at].Start < 4 {
			return max(s.song.Lines[at].Start-shareLeadIn, 0)
		}
		return s.now
	}
	if len(s.marks) > 0 {
		return s.marks[0]
	}
	return 0
}

// snap moves a start let go close to a line to just before that line.
func (s *shareSong) snap(start float64) float64 {
	if s.untimed {
		return start
	}
	best, near := start, .8
	for _, line := range s.song.Lines {
		if at := max(line.Start-shareLeadIn, 0); math.Abs(at-start) < near {
			best, near = at, math.Abs(at-start)
		}
	}
	return best
}

// shareLeadIn is how long before a line a card starts, so its first word is
// not cut.
const shareLeadIn = .6

// choruses finds the parts of a lyric that come back: runs of at least two
// lines sung more than once, each start at least twelve seconds after the
// one before.
func choruses(lines []look.CardLine) []float64 {
	const most, apart = 6, 12
	key := func(text string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, text)
	}
	times := map[string]int{}
	for _, line := range lines {
		times[key(line.Text)]++
	}
	var out []float64
	for i := 0; i < len(lines); i++ {
		end := i
		for end < len(lines) && times[key(lines[end].Text)] > 1 {
			end++
		}
		if end-i < 2 {
			continue
		}
		// a long run is the chorus over and over: mark each time it begins
		for at := i; at < end && len(out) < most; at++ {
			start := max(lines[at].Start-shareLeadIn, 0)
			if key(lines[at].Text) == key(lines[i].Text) && (len(out) == 0 || start-out[len(out)-1] >= apart) {
				out = append(out, start)
			}
		}
		i = end
	}
	return out
}

// loudest finds the three loudest stretches of a song that has no chorus to
// go by, from its level a second at a time.
func loudest(level func(at float64) (float32, bool), seconds float64) []float64 {
	const span, step, apart = 8, 2, 20
	type part struct{ at, loud float64 }
	var parts []part
	for at := 0.0; at+span < seconds; at += step {
		sum := 0.0
		for i := range 4 * span {
			v, _ := level(at + float64(i)/4)
			sum += float64(v)
		}
		parts = append(parts, part{at, sum})
	}
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].loud > parts[j].loud })
	var out []float64
	for _, p := range parts {
		clear := true
		for _, at := range out {
			clear = clear && math.Abs(at-p.at) >= apart
		}
		if clear && len(out) < 3 {
			out = append(out, p.at)
		}
	}
	sort.Float64s(out)
	return out
}

// cardLines are the lyric's lines as a card sings them, in seconds into
// the song. A lyric with no times gets four seconds a line from the
// start, which is the best a card can do without them.
func cardLines(document *model.Lyrics, position float64) []look.CardLine {
	var lines []look.CardLine
	for _, line := range document.Lines {
		text := strings.TrimSpace(line.Text)
		if text == "" || strings.HasPrefix(text, "♪") {
			continue
		}
		card := look.CardLine{Text: text, Start: position + .5 + 4*float64(len(lines))}
		if document.Synced && line.TimeMS != nil {
			card.Start = float64(*line.TimeMS) / 1000
			if line.EndTimeMS != nil {
				card.End = float64(*line.EndTimeMS) / 1000
			}
			for _, word := range line.Words {
				card.Words = append(card.Words, look.CardWord{Text: word.Text, Start: float64(word.StartMS) / 1000, End: float64(word.EndMS) / 1000})
			}
		}
		lines = append(lines, card)
	}
	return lines
}

// nowLine is the line sung at position, or -1 before the first.
func nowLine(lines []look.CardLine, position float64) int {
	at := -1
	for i, line := range lines {
		if line.Start <= position {
			at = i
		}
	}
	return at
}

// featured finds "(feat. X)" in a title.
var featured = regexp.MustCompile(`(?i)\s*[(\[](?:feat\.?|ft\.?|featuring)\s+([^)\]]+)[)\]]`)

// guestSplit parts the names in "X, Y & Z".
var guestSplit = regexp.MustCompile(`\s*(?:,|&|\band\b)\s*`)

// splitFeature moves a featured artist from the title to the artists, so
// a card's title is the song's own name and does not wrap on the credit.
func splitFeature(title, artists string) (string, string) {
	title, artists = strings.TrimSpace(title), strings.TrimSpace(artists)
	match := featured.FindStringSubmatch(title)
	if match == nil {
		return title, artists
	}
	title = strings.TrimSpace(strings.Replace(title, match[0], "", 1))
	guest, known := strings.TrimSpace(match[1]), strings.ToLower(artists)
	for _, name := range guestSplit.Split(strings.ToLower(guest), -1) {
		if !strings.Contains(known, name) {
			return title, artists + ", " + guest
		}
	}
	return title, artists
}

// clockText is seconds as m:ss.
func clockText(seconds float64) string {
	s := max(int(seconds), 0)
	return strconv.Itoa(s/60) + ":" + strconv.Itoa(s%60/10) + strconv.Itoa(s%10)
}

// parseClock reads a track's length as m:ss or h:mm:ss, in seconds.
func parseClock(value string) float64 {
	total := 0.0
	for _, part := range strings.Split(strings.TrimSpace(value), ":") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return 0
		}
		total = total*60 + float64(n)
	}
	return total
}

func names[T any](values []T, name func(T) string) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = name(value)
	}
	return out
}

func shortPath(path string) string {
	if at := strings.Index(path, "/Pictures/"); at >= 0 {
		return path[at+1:]
	}
	return path
}

type recorded struct {
	call op.CallOp
	dims layout.Dimensions
}

func record(gtx layout.Context, w layout.Widget) recorded {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	return recorded{macro.Stop(), dims}
}
