package subsonic

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

func TestRadioAndAutoplay(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		sonic, broken bool
		match         string
		autoplay      []string
		calls         []string
	}{
		"sonic server":             {sonic: true, match: "a", autoplay: []string{"a"}, calls: []string{"getOpenSubsonicExtensions", "getSonicSimilarTracks", "getSonicSimilarTracks"}},
		"plain server":             {autoplay: []string{"b"}, calls: []string{"getOpenSubsonicExtensions", "getSimilarSongs", "getSimilarSongs"}},
		"sonic call fails":         {sonic: true, broken: true, autoplay: []string{"b"}, calls: []string{"getOpenSubsonicExtensions", "getSonicSimilarTracks", "getSimilarSongs", "getSonicSimilarTracks", "getSimilarSongs"}},
		"sonic has only old songs": {sonic: true, match: "seed", autoplay: []string{"b"}, calls: []string{"getOpenSubsonicExtensions", "getSonicSimilarTracks", "getSimilarSongs", "getSonicSimilarTracks", "getSimilarSongs"}},
	} {
		var calls []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			method := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/rest/"), ".view")
			body := ""
			if method != "ping" && method != "getSong" {
				calls = append(calls, method)
			}
			switch method {
			case "getOpenSubsonicExtensions":
				if c.sonic {
					body = `,"openSubsonicExtensions":[{"name":"sonicSimilarity","versions":[1]}]`
				}
			case "getSonicSimilarTracks":
				if c.broken {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				body = `,"sonicMatch":[{"entry":{"id":"` + c.match + `"},"similarity":0.9}]`
			case "getSimilarSongs":
				body = `,"similarSongs":{"song":[{"id":"b"}]}`
			case "getSong":
				body = `,"song":{"id":"seed"}`
			}
			io.WriteString(w, `{"subsonic-response":{"status":"ok"`+body+`}}`)
		}))
		p := newProvider(t, server, baseprovider.MapKV{})
		if err := signIn(t, p, server.URL, testPassword); err != nil {
			t.Fatal(err)
		}
		ids := func(tracks []model.Track) []string {
			out := []string{}
			for _, t := range tracks {
				out = append(out, strings.TrimPrefix(t.VideoID, p.id(trackPrefix, "")))
			}
			return out
		}
		next, err := p.Next(ctx, model.Track{VideoID: p.id(trackPrefix, "seed")}, nil)
		if err != nil || !slices.Equal(ids(next), c.autoplay) {
			t.Errorf("%s: autoplay %v, %v", name, ids(next), err)
		}
		station, _, err := p.StartRadio(ctx, "track", p.id(trackPrefix, "seed"))
		if err != nil || !slices.Equal(ids(station), append([]string{"seed"}, c.autoplay...)) {
			t.Errorf("%s: radio %v, %v", name, ids(station), err)
		}
		if !slices.Equal(calls, c.calls) {
			t.Errorf("%s: calls %v", name, calls)
		}
		for _, id := range []string{p.id(albumPrefix, "al"), p.id(artistPrefix, "ar")} {
			if got, _, err := p.StartRadio(ctx, "album", id); err != nil || !slices.Equal(ids(got), []string{"b"}) {
				t.Errorf("%s: radio from %s: %v, %v", name, id, ids(got), err)
			}
		}
		if _, _, err := p.StartRadio(ctx, "album", "spotify:album:x"); !errors.Is(err, baseprovider.ErrNotFound) && err == nil {
			t.Errorf("%s: a foreign id was accepted", name)
		}
		server.Close()
	}
}
