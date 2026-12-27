package spotify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/devgianlu/go-librespot/ap"
	"github.com/devgianlu/go-librespot/session"
	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/netx"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	providerapi "github.com/ryoku-dev/ryotunes/internal/provider"
)

// Options configures a Spotify provider.
type Options struct {
	DataDir    string
	Events     bus.Sink
	Log        *slog.Logger
	HTTPClient *http.Client
	// RestoreTimeout bounds opening the stored session; zero means 45 s.
	RestoreTimeout time.Duration
	// Web plays the songs Spotify gives no audio key for; nil means none.
	Web WebPlayer
	// ForceWeb sends every song to Web.
	ForceWeb bool
}

// WebPlayer is Spotify's own web player, run by the daemon.
type WebPlayer interface {
	// Stream returns the stream that makes the player play uri.
	Stream(uri string) (model.Stream, error)
	// Warm opens the player ahead of its first song.
	Warm()
	// Forget closes the player and deletes its session.
	Forget() error
}

// DownloadSourceLabel is the honest source label for Spotify's YouTube search match.
const DownloadSourceLabel = "YouTube match for Spotify"

// Spotify is a signed-in Spotify Premium provider.
type Spotify struct {
	root             string
	credPath         string
	devicePath       string
	legacyCredPath   string
	legacyDevicePath string
	migratedPath     string
	hashPath         string
	events           bus.Sink
	log              *slog.Logger
	http             *http.Client
	liblog           *librespotLogger
	restoreTimeout   time.Duration
	web              WebPlayer
	forceWeb         bool
	// refusals counts the audio keys Spotify refused in a row.
	refusals atomic.Int32
	// refusedBefore remembers, across restarts, that the count settled it.
	refusedBefore atomic.Bool
	refusedPath   string
	namePath      string

	mu      sync.RWMutex
	sess    *session.Session
	name    string
	premium bool
	// restoreErr is the last startup restore failure, kept for late clients.
	restoreErr string
	// restoring is true while Restore retries a network failure, so playback
	// holds for the network instead of blaming the sign-in.
	restoring bool
	// profileRecheck is set while the product is unknown (the profile check
	// was rate limited or failed): the next session use after it asks again.
	profileRecheck time.Time
	clientToken    string
	closed         bool
	// unrecoverable is the dropped session whose one recovery attempt
	// failed; any installed session gets its own attempt.
	unrecoverable *session.Session
	// closeSession lets tests replace Close: a fixture session has no
	// internals to close.
	closeSession func(*session.Session)
	// pathfinderToken lets tests supply the access token: a fixture session
	// has no token source.
	pathfinderToken func(context.Context) (string, error)

	authMu         sync.Mutex
	signing        bool
	authURL        string
	authCancel     context.CancelFunc
	authGeneration uint64

	restoreMu sync.Mutex
	profileMu sync.Mutex

	hashMu sync.Mutex
	hashes *hashRegistry

	// The saved library, read once for every caller and kept on disk.
	libraryPath   string
	webAPI        string
	libMu         sync.Mutex
	libEntry      *libraryEntry
	libLoaded     bool
	libWalk       *libraryWalk
	libGeneration uint64

	streamMu sync.RWMutex
	stream   *activeStream
	prev     *activeStream
	server   *http.Server
	baseURL  string
}

