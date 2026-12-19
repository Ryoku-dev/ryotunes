package spotify

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/devgianlu/go-librespot/ap"
	"github.com/devgianlu/go-librespot/login5"
	spotifypb "github.com/devgianlu/go-librespot/proto/spotify"
	devicespb "github.com/devgianlu/go-librespot/proto/spotify/connectstate/devices"
	login5pb "github.com/devgianlu/go-librespot/proto/spotify/login5/v3"
	"github.com/devgianlu/go-librespot/session"
	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	providerapi "github.com/ryoku-dev/ryotunes/internal/provider"
	"golang.org/x/oauth2"
)

const legacyCredentialFixture = `{"username":"fixture-user","auth_type":1,"auth_data":"AQIDBAU="}`
const legacyDeviceFixture = "01234567-89AB-cdef-0123-456789abcdef"
const storedCredentialFixture = `{"username":"fixture","data":"AQI="}`

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func offlineClient() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection refused")
	})}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func writeLegacyCache(t *testing.T, dataDir, credentials, device string) string {
	t.Helper()
	legacyRoot := filepath.Join(dataDir, "spotify", "spotify")
	if err := os.MkdirAll(legacyRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyRoot, "credentials.json"), []byte(credentials), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyRoot, "device.id"), []byte(device), 0o600); err != nil {
		t.Fatal(err)
	}
	return legacyRoot
}

func newTestProvider(t *testing.T, opts Options) *Spotify {
	t.Helper()
	if opts.HTTPClient == nil {
		opts.HTTPClient = offlineClient()
	}
	provider, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		provider.mu.Lock()
		provider.sess = nil
		provider.mu.Unlock()
		if err := provider.Close(); err != nil {
			t.Error(err)
		}
	})
	return provider
}

// assertLibrespotAccepts runs go-librespot's own validation on the device id
// the provider would use. The client cannot reach anything, so the session
// fails later, never on the id.
func assertLibrespotAccepts(t *testing.T, provider *Spotify) string {
	t.Helper()
	id, err := provider.deviceID()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = session.NewSessionFromOptions(ctx, &session.Options{
		Log: provider.liblog, DeviceType: devicespb.DeviceType_COMPUTER, DeviceId: id,
		Credentials: session.StoredCredentials{Username: "fixture", Data: []byte{1}},
		ClientToken: "fixture", Client: offlineClient(),
	})
	if err == nil {
		t.Fatal("offline session unexpectedly connected")
	}
	if strings.Contains(err.Error(), "invalid device id") {
		t.Fatalf("go-librespot rejected device id %q: %v", id, err)
	}
	return id
}

func derivedDeviceID(uuid string) string {
	sum := sha1.Sum([]byte(strings.ToLower(uuid)))
	return hex.EncodeToString(sum[:])
}

