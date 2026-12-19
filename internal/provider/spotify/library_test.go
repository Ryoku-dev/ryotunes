package spotify

import (
	"errors"
	"slices"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	providerapi "github.com/ryoku-dev/ryotunes/internal/provider"
)

// LikedIDs lists the liked song ids from a finished read, and reports an error
// when the Liked Songs section failed so the daemon retries instead of
// stamping every song indifferent from a stale or empty read.
func TestLikedIDs(t *testing.T) {
	entry := libraryEntry{Liked: true, Library: model.Library{Liked: []model.Track{
		{VideoID: "spotify:track:a"}, {VideoID: "spotify:track:b"},
	}}}
	ids, err := likedIDs(entry)
	if err != nil || !slices.Equal(ids, []string{"spotify:track:a", "spotify:track:b"}) {
		t.Fatalf("ids = %v, err %v", ids, err)
	}
	failed := libraryEntry{Liked: false, likedErr: providerapi.ErrUnavailable}
	if _, err := likedIDs(failed); !errors.Is(err, providerapi.ErrUnavailable) {
		t.Fatalf("failed section err = %v, want ErrUnavailable", err)
	}
}