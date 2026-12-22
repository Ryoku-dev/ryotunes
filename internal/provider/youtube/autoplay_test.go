package youtube

import (
	"net/http"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestQueueBylines(t *testing.T) {
	rows := parseTracks(browseRoot(t, `{"contents":[
 {"playlistPanelVideoRenderer":{"videoId":"song","title":"Title","shortBylineText":{"simpleText":"Singer"},"longBylineText":{"runs":[
 {"text":"Singer","navigationEndpoint":{"browseEndpoint":{"browseId":"UC1"}}},{"text":" & "},{"text":"Guest","navigationEndpoint":{"browseEndpoint":{"browseId":"UC2"}}},{"text":" • "},{"text":"Album","navigationEndpoint":{"browseEndpoint":{"browseId":"MPRE1"}}},{"text":" • 2025"}]} }},
 {"playlistPanelVideoRenderer":{"videoId":"video","title":"Clip","shortBylineText":{"runs":[{"text":"Band"}]},"longBylineText":{"runs":[{"text":"Band"},{"text":" • "},{"text":"1M views"},{"text":" • "},{"text":"10K likes"}]}}}
 ]}`))
	if len(rows) != 2 {
		t.Fatal(len(rows))
	}
	s, v := rows[0], rows[1]
	if s.Artists != "Singer, Guest" || len(s.ArtistRuns) != 2 || s.ArtistID == nil || *s.ArtistID != "UC1" || s.Album == nil || *s.Album != "Album" || s.AlbumID == nil || *s.AlbumID != "MPRE1" {
		t.Errorf("song byline: %+v", s)
	}
	if v.Artists != "Band" || v.Album != nil || v.PlayCount == nil || *v.PlayCount != "1M views" || v.Likes == nil || *v.Likes != "10K likes" {
		t.Errorf("video byline: %+v", v)
	}
}

func TestNextVideoOnlyMix(t *testing.T) {
	c := newSessionTestClient(t, signedInKV("", ""), &fakeCookieSource{}, routeYouTube(func(_, _ string) *http.Response {
		return jsonResponse(http.StatusOK, `{"contents":[{"playlistPanelVideoRenderer":{"videoId":"seed","title":"Seed","musicVideoType":"MUSIC_VIDEO_TYPE_OMV"}},{"playlistPanelVideoRenderer":{"videoId":"seen","title":"Seen","musicVideoType":"MUSIC_VIDEO_TYPE_OMV"}},{"playlistPanelVideoRenderer":{"videoId":"next","title":"Next","musicVideoType":"MUSIC_VIDEO_TYPE_OMV"}}]}`)
	}), nil)
	defer c.Close()
	got, err := c.Next(t.Context(), model.Track{VideoID: "seed"}, []string{"seen"})
	if err != nil || len(got) != 1 || got[0].VideoID != "next" || !got[0].IsVideo {
		t.Fatalf("got %v, %v", got, err)
	}
}
