package webplayer

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

//go:embed bridge.js
var bridgeSource string

const (
	// PlayerPage is a small page of the real web player: the home page redraws thousands of
	// nodes at every song
	PlayerPage = "https://open.spotify.com/preferences"

	// ForceVar plays every Spotify song here, to test the player on an account
	// that Spotify still gives audio keys to.
	ForceVar = "RYOTUNES_SPOTIFY_WEB"

	setupTimeout = 2 * time.Minute
	readyTimeout = 25 * time.Second
	// startLimit is how long a song may take to begin, and stallLimit how long
	// it may buffer, before the player is restarted at the same second.
	startLimit = 15 * time.Second
	stallLimit = 12 * time.Second
	// maxRecoveries is per song; a song that plays for a while earns them back.
	maxRecoveries = 3
	// maxLimited waits 3, 6, 12 and 24 seconds for Spotify's rate limit to pass.
	maxLimited = 4
	// settle is how long a song waits for a newer choice when songs are being
	// skipped fast: Spotify gives out only so many licences a minute.
	settle      = 500 * time.Millisecond
	defaultIdle = 10 * time.Minute
	watchTick   = 250 * time.Millisecond
)

// Failures only the user or an update can fix: the queue holds and says so.
var (
	errNoBrowser = &provider.HoldError{Message: "Spotify needs Chromium to play this. Install the chromium package, then press play."}
	errNoSession = &provider.HoldError{Message: "Spotify did not accept your account in its player. Sign out of Spotify in Ryotunes and sign in again."}
	errBroken    = &provider.HoldError{Message: "Spotify changed its player. Update Ryotunes to play Spotify again."}
	errSilent    = &provider.HoldError{Message: "Spotify's player is not starting songs right now. Press play to try again."}

	errLimited = &provider.HoldError{Message: "Spotify needs a break from changing songs. Wait a minute, then press play."}

	errNotStarted = errors.New("the song did not start")
	errSkipped    = errors.New("Spotify skipped the song")
)

// Options configures an Engine.
type Options struct {
	// Profile is the private directory the player's Chromium lives in.
	Profile string
	Log     *slog.Logger
	// User returns the account that must be playing, or "" when unknown.
	User func() string
	// Handover returns a Spotify address, good for one use, that signs the web
	// player in to the account the app is already signed in to.
	Handover func(ctx context.Context) (string, error)
	// Idle is how long an unused player stays open; zero means ten minutes.
	Idle time.Duration
}

// song is what the engine was asked to play.
type song struct {
	uri string
	// actual is the song Spotify started for uri: it can be a regional copy.
	actual  string
	started bool
	// since is when the song was asked for, then when it started.
	since    time.Time
	stalled  time.Time
	tries    int
	position float64
	at       time.Time
	duration float64
}

// Engine plays Spotify songs in a sealed Chromium. Its methods never wait for
// Chromium: outcomes arrive as player events, the same ones mpv sends.
type Engine struct {
	o      Options
	log    *slog.Logger
	events chan player.Event
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// runMu serializes everything that talks to the page
	runMu sync.Mutex

	mu        sync.Mutex
	b         *browser
	session   string
	ready     chan readiness
	current   *song
	next      string
	paused    bool
	idle      bool
	volume    int
	cadence   time.Duration
	emitted   time.Time
	usedAt    time.Time
	toggledAt time.Time
	watching  bool
	silent    int
	playedAt  time.Time
	limitedAt time.Time
	err       error
	userAgent string
	closed    bool
}

type readiness struct {
	user string
	err  error
}

type pageMessage struct {
	Type      string  `json:"type"`
	User      string  `json:"user"`
	Error     string  `json:"error"`
	URI       string  `json:"uri"`
	Ad        bool    `json:"ad"`
	Paused    bool    `json:"paused"`
	Buffering bool    `json:"buffering"`
	Position  float64 `json:"position"`
	Duration  float64 `json:"duration"`
	// Away means another of the account's devices has taken over playback.
	Away bool `json:"away"`
	// Asked is the song play was last called for, and Before what the page
	// played at that moment: it is still reported for a while.
	Asked  string `json:"asked"`
	Before string `json:"before"`
	// Mine is false for a song Spotify went on with by itself.
	Mine bool `json:"mine"`
}

