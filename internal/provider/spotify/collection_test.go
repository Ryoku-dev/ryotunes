package spotify

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A superseded walk must finish before the new one starts reading, so a
// burst of edits cannot stack up concurrent full collection reads.
func TestLibraryWalksRunOneAtATime(t *testing.T) {
	fake := newFakeSpotify(t)
	release := make(chan struct{})
	releaseWalk := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseWalk)
	secondStarted := make(chan struct{})
	secondRead := sync.OnceFunc(func() { close(secondStarted) })
	fake.busy = func(key string, call int) (int, string) {
		if key == collectionPaging+"?collection&" {
			if call == 1 {
				<-release // hold the first walk's first page
			} else {
				secondRead()
			}
		}
		return 0, ""
	}
	p, sp := fake.provider(t, filepath.Join(t.TempDir(), "library.json"))
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := p.cachedLibrary(t.Context(), sp, "user"); err != nil {
			t.Error(err)
		}
	})
	waitForLibraryWalk(t, p)
	for deadline := time.Now().Add(5 * time.Second); fake.count(collectionPaging+"?collection&") == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the first walk never reached the collection read")
		}
	}
	p.forgetLibrary(false) // an edit supersedes the first walk
	wg.Go(func() {
		if _, err := p.cachedLibrary(t.Context(), sp, "user"); err != nil {
			t.Error(err)
		}
	})
	select {
	case <-secondStarted:
		t.Fatal("the second walk started reading while the first was still in flight")
	case <-time.After(100 * time.Millisecond):
	}
	releaseWalk()
	wg.Wait()
	if n := fake.count(collectionPaging + "?collection&"); n != 2 {
		t.Fatalf("collection read %d times, want one read per walk", n)
	}
	p.libMu.Lock()
	entry := p.libEntry
	p.libMu.Unlock()
	if entry == nil || entry.User != "user" {
		t.Fatalf("cached library = %+v; the second walk must own the cache", entry)
	}
}
