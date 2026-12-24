package webplayer

import (
	"errors"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

// playing returns an engine without a Chromium whose song uri has started.
func playing(t *testing.T, uri string) *Engine {
	t.Helper()
	e := New(Options{Profile: t.TempDir()})
	t.Cleanup(e.Close)
	e.current, e.idle = &song{uri: uri, since: time.Now()}, false
	e.say(pageMessage{URI: uri, Asked: uri, Mine: true, Duration: 200})
	expect(t, e, player.FileLoaded, player.Duration, player.Position)
	return e
}

func (e *Engine) say(m pageMessage) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onStateLocked(m)
}

func expect(t *testing.T, e *Engine, kinds ...player.EventKind) {
	t.Helper()
	var got []player.EventKind
	for len(e.events) > 0 {
		got = append(got, (<-e.events).Kind)
	}
	if len(got) != len(kinds) {
		t.Fatalf("events %v, want %v", got, kinds)
	}
	for i := range got {
		if got[i] != kinds[i] {
			t.Fatalf("events %v, want %v", got, kinds)
		}
	}
}

func TestSongBeforeIsNotMistakenForTheNewOne(t *testing.T) {
	e := playing(t, "a")
	e.current = &song{uri: "b", since: time.Now()}
	// taking playback over from a phone reports the phone's song first
	e.say(pageMessage{URI: "z", Position: 30, Duration: 200})
	e.say(pageMessage{URI: "z", Asked: "b", Before: "z", Position: 30, Duration: 200})
	expect(t, e)
	// Spotify may start a regional copy under another id
	e.say(pageMessage{URI: "b2", Asked: "b", Before: "z", Mine: true, Duration: 100})
	expect(t, e, player.FileLoaded, player.Duration, player.Position)
	e.say(pageMessage{URI: "b2", Asked: "b", Before: "z", Position: 1, Duration: 100})
	expect(t, e)
}

func TestSongEndsOnce(t *testing.T) {
	for name, end := range map[string]pageMessage{
		"stops at the end":       {URI: "a", Position: 0, Paused: true, Duration: 200},
		"Spotify plays its own":  {URI: "z", Position: 0, Duration: 90},
		"its own song is paused": {URI: "z", Position: 0, Paused: true, Duration: 90},
	} {
		t.Run(name, func(t *testing.T) {
			e := playing(t, "a")
			e.say(pageMessage{URI: "a", Position: 199, Duration: 200})
			e.say(end)
			e.say(end)
			expect(t, e, player.EndOfFile)
		})
	}
}

// Spotify answers fast skipping with a rate limit on licences, and its page then
// skips on by itself. That must not read as the end of the song.
func TestSongSkippedBySpotifyIsNotTheEnd(t *testing.T) {
	for _, limited := range []bool{false, true} {
		e := playing(t, "a")
		if limited {
			e.limitedAt = time.Now()
		}
		e.next = "b"
		s := e.current
		e.say(pageMessage{URI: "a", Position: 60, Duration: 200})
		e.say(pageMessage{URI: "z", Duration: 90})
		expect(t, e)
		e.say(pageMessage{URI: "y", Asked: "a", Duration: 90})
		if e.current != s || s.started || e.Position() < 59 || e.Position() > 61 {
			t.Fatalf("limited %v: current %+v", limited, e.current)
		}
	}
}

// The queue takes a lined up song for started once the one before it ended.
func TestLinedUpSongIsStartedWhenThePageDoesNot(t *testing.T) {
	e := playing(t, "a")
	e.next = "b"
	e.say(pageMessage{URI: "a", Position: 199, Duration: 200})
	e.say(pageMessage{URI: "z", Duration: 90})
	expect(t, e, player.EndOfFile, player.Loading)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current == nil || e.current.uri != "b" || e.next != "" {
		t.Fatalf("current %+v, next %q", e.current, e.next)
	}
}

func TestLinedUpSongFollowsWithoutAReload(t *testing.T) {
	e := playing(t, "a")
	e.next = "b"
	e.say(pageMessage{URI: "a", Position: 199, Duration: 200})
	e.say(pageMessage{URI: "b", Mine: true, Duration: 90})
	expect(t, e, player.EndOfFile, player.FileLoaded, player.Duration, player.Position)
	if e.current.uri != "b" || !e.current.started || e.next != "" {
		t.Fatalf("current %+v, next %q", e.current, e.next)
	}
}

