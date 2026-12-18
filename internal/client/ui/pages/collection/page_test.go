package collection

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/share"
)

// The page reads a card's song, shape and kind back from the name share
// saves it under, lists the newest first and skips files being written.
func TestScanReadsSavedCards(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, age time.Duration) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		_ = os.Chtimes(path, at, at)
	}
	write("Kendrick Lamar - HUMBLE. (story).mp4", time.Hour)
	write("Kendrick Lamar, Jay Rock - Money Trees - Remix (post).gif", time.Minute)
	write("Kendrick Lamar - HUMBLE. (story).mp4.part", 0)
	write("notes.txt", 0)
	got := scan(dir)
	if len(got) != 2 {
		t.Fatalf("scan found %d cards, want 2: %+v", len(got), got)
	}
	first, second := got[0], got[1]
	if first.title != "Money Trees - Remix" || first.artists != "Kendrick Lamar, Jay Rock" || first.shape != "post" || first.kind != share.GIF {
		t.Fatalf("newest card read as %+v", first)
	}
	if second.title != "HUMBLE." || second.shape != "story" || second.kind != share.Video {
		t.Fatalf("older card read as %+v", second)
	}
}