// New returns an engine that starts nothing until it is needed.
func New(o Options) *Engine {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Idle <= 0 {
		o.Idle = defaultIdle
	}
	if o.User == nil {
		o.User = func() string { return "" }
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Engine{
		o: o, log: o.Log, events: make(chan player.Event, 256),
		ctx: ctx, cancel: cancel, idle: true, volume: 100, cadence: time.Second,
	}
}

// StreamFor is the stream that makes a Player hand uri to the web player.
func StreamFor(uri string) model.Stream {
	return model.Stream{URL: model.SpotifyWebScheme + uri, Codec: "aac"}
}

// Stream returns the stream for uri, or why this player cannot play it. The
// reason is given once, so asking again lets the user try again.
func (e *Engine) Stream(uri string) (model.Stream, error) {
	if findBrowser() == "" {
		return model.Stream{}, errNoBrowser
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.err; err != nil {
		e.err = nil
		return model.Stream{}, err
	}
	return StreamFor(uri), nil
}

// Warm opens the player ahead of its first song, so that song starts at once.
func (e *Engine) Warm() {
	e.mu.Lock()
	e.usedAt = time.Now()
	running := e.b != nil
	e.mu.Unlock()
	if running {
		return
	}
	e.closeWhenUnused()
	e.async(func(ctx context.Context) {
		if err := e.ensure(ctx); err != nil && ctx.Err() == nil {
			e.log.Info("Spotify player could not be prepared", "error", err)
		}
	})
}

// Load implements queue.Transport.
func (e *Engine) Load(_ context.Context, s model.Stream, startAt float64, paused bool) error {
	if startAt < 0 || math.IsNaN(startAt) || math.IsInf(startAt, 0) {
		startAt = 0
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return errBrowserGone
	}
	now := time.Now()
	target := &song{uri: strings.TrimPrefix(s.URL, model.SpotifyWebScheme), position: startAt, at: now}
	e.current, e.next = target, ""
	e.idle, e.err, e.usedAt = false, nil, now
	e.setPausedLocked(paused)
	e.mu.Unlock()
	if paused {
		// opening Chromium for a paused song would cost memory for nothing
		return nil
	}
	e.watch()
	e.async(func(ctx context.Context) { e.begin(ctx, target) })
	return nil
}

// begin plays target from its position, unless another song replaced it.
func (e *Engine) begin(ctx context.Context, target *song) {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	if !e.wants(target) {
		return
	}
	err := e.ensureLocked(ctx)
	if err == nil && time.Since(e.playedAt) < 2*settle {
		time.Sleep(settle)
	}
	e.playedAt = time.Now()
	if err == nil && e.wants(target) {
		e.mu.Lock()
		if target.started || !target.since.IsZero() {
			// Play got here before a retry that was still waiting
			e.mu.Unlock()
			return
		}
		target.actual, target.since, target.stalled = "", time.Now(), time.Time{}
		position := target.position
		e.mu.Unlock()
		err = e.eval(ctx, "ryotunes.play(%s,%s)", target.uri, position)
	}
	if err != nil && ctx.Err() == nil {
		e.recover(target, err)
	}
}

func (e *Engine) wants(target *song) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.current == target && !e.paused && !e.closed
}

// recover picks target up at the second it stopped, in a new Chromium unless
// the page itself is fine. Only a song that keeps failing is reported.
func (e *Engine) recover(target *song, cause error) {
	e.mu.Lock()
	if e.current != target || e.closed {
		e.mu.Unlock()
		return
	}
	target.position, target.at = e.positionLocked(), time.Now()
	target.started, target.since = false, time.Time{}
	target.tries++
	tries, position := target.tries, target.position
	why, final := e.verdictLocked(cause, tries)
	if final {
		e.err, e.idle, e.current, e.next, e.usedAt = why, true, nil, "", time.Now()
	}
	e.mu.Unlock()
	if final {
		e.log.Warn("Spotify player gave up on a song", "track_id", target.uri, "error", cause)
		e.emit(player.Event{Kind: player.Error, Message: "Spotify's player could not play this"})
		e.pausePage()
		return
	}
	e.emit(player.Event{Kind: player.Loading})
	wait := time.Duration(tries-1) * 2 * time.Second
	if errors.Is(cause, errLimited) {
		wait = 3 * time.Second << (tries - 1)
	}
	e.log.Info("picking a Spotify song up again", "track_id", target.uri, "position", position, "try", tries, "wait", wait, "cause", cause)
	e.async(func(ctx context.Context) {
		e.runMu.Lock()
		if errors.Is(cause, errLimited) || errors.Is(cause, errSkipped) {
			// left alone it would skip on, and spend the limit on songs nobody asked for
			_ = e.eval(ctx, "ryotunes.pause()")
		} else {
			e.shutdown()
		}
		e.runMu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		e.begin(ctx, target)
	})
}

// verdictLocked decides whether a failed song is worth another try, and what
// the queue is told when it is not: hold, wait for the network, or skip it.
func (e *Engine) verdictLocked(cause error, tries int) (error, bool) {
	var hold *provider.HoldError
	switch {
	case errors.Is(cause, errLimited) && tries <= maxLimited:
		return nil, false
	case errors.As(cause, &hold), errors.Is(cause, provider.ErrSignInRequired), errors.Is(cause, provider.ErrNotPremium):
		return cause, true
	case (errors.Is(cause, errNotStarted) || errors.Is(cause, errSkipped)) && tries > 1:
		// the player works and this song does not. Twice in a row is no
		// longer about the songs, and must not skip through the queue.
		if e.silent++; e.silent > 1 {
			return errSilent, true
		}
		return fmt.Errorf("%w: %w", provider.ErrUnavailable, cause), true
	case tries > maxRecoveries:
		return fmt.Errorf("%w: %w", provider.ErrOffline, cause), true
	}
	return nil, false
}

// Prefetch lines uri up behind the current song. Spotify's player loads it
// before the current one ends, so there is no gap between them.
func (e *Engine) Prefetch(s model.Stream) bool {
	uri := strings.TrimPrefix(s.URL, model.SpotifyWebScheme)
	e.mu.Lock()
	target := e.current
	if target == nil || target.uri == uri {
		e.mu.Unlock()
		return false
	}
	e.next = uri
	e.mu.Unlock()
	e.async(func(ctx context.Context) { e.lineUp(ctx, target) })
	return true
}

// ClearLookahead drops the song lined up behind the current one.
func (e *Engine) ClearLookahead() {
	e.mu.Lock()
	target, had := e.current, e.next != ""
	e.next = ""
	e.mu.Unlock()
	if had && target != nil {
		e.async(func(ctx context.Context) { e.lineUp(ctx, target) })
	}
}

// lineUp makes the page's own queue match e.next, once target is playing.
func (e *Engine) lineUp(ctx context.Context, target *song) {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	e.mu.Lock()
	next, ok := e.next, e.current == target && target.started && e.b != nil
	e.mu.Unlock()
	if !ok {
		return
	}
	if err := e.eval(ctx, "ryotunes.next(%s)", next); err != nil {
		e.log.Debug("Spotify player lookahead failed", "error", err)
	}
}

// Play resumes the current song, reopening a player that closed while paused.
func (e *Engine) Play() error {
	e.mu.Lock()
	target := e.current
	if target == nil || !e.paused {
		e.mu.Unlock()
		return nil
	}
	e.usedAt = time.Now()
	e.toggledAt = e.usedAt
	target.at, target.stalled = e.usedAt, time.Time{}
	e.setPausedLocked(false)
	open := e.b != nil && target.started
	if !open {
		target.since = time.Time{}
		e.emit(player.Event{Kind: player.Loading})
	}
	e.mu.Unlock()
	e.watch()
	e.async(func(ctx context.Context) {
		if !open {
			e.begin(ctx, target)
			return
		}
		e.command(ctx, target, "ryotunes.resume()")
	})
	return nil
}

// Pause pauses the current song.
func (e *Engine) Pause() error {
	e.mu.Lock()
	target := e.current
	if target == nil || e.paused {
		e.mu.Unlock()
		return nil
	}
	target.position, target.at = e.positionLocked(), time.Now()
	e.usedAt = time.Now()
	e.toggledAt = e.usedAt
	e.setPausedLocked(true)
	e.mu.Unlock()
	e.pausePage()
	return nil
}

// TogglePause toggles between Play and Pause.
func (e *Engine) TogglePause() error {
	if e.Paused() {
		return e.Play()
	}
	return e.Pause()
}

// Stop ends playback and forgets the song. The player stays open for a while.
func (e *Engine) Stop() error {
	e.mu.Lock()
	had := e.current != nil
	e.current, e.next, e.idle, e.usedAt = nil, "", true, time.Now()
	e.mu.Unlock()
	if had {
		e.pausePage()
		e.emit(player.Event{Kind: player.Idle})
	}
	return nil
}

func (e *Engine) pausePage() {
	e.async(func(ctx context.Context) {
		e.runMu.Lock()
		defer e.runMu.Unlock()
		e.mu.Lock()
		silent := e.current == nil || e.paused
		e.mu.Unlock()
		if silent {
			_ = e.eval(ctx, "ryotunes.pause()")
		}
	})
}

// Seek moves the current song to position seconds.
func (e *Engine) Seek(position float64) error {
	if position < 0 || math.IsNaN(position) || math.IsInf(position, 0) {
		return errors.New("Seek position must be a non-negative finite number.")
	}
	e.mu.Lock()
	target := e.current
	if target == nil {
		e.mu.Unlock()
		return nil
	}
	target.position, target.at = position, time.Now()
	started := target.started
	e.mu.Unlock()
	if !started {
		// the load under way starts from the new position
		return nil
	}
	e.async(func(ctx context.Context) { e.command(ctx, target, "ryotunes.seek(%s)", position) })
	return nil
}

// SetVolume sets the output volume from a percentage in the range 0-100.
func (e *Engine) SetVolume(percent int) error {
	e.mu.Lock()
	e.volume = min(max(percent, 0), 100)
	e.mu.Unlock()
	e.async(func(ctx context.Context) {
		e.runMu.Lock()
		defer e.runMu.Unlock()
		_ = e.applyVolume(ctx)
	})
	return nil
}

func (e *Engine) applyVolume(ctx context.Context) error {
	e.mu.Lock()
	// Spotify's volume is cubic like mpv's, so one curve serves both players
	level := player.PerceptualVolume(e.volume) / 100
	e.mu.Unlock()
	return e.eval(ctx, "ryotunes.volume(%s)", level)
}

// SetLoudness implements queue.Transport. Spotify's player levels songs itself.
func (e *Engine) SetLoudness(*float64) {}

// command runs one page call for target and restarts the player if it fails.
func (e *Engine) command(ctx context.Context, target *song, format string, args ...any) {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	if err := e.eval(ctx, format, args...); err != nil && ctx.Err() == nil && e.wants(target) {
		e.recover(target, err)
	}
}

// Position returns the current position in seconds.
func (e *Engine) Position() float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.positionLocked()
}