// New creates a Spotify provider and starts its private loopback stream server.
func New(opts Options) (*Spotify, error) {
	if opts.DataDir == "" {
		return nil, fmt.Errorf("spotify data directory is empty")
	}
	if opts.Events == nil {
		opts.Events = bus.Discard
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = netx.Client(30 * time.Second)
	}
	if opts.RestoreTimeout <= 0 {
		opts.RestoreTimeout = 45 * time.Second
	}
	root := filepath.Join(opts.DataDir, "spotify")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create Spotify data directory: %w", err)
	}
	legacyRoot := filepath.Join(root, "spotify")
	p := &Spotify{
		root: root, credPath: filepath.Join(root, "credentials.json"),
		devicePath: filepath.Join(root, "device.id"), hashPath: filepath.Join(root, "pathfinder.json"),
		legacyCredPath: filepath.Join(legacyRoot, "credentials.json"), legacyDevicePath: filepath.Join(legacyRoot, "device.id"),
		migratedPath: filepath.Join(root, "1x-migrated"), libraryPath: filepath.Join(root, "library.json"), refusedPath: filepath.Join(root, "keys-refused"),
		namePath: filepath.Join(root, "name.json"), webAPI: "https://api.spotify.com",
		events: opts.Events, log: opts.Log, http: opts.HTTPClient, restoreTimeout: opts.RestoreTimeout,
		web: opts.Web, forceWeb: opts.ForceWeb,
	}
	p.liblog = &librespotLogger{log: opts.Log}
	if fileExists(p.refusedPath) {
		p.refusedBefore.Store(true)
		p.refusals.Store(refusalsUntilWeb - 1)
	}
	if err := p.migrateLegacyCache(); err != nil {
		opts.Log.Warn("Spotify 1.x session was not fully migrated", "error", err)
	}
	if err := p.startStreamServer(); err != nil {
		return nil, err
	}
	return p, nil
}

// ID implements provider.Provider.
func (p *Spotify) ID() model.Provider { return model.ProviderSpotify }

// Capabilities implements provider.Provider.
func (p *Spotify) Capabilities() providerapi.Capabilities {
	return providerapi.Capabilities{
		Home: true, Search: true, Library: true, Playlists: true, Editing: true,
		Rate: true, SaveAlbum: true, Radio: true, Lyrics: true, Downloads: true, Account: true,
	}
}

// Status returns the current Spotify account and credential snapshot.
func (p *Spotify) Status() model.SpotifyStatus {
	p.mu.RLock()
	defer p.mu.RUnlock()
	status := model.SpotifyStatus{SignedIn: p.sess != nil, Stored: fileExists(p.credPath)}
	if p.sess != nil {
		status.Name = knownName(p.name)
		status.Premium = new(p.premium)
	} else if p.restoreErr != "" {
		status.Error = new(p.restoreErr)
	}
	return status
}

// Close tears down the Spotify session and loopback stream server.
func (p *Spotify) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	sess := p.sess
	p.sess = nil
	p.mu.Unlock()
	p.authMu.Lock()
	if p.authCancel != nil {
		p.authCancel()
	}
	p.authMu.Unlock()
	p.closeActiveStream()
	if sess != nil {
		sess.Close()
	}
	if p.server != nil {
		return p.server.Close()
	}
	return nil
}

func (p *Spotify) session(ctx context.Context) (*session.Session, error) {
	p.mu.RLock()
	sess := p.sess
	recheck := p.profileRecheck
	restoring := p.restoring
	p.mu.RUnlock()
	if sess == nil {
		if restoring {
			return nil, fmt.Errorf("%w: Spotify could not be reached", providerapi.ErrOffline)
		}
		return nil, providerapi.ErrSignInRequired
	}
	if !recheck.IsZero() && !time.Now().Before(recheck) {
		p.recheckProfile(ctx, sess, spclientToken(sess))
	}
	// Fixture sessions carry no accesspoint; a live one always does.
	if accesspoint := sess.Accesspoint(); accesspoint != nil {
		select {
		case <-accesspoint.Done():
			return p.recoverSession(ctx, sess)
		default:
		}
	}
	return sess, nil
}