func TestNewMigratesSpotify1xSessionToADeviceLibrespotAccepts(t *testing.T) {
	dataDir := t.TempDir()
	legacyRoot := writeLegacyCache(t, dataDir, legacyCredentialFixture, legacyDeviceFixture+"\n")
	provider := newTestProvider(t, Options{DataDir: dataDir})

	creds, err := readCredentials(filepath.Join(dataDir, "spotify", "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	if creds.Username != "fixture-user" || string(creds.Data) != "\x01\x02\x03\x04\x05" {
		t.Fatalf("migrated credentials = %#v", creds)
	}
	if !provider.Status().Stored {
		t.Fatal("migrated credentials are not reported as stored")
	}
	if id := assertLibrespotAccepts(t, provider); id != derivedDeviceID(legacyDeviceFixture) {
		t.Fatalf("device id = %q, want the one derived from the 1.x id", id)
	}
	legacy, err := os.ReadFile(filepath.Join(legacyRoot, "credentials.json"))
	if err != nil || string(legacy) != legacyCredentialFixture {
		t.Fatalf("1.x rollback copy changed: %v", err)
	}
}

func TestDeviceIDReplacesUUIDCopiedByEarlierBuild(t *testing.T) {
	dataDir := t.TempDir()
	provider := newTestProvider(t, Options{DataDir: dataDir})
	if err := os.WriteFile(provider.devicePath, []byte(legacyDeviceFixture+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id := assertLibrespotAccepts(t, provider)
	if id != derivedDeviceID(legacyDeviceFixture) {
		t.Fatalf("device id = %q, want the one derived from the UUID", id)
	}
	raw, err := os.ReadFile(provider.devicePath)
	if err != nil || strings.TrimSpace(string(raw)) != id {
		t.Fatalf("device.id was not rewritten: %v", err)
	}
}

func TestNewWarnsAndContinuesOnUnreadable1xCache(t *testing.T) {
	for _, test := range []struct {
		name        string
		credentials string
		device      string
		migrated    bool
	}{
		{name: "empty credentials", credentials: ``},
		{name: "null username", credentials: `{"username":null,"auth_type":1,"auth_data":"AQIDBAU="}`},
		{name: "empty device id", credentials: legacyCredentialFixture, device: "", migrated: true},
		{name: "32 character device id", credentials: legacyCredentialFixture, device: "0123456789abcdef0123456789abcdef", migrated: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dataDir := t.TempDir()
			writeLegacyCache(t, dataDir, test.credentials, test.device)
			var logs lockedBuffer
			provider := newTestProvider(t, Options{DataDir: dataDir, Log: slog.New(slog.NewTextHandler(&logs, nil))})
			if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "Spotify 1.x session") {
				t.Fatalf("no migration warning was logged: %q", logs.String())
			}
			if provider.Status().Stored != test.migrated {
				t.Fatalf("stored = %v, want %v", provider.Status().Stored, test.migrated)
			}
			assertLibrespotAccepts(t, provider)
		})
	}
}

func TestMigrationNeverOverwritesCurrentAccount(t *testing.T) {
	dataDir := t.TempDir()
	root := filepath.Join(dataDir, "spotify")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeCredentials(filepath.Join(root, "credentials.json"), session.StoredCredentials{Username: "current-user", Data: []byte("current-data")}); err != nil {
		t.Fatal(err)
	}
	writeLegacyCache(t, dataDir, legacyCredentialFixture, legacyDeviceFixture)
	newTestProvider(t, Options{DataDir: dataDir})
	creds, err := readCredentials(filepath.Join(root, "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	if creds.Username != "current-user" || string(creds.Data) != "current-data" {
		t.Fatalf("current credentials were replaced: %#v", creds)
	}
}

func TestSignOutThenRestartDoesNotResurrect1xSession(t *testing.T) {
	dataDir := t.TempDir()
	writeLegacyCache(t, dataDir, legacyCredentialFixture, legacyDeviceFixture)
	provider := newTestProvider(t, Options{DataDir: dataDir})
	if err := provider.SignOut(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{provider.credPath, provider.legacyCredPath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("credential copy still exists at %s", path)
		}
	}
	if _, err := os.Stat(provider.devicePath); err != nil {
		t.Fatalf("device identity missing: %v", err)
	}
	if restarted := newTestProvider(t, Options{DataDir: dataDir}); restarted.Status().Stored {
		t.Fatal("restart restored a signed-out session")
	}
}

func TestSignOutThatCannotRemove1xCopyStaysSignedOutAfterRestart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dataDir := t.TempDir()
	legacyRoot := writeLegacyCache(t, dataDir, legacyCredentialFixture, legacyDeviceFixture)
	provider := newTestProvider(t, Options{DataDir: dataDir})
	if err := os.Chmod(legacyRoot, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(legacyRoot, 0o700); err != nil {
			t.Error(err)
		}
	})
	if err := provider.SignOut(); err == nil {
		t.Fatal("sign out reported removing a read-only 1.x copy")
	}
	if restarted := newTestProvider(t, Options{DataDir: dataDir}); restarted.Status().Stored {
		t.Fatal("restart restored the session from the 1.x copy")
	}
}

