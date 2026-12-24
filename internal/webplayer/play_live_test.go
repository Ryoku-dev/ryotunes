package webplayer_test

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/provider/spotify"
	"github.com/ryoku-dev/ryotunes/internal/webplayer"
)

// TestLivePlay plays real songs on the account in RYOTUNES_LIVE_DATA, a copy
// of a data directory. It takes over the account's playback, so it only runs
// when asked to.
func TestLivePlay(t *testing.T) {
	data := os.Getenv("RYOTUNES_LIVE_DATA")
	if data == "" {
		t.Skip("needs RYOTUNES_LIVE_DATA, a copy of a signed-in data directory")
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	account, err := spotify.New(spotify.Options{DataDir: data, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	defer account.Close()
	if err := account.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	open := func(profile string) *webplayer.Engine {
		return webplayer.New(webplayer.Options{
			Profile: filepath.Join(data, profile), Log: log, User: account.Username,
			Handover: func(ctx context.Context) (string, error) { return account.WebHandover(ctx, webplayer.PlayerPage) },
		})
	}
	e := open("webplayer")
	defer e.Close()

	start := time.Now()
	wait := func(kind player.EventKind, limit time.Duration) player.Event {
		t.Helper()
		deadline := time.After(limit)
		for {
			select {
			case event := <-e.Events():
				t.Logf("%6.2fs %+v", time.Since(start).Seconds(), event)
				if event.Kind == kind {
					return event
				}
				if event.Kind == player.Error {
					_, err := e.Stream("")
					t.Fatal(event.Message, err)
				}
			case <-deadline:
				t.Fatalf("no event %v within %s", kind, limit)
			}
		}
	}
	const first, second = "spotify:track:4uLU6hMCjMI75M1A2tKUQC", "spotify:track:0VjIjW4GlUZAMYd2vXMi3b"
	if err := e.Load(context.Background(), webplayer.StreamFor(first), 0, false); err != nil {
		t.Fatal(err)
	}
	wait(player.FileLoaded, 90*time.Second)
	for range 3 {
		wait(player.Position, 5*time.Second)
	}
	if err := e.Seek(e.Duration() - 12); err != nil {
		t.Fatal(err)
	}
	if !e.Prefetch(webplayer.StreamFor(second)) {
		t.Fatal("lookahead was refused")
	}
	wait(player.EndOfFile, 30*time.Second)
	wait(player.FileLoaded, 5*time.Second)
	wait(player.Position, 5*time.Second)

	// losing Chromium mid-song must cost seconds, not the song
	time.Sleep(4 * time.Second)
	before := e.Position()
	lost := time.Now()
	if out, err := exec.Command("pkill", "-KILL", "-f", "user-data-dir="+filepath.Join(data, "webplayer")).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	wait(player.FileLoaded, 40*time.Second)
	t.Logf("killed at %.1fs, playing again at %.1fs after %s", before, e.Position(), time.Since(lost))
	if after := e.Position(); after < before-1 || after > before+3 {
		t.Fatalf("resumed at %.1f, was at %.1f", after, before)
	}

	// another device of the account takes over: pause, keep the song, and take
	// playback back when the user presses play here
	other := open("other")
	defer other.Close()
	if err := other.Load(context.Background(), webplayer.StreamFor(first), 30, false); err != nil {
		t.Fatal(err)
	}
	wait(player.PauseChanged, 90*time.Second)
	at := e.Position()
	time.Sleep(3 * time.Second)
	if !e.Paused() || e.Idle() || other.Paused() {
		t.Fatalf("paused %v, idle %v, other paused %v", e.Paused(), e.Idle(), other.Paused())
	}
	if err := e.Play(); err != nil {
		t.Fatal(err)
	}
	wait(player.FileLoaded, 20*time.Second)
	if now := e.Position(); now < at-1 || now > at+3 {
		t.Fatalf("back at %.1f, was at %.1f", now, at)
	}
	time.Sleep(2 * time.Second)
	if !other.Paused() {
		t.Fatal("both play at once")
	}
}