// recheckProfile asks for the product once more while it is unknown. It
// never signs out: a failure only moves the next attempt.
func (p *Spotify) recheckProfile(ctx context.Context, owner *session.Session, accessToken func(context.Context) (string, error)) bool {
	if !p.profileMu.TryLock() {
		p.mu.RLock()
		defer p.mu.RUnlock()
		return p.premium
	}
	defer p.profileMu.Unlock()
	p.mu.RLock()
	due := p.sess == owner && !p.profileRecheck.IsZero() && !time.Now().Before(p.profileRecheck)
	premium := p.premium
	p.mu.RUnlock()
	if !due {
		return premium
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var profile accountProfile
	var retry time.Duration
	token, err := accessToken(ctx)
	if err == nil {
		profile, retry, err = p.fetchProfile(ctx, token)
	}
	if err == nil && retry == 0 && profile.Product == "" {
		retry = profileRetryDefault
	}
	if err != nil {
		p.log.Warn("Spotify profile re-check failed", "error", err, "cause", errorCause(err))
		retry = profileRetryDefault
	}
	p.mu.Lock()
	if p.sess != owner {
		premium := p.premium
		p.mu.Unlock()
		return premium
	}
	if retry > 0 {
		p.profileRecheck = time.Now().Add(retry)
		premium := p.premium
		p.mu.Unlock()
		return premium
	}
	p.profileRecheck = time.Time{}
	oldName, oldPremium := p.name, p.premium
	p.premium = profile.Product == "premium"
	if profile.DisplayName != "" {
		p.name = profile.DisplayName
		p.keepNameLocked(profile)
	}
	name, premium := p.name, p.premium
	changed := name != oldName || premium != oldPremium
	p.mu.Unlock()
	if changed {
		p.emitAuth("profile", nil, knownName(name), &premium, nil)
	}
	return premium
}

func (p *Spotify) recoverSession(ctx context.Context, dead *session.Session) (*session.Session, error) {
	p.restoreMu.Lock()
	defer p.restoreMu.Unlock()
	p.mu.Lock()
	current := p.sess
	tried := p.unrecoverable == dead
	if current == dead && !tried {
		p.unrecoverable = dead
	}
	p.mu.Unlock()
	if current != dead {
		if current == nil {
			return nil, providerapi.ErrSignInRequired
		}
		return current, nil
	}
	if tried {
		return nil, fmt.Errorf("%w: Spotify session disconnected", providerapi.ErrSignInRequired)
	}
	p.authMu.Lock()
	generation := p.authGeneration
	p.authMu.Unlock()
	fresh, profile, err := p.openStoredSession(ctx)
	if err != nil {
		// A cancelled caller says nothing about the credentials either.
		if transientFailure(err) || ctx.Err() != nil {
			// After a resume the network is often not up yet; the next
			// request tries again instead of signing the session out.
			p.mu.Lock()
			if p.unrecoverable == dead {
				p.unrecoverable = nil
			}
			p.mu.Unlock()
			// Keep the cause so the queue sees a network drop and holds.
			return nil, fmt.Errorf("%w: %w", providerapi.ErrOffline, err)
		}
		// A refusal means the stored grant is dead: stop reporting Connected
		// and offer Sign in again, but keep the credential files for support.
		p.authMu.Lock()
		var old *session.Session
		if generation == p.authGeneration {
			p.mu.Lock()
			if p.sess == dead {
				p.mu.Unlock()
				old = p.clearSession()
			} else {
				p.mu.Unlock()
			}
		}
		p.authMu.Unlock()
		if old != nil {
			if p.closeSession != nil {
				p.closeSession(old)
			} else {
				old.Close()
			}
			message := "Spotify sign-in no longer works: " + err.Error()
			p.setRestoreError(message)
			p.emitAuth("restore_failed", nil, nil, nil, &message)
		}
		return nil, fmt.Errorf("%w: %v", providerapi.ErrSignInRequired, err)
	}
	p.authMu.Lock()
	if generation != p.authGeneration {
		p.authMu.Unlock()
		fresh.Close()
		return nil, providerapi.ErrSignInRequired
	}
	if err := p.saveCredentials(fresh); err != nil {
		p.authMu.Unlock()
		fresh.Close()
		return nil, fmt.Errorf("%w: %v", providerapi.ErrSignInRequired, err)
	}
	before := p.Status()
	installed := p.installSession(fresh, profile)
	p.authMu.Unlock()
	if !installed {
		return nil, providerapi.ErrSignInRequired
	}
	p.log.Info("recovered Spotify session from stored credentials")
	p.announceProfileChange(before)
	return fresh, nil
}

// announceProfileChange tells an open window the name or plan a new session
// brought. An unchanged one stays quiet: the event also drops cached likes.
func (p *Spotify) announceProfileChange(before model.SpotifyStatus) {
	now := p.Status()
	if now.Premium == nil {
		return
	}
	sameName := now.Name == nil || before.Name != nil && *before.Name == *now.Name
	if sameName && before.Premium != nil && *before.Premium == *now.Premium {
		return
	}
	p.emitAuth("profile", nil, now.Name, now.Premium, nil)
}

func (p *Spotify) installSession(sess *session.Session, profile accountProfile) bool {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		sess.Close()
		return false
	}
	old := p.sess
	p.sess = sess
	p.unrecoverable = nil
	p.name = profile.DisplayName
	p.keepNameLocked(profile)
	p.premium = profile.Product == "premium" || profile.Product == ""
	p.profileRecheck = profile.recheckAt
	p.restoreErr = ""
	p.mu.Unlock()
	if old != nil && old != sess {
		old.Close()
	}
	return true
}