func writeStoredCredentials(t *testing.T, provider *Spotify) {
	t.Helper()
	if err := os.WriteFile(provider.credPath, []byte(storedCredentialFixture), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreFailureKeepsStoredCredentialsAndEmitsReason(t *testing.T) {
	events := make(chan model.SpotifyAuthEvent, 1)
	provider := newTestProvider(t, Options{
		DataDir: t.TempDir(),
		Events: bus.SinkFunc(func(event string, value any) {
			if event == protocol.EventSpotifyAuth {
				events <- value.(model.SpotifyAuthEvent)
			}
		}),
	})
	writeStoredCredentials(t, provider)
	// An unreachable network is transient: Restore keeps trying until the caller ends it.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- provider.Restore(ctx) }()
	event := <-events
	if event.State != "restore_failed" || event.Message == nil || !strings.Contains(*event.Message, "could not be reached") {
		t.Fatalf("restore event = %#v", event)
	}
	if _, err := os.Stat(provider.credPath); err != nil {
		t.Fatalf("startup failure removed credentials: %v", err)
	}
	// A client that connects later reads the reason from the snapshot.
	if status := provider.Status(); status.Error == nil || !strings.Contains(*status.Error, "could not be reached") {
		t.Fatalf("status kept no restore reason: %#v", status)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("restore against an unreachable network succeeded")
	}
}

func TestRestoreIsBoundedWithoutCallerDeadline(t *testing.T) {
	hanging := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: hanging, RestoreTimeout: 100 * time.Millisecond})
	writeStoredCredentials(t, provider)
	// Each attempt is bounded by RestoreTimeout; the retry loop ends with the caller.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- provider.Restore(ctx) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("restore against a silent network succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restore held restoreMu past its deadline")
	}
}

// A daemon that starts before the network is up keeps trying instead of
// signing the account out, and never blames the credentials for a dial error.
func TestRestoreRetriesWhileTheNetworkIsDown(t *testing.T) {
	delay := restoreRetryDelay
	restoreRetryDelay = 5 * time.Millisecond
	t.Cleanup(func() { restoreRetryDelay = delay })
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ENETUNREACH}
		}
		return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
	})}
	events := make(chan model.SpotifyAuthEvent, 8)
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client, Events: bus.SinkFunc(func(event string, value any) {
		if event == protocol.EventSpotifyAuth {
			events <- value.(model.SpotifyAuthEvent)
		}
	})})
	writeStoredCredentials(t, provider)
	if err := provider.Restore(context.Background()); err == nil {
		t.Fatal("restore unexpectedly succeeded")
	}
	if calls.Load() < 2 {
		t.Fatalf("restore attempts = %d, want a retry after the network failure", calls.Load())
	}
	first := <-events
	if first.State != "restore_failed" || first.Message == nil || !strings.Contains(*first.Message, "keep trying") || strings.Contains(*first.Message, "no longer works") {
		t.Fatalf("first event = %#v, want a transient failure that does not blame the credentials", first)
	}
	second := <-events
	if second.State != "restore_failed" || second.Message == nil || !strings.Contains(*second.Message, "no longer works") {
		t.Fatalf("second event = %#v, want the refusal after the retry", second)
	}
	if _, err := os.Stat(provider.credPath); err != nil {
		t.Fatalf("a failed restore removed the credentials: %v", err)
	}
}

// A sign-in that is started and then cancelled owns nothing: the offline
// restore must keep retrying, not end quietly while the credentials are valid.
func TestRestoreKeepsRetryingAfterACancelledSignIn(t *testing.T) {
	delay := restoreRetryDelay
	restoreRetryDelay = 5 * time.Millisecond
	t.Cleanup(func() { restoreRetryDelay = delay })
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ENETUNREACH}
	})}
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client})
	writeStoredCredentials(t, provider)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- provider.Restore(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("restore never started")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := provider.SignIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	provider.CancelSignIn()
	atCancel := calls.Load()
	deadline = time.Now().Add(5 * time.Second)
	for calls.Load() <= atCancel {
		if time.Now().After(deadline) {
			t.Fatal("a cancelled sign-in ended the offline restore retry")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := provider.session(context.Background()); !errors.Is(err, providerapi.ErrOffline) {
		t.Fatalf("playback after a cancelled sign-in says %v, want a network hold", err)
	}
	// Let the cancelled flow finish so its callback port is free for the next test.
	deadline = time.Now().Add(5 * time.Second)
	for {
		provider.authMu.Lock()
		signing := provider.signing
		provider.authMu.Unlock()
		if !signing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the cancelled sign-in never stopped")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}

// A restore that fails after the user signed out stays quiet: the newer
// sign-out owns the client state, not the late failure.
func TestLateRestoreFailureAfterSignOutStaysQuiet(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ENETUNREACH}
	})}
	events := make(chan model.SpotifyAuthEvent, 8)
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client, Events: bus.SinkFunc(func(event string, value any) {
		if event == protocol.EventSpotifyAuth {
			events <- value.(model.SpotifyAuthEvent)
		}
	})})
	writeStoredCredentials(t, provider)
	done := make(chan error, 1)
	go func() { done <- provider.Restore(context.Background()) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("restore never started")
	}
	if err := provider.SignOut(); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("restore unexpectedly succeeded")
	}
	for {
		select {
		case event := <-events:
			if event.State != "signed_out" {
				t.Fatalf("late restore sent %q after a sign-out", event.State)
			}
		default:
			return
		}
	}
}