func (e *Engine) positionLocked() float64 {
	s := e.current
	if s == nil {
		return 0
	}
	position := s.position
	if s.started && !e.paused && s.stalled.IsZero() {
		position += time.Since(s.at).Seconds()
	}
	if s.duration > 0 {
		position = min(position, s.duration)
	}
	return position
}

// Duration returns the length of the current song in seconds.
func (e *Engine) Duration() float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.current == nil {
		return 0
	}
	return e.current.duration
}

// Paused reports whether playback is paused.
func (e *Engine) Paused() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.paused }

// Idle reports whether there is no song.
func (e *Engine) Idle() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.idle }

// Events returns the engine's events; the channel closes with the engine.
func (e *Engine) Events() <-chan player.Event { return e.events }

// SetPositionCadence changes the interval between position events.
func (e *Engine) SetPositionCadence(cadence time.Duration) {
	e.mu.Lock()
	e.cadence = cadence
	e.mu.Unlock()
}

// Forget closes the player and deletes its profile, web session included.
func (e *Engine) Forget() error {
	_ = e.Stop()
	e.runMu.Lock()
	defer e.runMu.Unlock()
	e.shutdown()
	return os.RemoveAll(e.o.Profile)
}

// Close ends the player and its events.
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.mu.Unlock()
	e.cancel()
	e.wg.Wait()
	e.runMu.Lock()
	e.shutdown()
	e.runMu.Unlock()
	close(e.events)
}

