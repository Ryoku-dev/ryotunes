package spotify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/devgianlu/go-librespot/audio"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

type fakeWeb struct{ warm, forgot int }

func (f *fakeWeb) Stream(uri string) (model.Stream, error) { return model.Stream{URL: uri}, nil }
func (f *fakeWeb) Warm()                                   { f.warm++ }
func (f *fakeWeb) Forget() error                           { f.forgot++; return nil }

func TestRefusedKeysMoveToTheWebPlayer(t *testing.T) {
	refused := fmt.Errorf("request key: %w", &audio.KeyProviderError{Code: 1})
	web := &fakeWeb{}
	p := newTestProvider(t, Options{DataDir: t.TempDir(), Web: web, Log: slog.Default()})

	if stream, err, ok := p.refusedKey("x", refused); !ok || err != nil || stream.URL != "spotify:track:x" {
		t.Fatalf("a refused key: %v %v %v", stream, err, ok)
	}
	if _, _, ok := p.refusedKey("x", context.DeadlineExceeded); ok || p.webOnly() {
		t.Fatal("a slow answer is not a refusal, and one refusal is one song")
	}
	p.refusedKey("x", nil)
	p.refusedKey("x", refused)
	p.Warm()
	if p.webOnly() || web.warm != 0 {
		t.Fatal("a key in between starts the count again")
	}
	p.refusedKey("y", refused)
	p.Warm()
	if !p.webOnly() || web.warm != 1 {
		t.Fatal("two refusals in a row should settle it")
	}
	// the next start opens the player ahead, and still asks for one key
	again := newTestProvider(t, Options{DataDir: filepath.Dir(p.root), Web: web, Log: slog.Default()})
	again.Warm()
	if web.warm != 2 || again.webOnly() {
		t.Fatalf("after a restart: warmed %d times, web only %v", web.warm, again.webOnly())
	}
	again.refusedKey("z", nil)
	if fileExists(again.refusedPath) {
		t.Fatal("a key that works again must be remembered too")
	}
	if err := p.SignOut(); err != nil || web.forgot != 1 || p.webOnly() {
		t.Fatalf("sign-out: %v, forgot %d", err, web.forgot)
	}

	p = newTestProvider(t, Options{DataDir: t.TempDir(), Log: slog.Default()})
	if _, _, ok := p.refusedKey("x", refused); ok || !errors.Is(mapProviderError(refused), refused) {
		t.Fatal("without a web player the refusal must stay an error")
	}
}