// While Restore retries a network failure, playback holds for the network
// instead of telling the user to sign in again.
func TestPlaybackWhileRestoringHoldsForTheNetwork(t *testing.T) {
	started := make(chan struct{}, 1)
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client, RestoreTimeout: 5 * time.Second})
	writeStoredCredentials(t, provider)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- provider.Restore(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("restore never started")
	}
	if _, err := provider.session(context.Background()); !errors.Is(err, providerapi.ErrOffline) {
		t.Fatalf("playback during an offline restore says %v, want a network hold", err)
	}
	cancel()
	<-done
}

// The backoff wait must not hold restoreMu: a dropped session's recovery
// takes the same lock and would hang until the loop wakes.
func TestRestoreBackoffReleasesRestoreMu(t *testing.T) {
	delay := restoreRetryDelay
	restoreRetryDelay = 250 * time.Millisecond
	t.Cleanup(func() { restoreRetryDelay = delay })
	started := make(chan struct{}, 1)
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ENETUNREACH}
	})}
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client})
	writeStoredCredentials(t, provider)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- provider.Restore(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("restore never started")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !provider.restoreMu.TryLock() {
		if time.Now().After(deadline) {
			t.Fatal("restore holds restoreMu through its backoff wait")
		}
		time.Sleep(5 * time.Millisecond)
	}
	provider.restoreMu.Unlock()
	cancel()
	<-done
}

// A sign-out during the backoff wait ends the offline hold at once: the
// next play asks for sign-in instead of waiting on the sleeping loop.
func TestSignOutDuringRestoreBackoffAsksForSignIn(t *testing.T) {
	delay := restoreRetryDelay
	restoreRetryDelay = 5 * time.Second
	t.Cleanup(func() { restoreRetryDelay = delay })
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ENETUNREACH}
	})}
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client})
	writeStoredCredentials(t, provider)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- provider.Restore(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("restore never started")
		}
		time.Sleep(time.Millisecond)
	}
	if err := provider.SignOut(); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.session(context.Background()); !errors.Is(err, providerapi.ErrSignInRequired) {
		t.Fatalf("playback after a sign-out says %v, want sign-in required", err)
	}
	cancel()
	<-done
	if got := calls.Load(); got != 1 {
		t.Fatalf("restore attempts = %d, want no attempt after the sign-out", got)
	}
}

// A session installed during the backoff wait owns the client: the loop
// stops quietly instead of opening another session over it.
func TestRestoreBackoffStopsWhenASessionAppears(t *testing.T) {
	delay := restoreRetryDelay
	restoreRetryDelay = 50 * time.Millisecond
	t.Cleanup(func() { restoreRetryDelay = delay })
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ENETUNREACH}
	})}
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client})
	writeStoredCredentials(t, provider)
	done := make(chan error, 1)
	go func() { done <- provider.Restore(context.Background()) }()
	deadline := time.Now().Add(5 * time.Second)
	for calls.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("restore never started")
		}
		time.Sleep(time.Millisecond)
	}
	provider.installSession(new(session.Session), accountProfile{DisplayName: "Fixture", Product: "premium"})
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("restore ended with %v, want a quiet stop", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("restore kept retrying after a session was installed")
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("restore attempts = %d, want no attempt over the installed session", got)
	}
	if !provider.Status().SignedIn {
		t.Fatal("the installed session was thrown away")
	}
}