func (e *Engine) async(do func(ctx context.Context)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		do(e.ctx)
	}()
}

func (e *Engine) setPausedLocked(paused bool) {
	if e.paused == paused {
		return
	}
	e.paused = paused
	e.emit(player.Event{Kind: player.PauseChanged, Paused: paused})
}

func (e *Engine) emit(event player.Event) {
	select {
	case e.events <- event:
	default:
		e.log.Warn("dropping Spotify player event", "kind", event.Kind)
	}
}

// watch sends positions while a song plays and restarts a player that stopped
// making progress. It ends when nothing plays, so a quiet app never wakes up.
func (e *Engine) watch() {
	e.mu.Lock()
	running := e.watching
	e.watching = true
	e.mu.Unlock()
	if running {
		return
	}
	e.async(func(ctx context.Context) {
		tick := time.NewTicker(watchTick)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if !e.check(time.Now()) {
				e.closeWhenUnused()
				return
			}
		}
	})
}

// check is one look at the playing song. It reports false once nothing plays.
func (e *Engine) check(now time.Time) bool {
	e.mu.Lock()
	s := e.current
	if s == nil || e.paused {
		e.watching = false
		e.mu.Unlock()
		return false
	}
	e.usedAt = now
	var stuck error
	switch {
	case !s.started && !s.since.IsZero() && now.Sub(s.since) > startLimit:
		stuck = errNotStarted
	case s.started && !s.stalled.IsZero() && now.Sub(s.stalled) > stallLimit:
		stuck = errors.New("the song stopped loading")
	case s.started && now.Sub(e.emitted) >= e.cadence-watchTick/2:
		e.emitted = now
		e.emit(player.Event{Kind: player.Position, Position: e.positionLocked()})
	}
	e.mu.Unlock()
	if stuck != nil {
		e.recover(s, stuck)
	}
	return true
}