func (p *Spotify) clearSession() *session.Session {
	p.mu.Lock()
	old := p.sess
	p.sess = nil
	p.unrecoverable = nil
	p.name = ""
	p.premium = false
	p.profileRecheck = time.Time{}
	p.restoreErr = ""
	// A sign-out ends the offline hold: playback asks for sign-in instead
	// of waiting on a restore loop that may still be sleeping.
	p.restoring = false
	p.mu.Unlock()
	return old
}

func (p *Spotify) emitAuth(state string, url, name *string, premium *bool, message *string) {
	p.events.Emit(protocol.EventSpotifyAuth, model.SpotifyAuthEvent{State: state, URL: url, Name: name, Premium: premium, Message: message})
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func mapProviderError(err error) error {
	if err == nil || errors.Is(err, providerapi.ErrSignInRequired) || errors.Is(err, providerapi.ErrNotPremium) ||
		errors.Is(err, providerapi.ErrUnavailable) || errors.Is(err, providerapi.ErrNotFound) || errors.Is(err, providerapi.ErrOffline) {
		return err
	}
	// A closed accesspoint is a dropped connection, not the track's fault.
	if errors.Is(err, ap.ErrAccesspointClosed) {
		return fmt.Errorf("%w: %w", providerapi.ErrOffline, err)
	}
	message := err.Error()
	switch {
	case containsAny(message, "401", "bad credentials", "invalid credentials", "authentication"):
		return fmt.Errorf("%w: %v", providerapi.ErrSignInRequired, err)
	case containsAny(message, "restricted", "unavailable", "403", "not available"):
		return fmt.Errorf("%w: %v", providerapi.ErrUnavailable, err)
	default:
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("%w: %w", providerapi.ErrUnavailable, err)
	}
}

func containsAny(s string, needles ...string) bool {
	for _, needle := range needles {
		if len(needle) > 0 && len(s) >= len(needle) {
			for i := 0; i+len(needle) <= len(s); i++ {
				if equalFoldASCII(s[i:i+len(needle)], needle) {
					return true
				}
			}
		}
	}
	return false
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

var (
	_ providerapi.Provider       = (*Spotify)(nil)
	_ providerapi.Rater          = (*Spotify)(nil)
	_ providerapi.AlbumSaver     = (*Spotify)(nil)
	_ providerapi.PlaylistEditor = (*Spotify)(nil)
	_ providerapi.Lyricist       = (*Spotify)(nil)
	_ providerapi.Radio          = (*Spotify)(nil)
	_ providerapi.Grid           = (*Spotify)(nil)
	_ providerapi.Warmer         = (*Spotify)(nil)
)
