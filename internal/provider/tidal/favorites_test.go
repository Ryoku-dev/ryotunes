package tidal

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// Liking a TIDAL track adds it to the account's favorites and clearing the like
// takes it back out, in the shape TIDAL's favorites API reads.
func TestTidalRateAddsAndRemovesFavorites(t *testing.T) {
	t.Parallel()
	type call struct{ method, path, country, form string }
	var seen []call
	client, err := New(Options{HTTPClient: &http.Client{Transport: tidalAuthRoundTrip(func(request *http.Request) (*http.Response, error) {
		var body []byte
		if request.Body != nil {
			body, _ = io.ReadAll(request.Body)
		}
		seen = append(seen, call{request.Method, request.URL.Path, request.URL.Query().Get("countryCode"), string(body)})
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	refresh := "refresh"
	client.auth = &Auth{AccessToken: "token", RefreshToken: &refresh, ExpiresAt: time.Now().Add(time.Hour).Unix(), UserID: 42, CountryCode: "AU", Entitlement: "hires"}

	if err := client.Rate(context.Background(), "tidal:track:7", model.RatingLike); err != nil {
		t.Fatal(err)
	}
	if err := client.Rate(context.Background(), "tidal:track:7", model.RatingIndifferent); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 {
		t.Fatalf("requests = %+v", seen)
	}
	if seen[0].method != http.MethodPost || seen[0].path != "/v1/users/42/favorites/tracks" || seen[0].form != "trackId=7" || seen[0].country != "AU" {
		t.Fatalf("like request = %+v", seen[0])
	}
	if seen[1].method != http.MethodDelete || seen[1].path != "/v1/users/42/favorites/tracks/7" || seen[1].country != "AU" {
		t.Fatalf("unlike request = %+v", seen[1])
	}
}

func TestTidalLikedIDs(t *testing.T) {
	t.Parallel()
	liked := `{"limit":100,"offset":0,"totalNumberOfItems":2,"items":[
		{"item":{"id":7,"title":"Song Seven"}},
		{"item":{"id":8,"title":"Song Eight"}}]}`
	client, err := New(Options{HTTPClient: &http.Client{Transport: tidalAuthRoundTrip(func(request *http.Request) (*http.Response, error) {
		body := ""
		if strings.HasSuffix(request.URL.Path, "/users/42/favorites/tracks") {
			body = liked
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	refresh := "refresh"
	client.auth = &Auth{AccessToken: "token", RefreshToken: &refresh, ExpiresAt: time.Now().Add(time.Hour).Unix(), UserID: 42, CountryCode: "AU", Entitlement: "hires"}

	ids, err := client.LikedIDs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != "tidal:track:7" || ids[1] != "tidal:track:8" {
		t.Fatalf("liked ids = %v", ids)
	}
}

func TestTidalRateRefusals(t *testing.T) {
	t.Parallel()
	requests, code := 0, http.StatusForbidden
	client, err := New(Options{HTTPClient: &http.Client{Transport: tidalAuthRoundTrip(func(*http.Request) (*http.Response, error) {
		requests++
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	refresh := "refresh"
	for _, code = range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests, http.StatusInternalServerError} {
		client.auth = &Auth{AccessToken: "token", RefreshToken: &refresh, ExpiresAt: time.Now().Add(time.Hour).Unix(), UserID: 42, CountryCode: "AU", Entitlement: "hires"}
		if client.Rate(context.Background(), "tidal:track:7", model.RatingLike) == nil {
			t.Errorf("a like TIDAL refused with %d counts as done", code)
		}
	}
	requests, code = 0, http.StatusOK
	for _, id := range []string{"spotify:track:7", "soundcloud:tracks:7", "dQw4w9WgXcQ", "7", "tidal:album:7", "tidal:track:"} {
		if client.Rate(context.Background(), id, model.RatingLike) == nil {
			t.Errorf("%q was accepted", id)
		}
	}
	if requests != 0 {
		t.Errorf("%d requests went out for songs that are not on TIDAL", requests)
	}
}
