package downloads

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

type fakeMatchSearcher struct {
	spotifyID, title, artists string
	result                    string
	err                       error
}

func (f *fakeMatchSearcher) Match(_ context.Context, spotifyID, title, artists string) (string, error) {
	f.spotifyID, f.title, f.artists = spotifyID, title, artists
	return f.result, f.err
}

func TestResolveTargetSpotifyMatch(t *testing.T) {
	job := model.DownloadEntry{Source: "YouTube match for Spotify", VideoID: "spotify:track:abc", Title: "Song Title", Artists: "Artist Name"}
	t.Run("passes the job identity", func(t *testing.T) {
		f := &fakeMatchSearcher{result: "dQw4w9WgXcQ"}
		m := &Manager{searcher: f}
		target, err := m.resolveTarget(context.Background(), job)
		if err != nil || target != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
			t.Fatalf("resolveTarget = %q, %v", target, err)
		}
		if f.spotifyID != job.VideoID || f.title != job.Title || f.artists != job.Artists {
			t.Fatalf("searcher saw %q, %q, %q; want the job's id, title and artists", f.spotifyID, f.title, f.artists)
		}
	})
	t.Run("no match fails the job", func(t *testing.T) {
		m := &Manager{searcher: &fakeMatchSearcher{err: fmt.Errorf("%w: no YouTube match for this Spotify track", provider.ErrNotFound)}}
		if _, err := m.resolveTarget(context.Background(), job); !errors.Is(err, provider.ErrNotFound) {
			t.Fatalf("resolveTarget error = %v, want ErrNotFound", err)
		}
	})
	t.Run("no searcher fails instead of ytsearch1", func(t *testing.T) {
		m := &Manager{}
		target, err := m.resolveTarget(context.Background(), job)
		if err == nil || target != "" {
			t.Fatalf("resolveTarget = %q, %v; want an error, not an unchecked search", target, err)
		}
	})
}