// closeWhenUnused gives Chromium's memory back once nothing played for a while.
func (e *Engine) closeWhenUnused() {
	time.AfterFunc(e.o.Idle, func() {
		e.async(func(context.Context) {
			e.runMu.Lock()
			defer e.runMu.Unlock()
			e.mu.Lock()
			playing := e.current != nil && !e.paused
			unused := e.b != nil && !playing && time.Since(e.usedAt) >= e.o.Idle
			e.mu.Unlock()
			if unused {
				e.log.Info("closing the unused Spotify player")
				e.shutdown()
			}
		})
	})
}

// ensure opens the player and signs it in, if it is not open already.
func (e *Engine) ensure(ctx context.Context) error {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	return e.ensureLocked(ctx)
}

func (e *Engine) ensureLocked(ctx context.Context) error {
	e.mu.Lock()
	open := e.b != nil
	e.mu.Unlock()
	if open {
		return nil
	}
	err := e.open(ctx)
	if err != nil {
		e.shutdown()
	}
	return err
}

func (e *Engine) open(ctx context.Context) error {
	path := findBrowser()
	if path == "" {
		return errNoBrowser
	}
	if !hasWidevine(e.o.Profile) {
		setup, cancel := context.WithTimeout(ctx, setupTimeout)
		err := fetchWidevine(setup, path, e.o.Profile)
		cancel()
		if err != nil {
			return err
		}
	}
	if e.userAgent == "" {
		e.userAgent = chromeUserAgent(ctx, path)
	}
	var b *browser
	started := make(chan struct{})
	b, err := startBrowser(path, e.o.Profile, e.userAgent, false, func(session, method string, params json.RawMessage) {
		<-started
		e.onBrowserEvent(b, session, method, params)
	})
	if err != nil {
		close(started)
		return err
	}
	ready := make(chan readiness, 4)
	e.mu.Lock()
	e.b, e.ready, e.usedAt = b, ready, time.Now()
	e.mu.Unlock()
	close(started)
	go func() {
		<-b.done
		e.onBrowserExit(b)
	}()

	if err := e.attach(ctx, b); err != nil {
		return err
	}
	if err := e.signIn(ctx, b, ready); err != nil {
		return err
	}
	return e.applyVolume(ctx)
}

