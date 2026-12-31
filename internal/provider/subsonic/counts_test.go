package subsonic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

// searchServer holds so many songs, albums and artists, whatever is asked.
func searchServer(t *testing.T, totals map[string]int, requests *int, ignoreOffset bool) *Provider {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "search3.view") {
			io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
			return
		}
		*requests++
		var lists []string
		for _, kind := range []string{"song", "album", "artist"} {
			count, _ := strconv.Atoi(r.FormValue(kind + "Count"))
			offset, _ := strconv.Atoi(r.FormValue(kind + "Offset"))
			if ignoreOffset {
				offset = 0
			}
			var items []string
			for i := offset; i < min(offset+count, totals[kind]); i++ {
				items = append(items, `{"id":"`+strconv.Itoa(i)+`"}`)
			}
			lists = append(lists, `"`+kind+`":[`+strings.Join(items, ",")+`]`)
		}
		io.WriteString(w, `{"subsonic-response":{"status":"ok","searchResult3":{`+strings.Join(lists, ",")+`}}}`)
	}))
	t.Cleanup(server.Close)
	p := newProvider(t, server, baseprovider.MapKV{})
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSearchCountsAreExact(t *testing.T) {
	ctx := context.Background()
	for _, want := range []model.SearchCounts{
		{},
		{Songs: 1, Albums: 19, Artists: 20},
		{Songs: 21, Albums: 511, Artists: 512},
		{Songs: 513, Albums: 2048, Artists: 3},
		{Songs: 22640, Albums: 1809, Artists: 92},
	} {
		requests := 0
		p := searchServer(t, map[string]int{"song": want.Songs, "album": want.Albums, "artist": want.Artists}, &requests, false)
		got, err := p.SearchCounts(ctx, "q")
		if err != nil || got != want {
			t.Errorf("counts = %+v, %v; want %+v", got, err, want)
		}
		if requests > 24 {
			t.Errorf("%+v took %d requests", want, requests)
		}
		requests = 0
		if _, err := p.SearchCounts(ctx, " Q "); err != nil || requests != 0 {
			t.Errorf("a repeat asked the server %d times, %v", requests, err)
		}
	}
}

func TestSearchCountsStopOnAServerIgnoringOffsets(t *testing.T) {
	requests := 0
	p := searchServer(t, map[string]int{"song": 100}, &requests, true)
	if _, err := p.SearchCounts(context.Background(), "q"); err == nil || requests > 20 {
		t.Fatalf("%d requests, %v", requests, err)
	}
}

func TestAlbumAndArtistSearchPages(t *testing.T) {
	ctx, requests := context.Background(), 0
	p := searchServer(t, map[string]int{"album": 45, "artist": 20}, &requests, false)
	for kind, want := range map[string]int{"albums": 45, "artists": 20} {
		page, err := p.SearchCards(ctx, "q", kind)
		got := len(page.Items)
		for err == nil && page.Continuation != nil {
			page, err = p.SearchCardsMore(ctx, *page.Continuation)
			got += len(page.Items)
		}
		if err != nil || got != want {
			t.Errorf("%s: %d, %v; want %d", kind, got, err, want)
		}
	}
	if _, err := p.SearchCardsMore(ctx, "nonsense"); err == nil {
		t.Error("a bad continuation was accepted")
	}
}
