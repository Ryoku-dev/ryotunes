package youtube

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

func TestLibraryFetchesInParallelAndCaches(t *testing.T) {
	var browses atomic.Int32
	httpClient := &http.Client{Transport: authRoundTripper(func(request *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(request.Body)
		var body struct {
			BrowseID string `json:"browseId"`
		}
		_ = json.Unmarshal(raw, &body)
		if strings.Contains(request.URL.Path, "/browse") {
			browses.Add(1)
		}
		switch body.BrowseID {
		case "VLLM":
			return jsonResponse(http.StatusOK, `{"contents":{"musicPlaylistShelfRenderer":{"contents":[]}}}`), nil
		case "FEmusic_liked_playlists":
			return jsonResponse(http.StatusOK, libraryCard("VLPL1", "Mix")), nil
		case "FEmusic_liked_albums":
			return jsonResponse(http.StatusOK, libraryCard("MPREb_album", "Album")), nil
		case "FEmusic_library_corpus_track_artists":
			return jsonResponse(http.StatusOK, libraryCard("UCartist", "Artist")), nil
		default:
			if strings.Contains(request.URL.Path, "edit_playlist") {
				return jsonResponse(http.StatusOK, `{"status":"STATUS_SUCCEEDED"}`), nil
			}
			return jsonResponse(http.StatusOK, `{}`), nil
		}
	})}
	client, err := New(Options{
		KV:         provider.MapKV{"visitor_data": "visitor", cookieKey: "SAPISID=session"},
		HTTPClient: httpClient,
		Log:        slog.New(slog.DiscardHandler),
		DataDir:    t.TempDir(),
		Cookies:    &fakeCookieSource{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	library, err := client.Library(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(library.Playlists) != 1 || library.Playlists[0].ID != "VLPL1" {
		t.Fatalf("playlists = %#v", library.Playlists)
	}
	if len(library.Albums) != 1 || library.Albums[0].ID != "MPREb_album" {
		t.Fatalf("albums = %#v", library.Albums)
	}
	if len(library.Artists) != 1 || library.Artists[0].ID != "UCartist" {
		t.Fatalf("artists = %#v", library.Artists)
	}
	first := browses.Load()
	if first < 4 {
		t.Fatalf("library browses = %d, want at least 4", first)
	}

	if _, err := client.Library(context.Background()); err != nil {
		t.Fatal(err)
	}
	if browses.Load() != first {
		t.Fatalf("cached library browsed again: %d -> %d", first, browses.Load())
	}

	if err := client.AddToPlaylist(context.Background(), "VLPL1", "video1"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Library(context.Background()); err != nil {
		t.Fatal(err)
	}
	if browses.Load() <= first {
		t.Fatal("add did not invalidate the library cache")
	}

	// a like changes the liked list, so it must not come from the cache either
	before := browses.Load()
	if err := client.Rate(context.Background(), "video1", model.RatingLike); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Library(context.Background()); err != nil {
		t.Fatal(err)
	}
	if browses.Load() == before {
		t.Fatal("the library after a like came from the cache")
	}
}

func libraryCard(id, title string) string {
	return `{"contents":[{"musicTwoRowItemRenderer":{"title":{"runs":[{"text":"` + title + `"}]},"navigationEndpoint":{"browseEndpoint":{"browseId":"` + id + `"}}}}]}`
}