func TestLateStatesDoNotUndoPlayAndPause(t *testing.T) {
	e := playing(t, "a")
	_ = e.Pause()
	e.say(pageMessage{URI: "a", Position: 10, Duration: 200})
	if !e.Paused() {
		t.Fatal("a late state undid Pause")
	}
	_ = e.Play()
	e.say(pageMessage{URI: "a", Position: 10, Duration: 200, Paused: true})
	if e.Paused() {
		t.Fatal("a late state undid Play")
	}
	expect(t, e, player.PauseChanged, player.PauseChanged, player.Loading)
	e.toggledAt = time.Now().Add(-time.Minute)
	e.say(pageMessage{URI: "a", Position: 10, Duration: 200, Paused: true})
	if !e.Paused() {
		t.Fatal("a pause from the Spotify app was ignored")
	}
}

func TestAnotherDeviceTakesOver(t *testing.T) {
	e := playing(t, "a")
	e.say(pageMessage{URI: "a", Position: 60, Duration: 200})
	// the phone's song is not the end of ours, and Play brings ours back
	e.say(pageMessage{URI: "z", Position: 5, Duration: 90, Away: true})
	expect(t, e, player.PauseChanged)
	if !e.Paused() || e.current == nil || e.current.started || e.Position() < 59 {
		t.Fatalf("paused %v, current %+v", e.Paused(), e.current)
	}
}

func TestStuckSongIsRestartedWhereItWas(t *testing.T) {
	e := playing(t, "a")
	e.say(pageMessage{URI: "a", Position: 60, Duration: 200, Buffering: true})
	now := time.Now()
	e.check(now.Add(stallLimit - time.Second))
	if e.current.tries != 0 {
		t.Fatal("restarted a song that may still recover")
	}
	e.check(now.Add(stallLimit + time.Second))
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current == nil || e.current.tries != 1 || e.current.position != 60 {
		t.Fatalf("current %+v", e.current)
	}
}

// A song that breaks off again and again near its end must run out of tries.
func TestTriesComeBackOnlyAfterRealPlay(t *testing.T) {
	e := playing(t, "a")
	e.current.tries = 2
	e.say(pageMessage{URI: "a", Position: 150, Duration: 200})
	if e.current.tries != 2 {
		t.Fatal("a late position is not a long play")
	}
	e.current.since = time.Now().Add(-time.Minute)
	e.say(pageMessage{URI: "a", Position: 151, Duration: 200})
	if e.current.tries != 0 {
		t.Fatal("a minute of play should earn the tries back")
	}
}

func TestVerdict(t *testing.T) {
	e := New(Options{Profile: t.TempDir()})
	defer e.Close()
	var hold *provider.HoldError
	if _, final := e.verdictLocked(errBrowserGone, 1); final {
		t.Fatal("gave up after one crash")
	}
	if err, final := e.verdictLocked(errBrowserGone, maxRecoveries+1); !final || !errors.Is(err, provider.ErrOffline) {
		t.Fatalf("repeated crashes: %v %v", err, final)
	}
	if err, final := e.verdictLocked(errNoSession, 1); !final || !errors.As(err, &hold) {
		t.Fatalf("no session: %v %v", err, final)
	}
	if _, final := e.verdictLocked(errLimited, maxLimited); final {
		t.Fatal("gave up on a rate limit too early")
	}
	if err, final := e.verdictLocked(errLimited, maxLimited+1); !final || !errors.Is(err, errLimited) {
		t.Fatalf("rate limit: %v %v", err, final)
	}
	// one song that never starts is skipped, a second one in a row holds
	if err, final := e.verdictLocked(errNotStarted, 2); !final || !errors.Is(err, provider.ErrUnavailable) {
		t.Fatalf("silent song: %v %v", err, final)
	}
	if err, final := e.verdictLocked(errNotStarted, 2); !final || !errors.As(err, &hold) {
		t.Fatalf("second silent song: %v %v", err, final)
	}
}

// A page that is taken over must find no way out of Spotify and no debugging
// port, and Chromium must keep its sandbox.
func TestBrowserIsSealed(t *testing.T) {
	args := browserArgs("/p", "ua", false)
	want := map[string]bool{"--remote-debugging-pipe": false, "--disable-extensions": false,
		"--host-resolver-rules=" + resolverRules(spotifyHosts): false}
	for _, arg := range args {
		if _, ok := want[arg]; ok {
			want[arg] = true
		}
		for _, bad := range []string{"--no-sandbox", "--remote-debugging-port", "--disable-web-security", "--disable-setuid-sandbox"} {
			if len(arg) >= len(bad) && arg[:len(bad)] == bad {
				t.Errorf("%s must never be used", arg)
			}
		}
	}
	for arg, found := range want {
		if !found {
			t.Errorf("missing %s", arg)
		}
	}
	if rules := resolverRules([]string{"*.spotify.com"}); rules != "MAP * ~NOTFOUND, EXCLUDE *.spotify.com" {
		t.Errorf("rules %q", rules)
	}
}