func (e *Engine) attach(ctx context.Context, b *browser) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	raw, err := b.call(ctx, "", "Target.getTargets", nil)
	if err != nil {
		return err
	}
	var targets struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfos"`
	}
	if err := json.Unmarshal(raw, &targets); err != nil {
		return err
	}
	for _, target := range targets.TargetInfos {
		if target.Type != "page" {
			continue
		}
		raw, err := b.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true})
		if err != nil {
			return err
		}
		var attached struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal(raw, &attached); err != nil {
			return err
		}
		e.mu.Lock()
		e.session = attached.SessionID
		e.mu.Unlock()
		for _, step := range []struct {
			method string
			params any
		}{
			{"Browser.setDownloadBehavior", map[string]any{"behavior": "deny"}},
			{"Page.enable", nil},
			// only to see Spotify's rate limit: no body is ever kept
			{"Network.enable", map[string]any{"maxTotalBufferSize": 0, "maxResourceBufferSize": 0}},
			{"Inspector.enable", nil},
			{"Runtime.enable", nil},
			// the web player loads no audio on a page it thinks is unfocused
			{"Emulation.setFocusEmulationEnabled", map[string]any{"enabled": true}},
			{"Runtime.addBinding", map[string]any{"name": "ryotunesEmit"}},
			{"Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": bridgeSource}},
		} {
			if _, err := b.call(ctx, attached.SessionID, step.method, step.params); err != nil {
				return fmt.Errorf("prepare Spotify's player: %s: %w", step.method, err)
			}
		}
		return nil
	}
	return errors.New("Chromium opened no page")
}

// signIn loads the player and makes sure it plays as the user's account. A
// profile without a session gets one from the app's own sign-in, the way
// Spotify's desktop app signs a browser in: no password and no browser cookies.
func (e *Engine) signIn(ctx context.Context, b *browser, ready <-chan readiness) error {
	e.mu.Lock()
	session := e.session
	e.mu.Unlock()
	load := func(url string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, readyTimeout)
		defer cancel()
		if _, err := b.call(ctx, session, "Page.navigate", map[string]any{"url": url}); err != nil {
			return "", err
		}
		select {
		case r := <-ready:
			return r.user, r.err
		case <-b.done:
			return "", errBrowserGone
		case <-ctx.Done():
			return "", fmt.Errorf("Spotify's player did not load: %w", ctx.Err())
		}
	}
	want := e.o.User()
	user, err := load(PlayerPage)
	if err != nil || sameUser(user, want) {
		return err
	}
	if e.o.Handover == nil {
		return errNoSession
	}
	if _, err := b.call(ctx, "", "Storage.clearCookies", nil); err != nil {
		return err
	}
	url, err := e.o.Handover(ctx)
	if err != nil {
		return err
	}
	if user, err = load(url); err != nil {
		return err
	}
	if !sameUser(user, want) {
		return errNoSession
	}
	return nil
}

// sameUser reports a signed-in page that is the wanted account.
func sameUser(user, want string) bool {
	user = strings.TrimPrefix(user, "spotify:user:")
	return user != "" && (want == "" || strings.EqualFold(user, want))
}

