package webplayer

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveWidevineSetup needs Chromium and the network: RYOTUNES_LIVE=1.
func TestLiveWidevineSetup(t *testing.T) {
	if os.Getenv("RYOTUNES_LIVE") == "" {
		t.Skip("set RYOTUNES_LIVE=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	profile := t.TempDir()
	started := time.Now()
	if err := fetchWidevine(ctx, findBrowser(), profile); err != nil {
		t.Fatal(err)
	}
	t.Logf("ready after %s", time.Since(started))
}