func TestStartupRestoreAndDroppedSessionRecoveryAreSerialized(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	blocking := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		started <- struct{}{}
		<-release
		return nil, errors.New("connection refused")
	})}
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: blocking})
	writeStoredCredentials(t, provider)
	dead := new(session.Session)
	provider.mu.Lock()
	provider.sess = dead
	provider.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	restoreDone := make(chan error, 1)
	go func() { restoreDone <- provider.Restore(ctx) }()
	<-started
	recoveryDone := make(chan error, 1)
	go func() {
		_, err := provider.recoverSession(context.Background(), dead)
		recoveryDone <- err
	}()
	select {
	case <-started:
		t.Fatal("recovery entered while startup restore was running")
	case <-time.After(50 * time.Millisecond):
	}
	release <- struct{}{}
	// The first attempt failed on the network; end the retry loop so recovery can run.
	cancel()
	if err := <-restoreDone; err == nil {
		t.Fatal("startup restore unexpectedly succeeded")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("recovery did not start after startup restore finished")
	}
	release <- struct{}{}
	if err := <-recoveryDone; err == nil {
		t.Fatal("recovery unexpectedly succeeded")
	}
}

func TestEachDroppedSessionGetsOneRecovery(t *testing.T) {
	var calls atomic.Int32
	// The client-token endpoint answers, but refuses: a definitive answer.
	counting := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
	})}
	events := make(chan model.SpotifyAuthEvent, 4)
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: counting, Events: bus.SinkFunc(func(event string, value any) {
		if event == protocol.EventSpotifyAuth {
			events <- value.(model.SpotifyAuthEvent)
		}
	})})
	// A fixture session has no internals; Close would panic on it.
	provider.closeSession = func(*session.Session) {}
	writeStoredCredentials(t, provider)
	first := new(session.Session)
	provider.mu.Lock()
	provider.sess = first
	provider.mu.Unlock()
	for range 2 {
		if _, err := provider.recoverSession(context.Background(), first); err == nil {
			t.Fatal("recovery unexpectedly succeeded")
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("recovery attempts for one dropped session = %d, want 1", got)
	}
	// A refused recovery signs the dead session out instead of reporting Connected.
	if provider.Status().SignedIn {
		t.Fatal("a refused recovery still reports Connected")
	}
	if _, err := os.Stat(provider.credPath); err != nil {
		t.Fatalf("a refused recovery deleted the credentials: %v", err)
	}
	event := <-events
	if event.State != "restore_failed" || event.Message == nil || !strings.Contains(*event.Message, "no longer works") {
		t.Fatalf("refused recovery event = %#v, want restore_failed with the reason", event)
	}

	// A session installed later (after a recovery, a restore or a sign in)
	// that drops on the next suspend must be recovered again.
	second := new(session.Session)
	provider.mu.Lock()
	provider.sess = second
	provider.mu.Unlock()
	if _, err := provider.recoverSession(context.Background(), second); err == nil {
		t.Fatal("recovery unexpectedly succeeded")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("recovery attempts after a second drop = %d, want 2", got)
	}
	if provider.Status().SignedIn {
		t.Fatal("the second refused recovery still reports Connected")
	}
	if event := <-events; event.State != "restore_failed" {
		t.Fatalf("second refused recovery event = %#v", event)
	}
}

func TestTransientRecoveryFailureKeepsSessionRecoverable(t *testing.T) {
	var calls atomic.Int32
	unreachable := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ENETUNREACH}
	})}
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: unreachable})
	writeStoredCredentials(t, provider)
	dead := new(session.Session)
	provider.mu.Lock()
	provider.sess = dead
	provider.mu.Unlock()
	for attempt := 1; attempt <= 3; attempt++ {
		_, err := provider.recoverSession(context.Background(), dead)
		if err == nil {
			t.Fatal("recovery unexpectedly succeeded")
		}
		if errors.Is(err, providerapi.ErrSignInRequired) {
			t.Fatalf("attempt %d: an unreachable network was reported as signed out: %v", attempt, err)
		}
		var netErr net.Error
		if !errors.As(err, &netErr) {
			t.Fatalf("attempt %d: the network cause was dropped: %v", attempt, err)
		}
		if got := calls.Load(); got != int32(attempt) {
			t.Fatalf("attempt %d: recovery requests = %d, want one per attempt", attempt, got)
		}
	}
}