// shutdown closes Chromium. The caller holds runMu.
func (e *Engine) shutdown() {
	e.mu.Lock()
	b := e.b
	e.b, e.session, e.ready = nil, "", nil
	if e.current != nil {
		e.current.position, e.current.at = e.positionLocked(), time.Now()
		e.current.started, e.current.since = false, time.Time{}
	}
	e.mu.Unlock()
	if b != nil {
		b.close()
	}
}

func (e *Engine) onBrowserExit(b *browser) {
	e.mu.Lock()
	if e.b != b {
		// closed on purpose
		e.mu.Unlock()
		return
	}
	s := e.current
	if s != nil {
		s.position, s.at = e.positionLocked(), time.Now()
		s.started, s.since = false, time.Time{}
	}
	e.b, e.session, e.ready = nil, "", nil
	playing := s != nil && !e.paused
	e.mu.Unlock()
	if playing {
		e.recover(s, errBrowserGone)
	}
}

// eval runs a bridge call. Values are passed as JSON, never spliced as text.
func (e *Engine) eval(ctx context.Context, format string, args ...any) error {
	e.mu.Lock()
	b, session := e.b, e.session
	e.mu.Unlock()
	if b == nil {
		return errBrowserGone
	}
	quoted := make([]any, len(args))
	for i, arg := range args {
		raw, err := json.Marshal(arg)
		if err != nil {
			return err
		}
		quoted[i] = raw
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, err := b.call(ctx, session, "Runtime.evaluate", map[string]any{
		"expression": fmt.Sprintf(format, quoted...), "awaitPromise": true, "userGesture": true,
	})
	if err != nil {
		return err
	}
	var result struct {
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if d := result.ExceptionDetails; d != nil {
		text, _, _ := strings.Cut(d.Exception.Description, "\n")
		if text == "" {
			text = d.Text
		}
		return fmt.Errorf("Spotify's player: %.200s", text)
	}
	return nil
}

func (e *Engine) onBrowserEvent(b *browser, _ string, method string, params json.RawMessage) {
	switch method {
	case "Runtime.bindingCalled":
		var call struct {
			Payload string `json:"payload"`
		}
		var m pageMessage
		if json.Unmarshal(params, &call) != nil || json.Unmarshal([]byte(call.Payload), &m) != nil {
			return
		}
		e.onPage(b, m)
	case "Network.responseReceived":
		var m struct {
			Response struct {
				URL    string `json:"url"`
				Status int    `json:"status"`
			} `json:"response"`
		}
		if json.Unmarshal(params, &m) == nil && m.Response.Status == http.StatusTooManyRequests && strings.Contains(m.Response.URL, "/widevine-license/") {
			e.mu.Lock()
			e.limitedAt = time.Now()
			e.mu.Unlock()
		}
	case "Inspector.targetCrashed", "Target.targetCrashed":
		// the page died and Chromium did not: end it and let the exit recover
		b.kill()
	}
}

func (e *Engine) onPage(b *browser, m pageMessage) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.b != b {
		return
	}
	switch m.Type {
	case "ready", "broken":
		r := readiness{user: m.User}
		if m.Type == "broken" {
			e.log.Warn("Spotify's player could not be driven", "error", m.Error)
			r.err = errBroken
		}
		select {
		case e.ready <- r:
		default:
		}
	case "state":
		if m.Position < 0 || m.Duration < 0 || m.URI == "" {
			return
		}
		e.onStateLocked(m)
	}
}

// onStateLocked turns the page's state into the events mpv would have sent.
func (e *Engine) onStateLocked(m pageMessage) {
	s, now := e.current, time.Now()
	if m.Away {
		// the user moved to another device: stay out of its way until Play
		if s != nil && s.started && !e.paused {
			s.position, s.at, s.started = e.positionLocked(), now, false
			e.usedAt = now
			e.setPausedLocked(true)
		}
		return
	}
	if m.Ad {
		return
	}
	if s == nil {
		return
	}
	if !s.started {
		if m.Paused || m.Buffering || e.paused || s.since.IsZero() ||
			m.Asked != s.uri || (m.URI == m.Before && m.URI != s.uri) {
			// still about whatever this page or another device played before
			return
		}
		if !m.Mine {
			e.skippedLocked(s, now)
			return
		}
		e.startedLocked(s, m, now)
		return
	}
	if m.URI != s.actual && s.duration-e.positionLocked() > 5 {
		e.skippedLocked(s, now)
		return
	}
	if m.URI != s.actual {
		s.position = s.duration
		s.at = now
		if e.next != "" && m.Mine {
			// the lined up song began by itself
			follow := &song{uri: e.next, since: now}
			e.next = ""
			e.emit(player.Event{Kind: player.EndOfFile, Position: s.duration})
			e.current = follow
			e.startedLocked(follow, m, now)
			return
		}
		// Spotify moved on to a song of its own choosing: the queue decides here
		e.endLocked(s)
		return
	}
	// a state from before Play or Pause reached the page still says the opposite
	late := now.Sub(e.toggledAt) < 2*time.Second
	if m.Paused && !e.paused {
		if s.duration > 0 && e.positionLocked() >= s.duration-2 {
			e.endLocked(s)
			return
		}
		if late {
			return
		}
		if now.Sub(e.limitedAt) < 5*time.Second {
			e.skippedLocked(s, now)
			return
		}
		// paused from somewhere else, such as the Spotify app on a phone
		s.position, s.at = m.Position, now
		e.setPausedLocked(true)
		return
	}
	if !m.Paused && e.paused {
		if late {
			return
		}
		// resumed from somewhere else
		e.setPausedLocked(false)
		go e.watch()
	}
	s.position, s.at = m.Position, now
	switch {
	case !m.Buffering:
		s.stalled = time.Time{}
	case s.stalled.IsZero():
		s.stalled = now
	}
	if m.Duration > 0 && m.Duration != s.duration {
		s.duration = m.Duration
		e.emit(player.Event{Kind: player.Duration, Duration: m.Duration})
	}
	if s.tries > 0 && now.Sub(s.since) > 30*time.Second {
		s.tries = 0
	}
}

// skippedLocked handles Spotify leaving s for a song nobody asked for, which it
// does when it could not play s.
func (e *Engine) skippedLocked(s *song, now time.Time) {
	cause := errSkipped
	if now.Sub(e.limitedAt) < 5*time.Second {
		cause = errLimited
	}
	s.position, s.at, s.started, s.since = e.positionLocked(), now, false, time.Time{}
	go e.recover(s, cause)
}

func (e *Engine) startedLocked(s *song, m pageMessage, now time.Time) {
	s.started, s.actual, s.since, s.stalled = true, m.URI, now, time.Time{}
	e.silent = 0
	s.position, s.at, s.duration = m.Position, now, m.Duration
	e.emit(player.Event{Kind: player.FileLoaded})
	if m.Duration > 0 {
		e.emit(player.Event{Kind: player.Duration, Duration: m.Duration})
	}
	e.emitted = now
	e.emit(player.Event{Kind: player.Position, Position: m.Position})
	if e.next != "" {
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			e.lineUp(e.ctx, s)
		}()
	}
}

// endLocked reports the end of s and keeps the page quiet until the queue
// answers with the next song. A lined up song the page did not start by itself
// is started here: the queue already counts on it.
func (e *Engine) endLocked(s *song) {
	next := e.next
	e.current, e.next = nil, ""
	e.emit(player.Event{Kind: player.EndOfFile, Position: s.duration})
	var follow *song
	if next != "" {
		follow = &song{uri: next, at: time.Now()}
		e.current = follow
		e.emit(player.Event{Kind: player.Loading})
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		if follow != nil {
			e.begin(e.ctx, follow)
			return
		}
		e.runMu.Lock()
		defer e.runMu.Unlock()
		e.mu.Lock()
		quiet := e.current == nil
		e.mu.Unlock()
		if quiet {
			_ = e.eval(e.ctx, "ryotunes.pause()")
		}
	}()
}
