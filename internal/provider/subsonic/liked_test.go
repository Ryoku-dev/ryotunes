package subsonic

import (
	"context"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// A like makes several parts of the window ask for the list at once; the server
// is asked once, and again after the next rating.
func TestTheLikedListIsReadOncePerRating(t *testing.T) {
	var calls []string
	p := signedIn(t, &calls)
	ctx := context.Background()
	open := func() {
		t.Helper()
		if _, err := p.Playlist(ctx, model.SubsonicLikedPlaylistID, "", false); err != nil {
			t.Fatal(err)
		}
	}
	reads := func() (n int) {
		for _, call := range calls {
			if strings.HasPrefix(call, "getStarred2") {
				n++
			}
		}
		return n
	}
	open()
	open()
	if _, err := p.LikedIDs(ctx); err != nil {
		t.Fatal(err)
	}
	if got := reads(); got != 1 {
		t.Fatalf("read %d times for two openings, want 1", got)
	}
	if err := p.Rate(ctx, p.id(trackPrefix, "1"), model.RatingLike); err != nil {
		t.Fatal(err)
	}
	open()
	if got := reads(); got != 2 {
		t.Fatalf("read %d times after a rating, want 2", got)
	}
}

// Callers waiting on a read that fails are told so, and do not each wait for
// the server again. The next to ask after that does try.
func TestAFailedLikedReadIsSharedByThoseWaiting(t *testing.T) {
	var reads atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "getStarred2") {
			reads.Add(1)
			<-release
			http.Error(w, "no", http.StatusBadRequest)
			return
		}
		io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
	}))
	defer server.Close()
	p := newProvider(t, server, baseprovider.MapKV{})
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	var all sync.WaitGroup
	var failed atomic.Int32
	for range 3 {
		all.Go(func() {
			if _, err := p.LikedIDs(context.Background()); err != nil {
				failed.Add(1)
			}
		})
	}
	time.Sleep(100 * time.Millisecond) // all three are asking
	close(release)
	all.Wait()
	if reads.Load() != 1 || failed.Load() != 3 {
		t.Fatalf("%d reads and %d failures, want 1 and 3", reads.Load(), failed.Load())
	}
	if _, err := p.LikedIDs(context.Background()); err == nil || reads.Load() != 2 {
		t.Fatalf("after the failure: %d reads, %v", reads.Load(), err)
	}
}