// A client-token 5xx is an outage, not a refusal: it must classify as
// transient so recovery keeps the live session.
func TestClientTokenOutageIsTransient(t *testing.T) {
	for _, test := range []struct {
		status    int
		transient bool
	}{
		{status: http.StatusBadGateway, transient: true},
		{status: http.StatusServiceUnavailable, transient: true},
		{status: http.StatusBadRequest},
	} {
		client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
		})}
		_, err := requestClientToken(context.Background(), client, strings.Repeat("0", 40))
		if err == nil {
			t.Fatalf("client token %d unexpectedly succeeded", test.status)
		}
		if got := transientFailure(err); got != test.transient {
			t.Fatalf("client token %d transient = %v, want %v (%v)", test.status, got, test.transient, err)
		}
	}
}

// A client-token outage during recovery holds for the network and keeps
// the live session, instead of signing the account out.
func TestRecoveryClientTokenOutageKeepsTheSession(t *testing.T) {
	var calls atomic.Int32
	outage := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
	})}
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: outage})
	provider.closeSession = func(*session.Session) {}
	writeStoredCredentials(t, provider)
	dead := new(session.Session)
	provider.mu.Lock()
	provider.sess = dead
	provider.mu.Unlock()
	for attempt := 1; attempt <= 2; attempt++ {
		_, err := provider.recoverSession(context.Background(), dead)
		if !errors.Is(err, providerapi.ErrOffline) {
			t.Fatalf("attempt %d: a client-token outage says %v, want a network hold", attempt, err)
		}
		if !provider.Status().SignedIn {
			t.Fatalf("attempt %d: a client-token outage cleared the live session", attempt)
		}
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("recovery attempts = %d, want one per call", got)
	}
}

// A cancelled caller during recovery says nothing about the credentials:
// the session stays installed and the next request tries again.
func TestRecoveryWithACancelledCallerKeepsTheSession(t *testing.T) {
	refusing := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader("")), Request: request}, nil
	})}
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: refusing})
	provider.closeSession = func(*session.Session) {}
	writeStoredCredentials(t, provider)
	dead := new(session.Session)
	provider.mu.Lock()
	provider.sess = dead
	provider.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := provider.recoverSession(ctx, dead)
	if !errors.Is(err, providerapi.ErrOffline) {
		t.Fatalf("a cancelled recovery says %v, want a network hold", err)
	}
	if !provider.Status().SignedIn {
		t.Fatal("a cancelled recovery cleared the live session")
	}
}

// Cancel stops the daemon's flow: no late error toast, the callback port is
// free, and a new Sign in starts a fresh flow instead of re-sending the URL.
func TestCancelSignInStopsTheFlowAndFreesTheCallbackPort(t *testing.T) {
	events := make(chan model.SpotifyAuthEvent, 8)
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), Events: bus.SinkFunc(func(event string, value any) {
		if event == protocol.EventSpotifyAuth {
			events <- value.(model.SpotifyAuthEvent)
		}
	})})
	if _, err := provider.SignIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	var firstURL string
	select {
	case event := <-events:
		if event.State != "url" || event.URL == nil {
			t.Fatalf("first event = %#v, want the sign-in URL", event)
		}
		firstURL = *event.URL
	case <-time.After(5 * time.Second):
		t.Fatal("sign-in never published its URL")
	}
	provider.CancelSignIn()
	deadline := time.Now().Add(5 * time.Second)
	for {
		listener, err := net.Listen("tcp", "127.0.0.1:8989")
		if err == nil {
			listener.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the callback port is still held after cancel")
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case event := <-events:
		t.Fatalf("cancel produced a %q event", event.State)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := provider.SignIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-events:
		if event.State != "url" || event.URL == nil || *event.URL == firstURL {
			t.Fatalf("second sign-in event = %#v, want a fresh URL", event)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("sign-in after cancel never published a URL")
	}
	provider.CancelSignIn()
}

// The callback page claims authorization only when the code and state are
// right; a denial or a mismatch tells the user to return to Ryotunes.
func TestCallbackPageTellsTheTruth(t *testing.T) {
	for _, test := range []struct {
		name   string
		params map[string]string
		want   string
	}{
		{"denied", map[string]string{"error": "access_denied", "state": "@state"}, callbackNotCompleted},
		{"state mismatch", map[string]string{"code": "fixture", "state": "wrong"}, callbackNotCompleted},
		{"no code", map[string]string{"state": "@state"}, callbackNotCompleted},
		{"success", map[string]string{"code": "fixture", "state": "@state"}, callbackMessage},
	} {
		t.Run(test.name, func(t *testing.T) {
			waitOAuthPortFree(t)
			events := make(chan model.SpotifyAuthEvent, 4)
			provider := newTestProvider(t, Options{DataDir: t.TempDir(), Events: bus.SinkFunc(func(event string, value any) {
				if event == protocol.EventSpotifyAuth {
					events <- value.(model.SpotifyAuthEvent)
				}
			})})
			// The token exchange, if it runs, must stay offline too.
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), oauth2.HTTPClient, offlineClient()))
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, _, err := provider.authorize(ctx)
				done <- err
			}()
			var state string
			select {
			case event := <-events:
				if event.State != "url" || event.URL == nil {
					t.Fatalf("first event = %#v, want the sign-in URL", event)
				}
				parsed, err := url.Parse(*event.URL)
				if err != nil {
					t.Fatal(err)
				}
				state = parsed.Query().Get("state")
			case err := <-done:
				t.Fatalf("authorize ended before publishing its URL: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("authorize never published its URL")
			}
			query := url.Values{}
			for key, value := range test.params {
				if value == "@state" {
					value = state
				}
				query.Set(key, value)
			}
			response, err := http.Get("http://127.0.0.1:8989/login?" + query.Encode())
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			if string(body) != test.want {
				t.Fatalf("callback page = %q, want %q", body, test.want)
			}
			cancel()
			<-done
		})
	}
}

func TestSignInWaitExpirySaysTheLinkExpired(t *testing.T) {
	provider := newTestProvider(t, Options{DataDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, _, err := provider.authorize(ctx)
	if err == nil || !strings.Contains(err.Error(), "expired after 5 minutes") {
		t.Fatalf("wait expiry error = %v, want the expired-link sentence", err)
	}
}

func TestTransientFailureSeparatesLibrespotRefusalsFromNetwork(t *testing.T) {
	for _, test := range []struct {
		name      string
		err       error
		transient bool
	}{
		{name: "accesspoint refusal", err: fmt.Errorf("failed authenticating accesspoint with stored credentials: %w",
			&ap.AccesspointLoginError{Message: &spotifypb.APLoginFailed{ErrorCode: spotifypb.ErrorCode_BadCredentials.Enum()}})},
		{name: "login5 refusal", err: fmt.Errorf("failed authenticating with login5: %w", &login5.LoginError{Code: login5pb.LoginError_INVALID_CREDENTIALS})},
		{name: "login5 outage", err: fmt.Errorf("failed authenticating with login5: %w", &login5.HTTPError{StatusCode: http.StatusServiceUnavailable}), transient: true},
		{name: "login5 client error", err: fmt.Errorf("failed authenticating with login5: %w", &login5.HTTPError{StatusCode: http.StatusBadRequest})},
		{name: "accesspoint dial", err: fmt.Errorf("failed getting accesspoint from resolver: %w",
			&url.Error{Op: "Get", URL: "https://apresolve.spotify.com", Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}}), transient: true},
		{name: "restore deadline", err: fmt.Errorf("failed connecting: %w", context.DeadlineExceeded), transient: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := transientFailure(classifySignIn(test.err)); got != test.transient {
				t.Fatalf("transient = %v, want %v", got, test.transient)
			}
		})
	}
}

func TestAccesspointRefusalSaysWhy(t *testing.T) {
	refusal := func(code spotifypb.ErrorCode) string {
		err := fmt.Errorf("failed authenticating with accesspoint: %w", &ap.AccesspointLoginError{Message: &spotifypb.APLoginFailed{ErrorCode: code.Enum()}})
		return classifySignIn(err).Error()
	}
	if got := refusal(spotifypb.ErrorCode_PremiumAccountRequired); !strings.Contains(got, "Premium") {
		t.Fatalf("a free account reads %q, it should say Premium is needed", got)
	}
	if bad, other := refusal(spotifypb.ErrorCode_BadCredentials), refusal(spotifypb.ErrorCode_InvalidAppKey); bad == other {
		t.Fatalf("bad credentials read like any other refusal: %q", bad)
	}
}

// waitOAuthPortFree waits for an earlier test's cancelled sign-in flow to let
// go of the callback port, which the registered redirect pins to 8989.
func waitOAuthPortFree(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		listener, err := net.Listen("tcp", "127.0.0.1:8989")
		if err == nil {
			listener.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the OAuth callback port stayed busy: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
