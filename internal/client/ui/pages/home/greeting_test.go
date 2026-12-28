package home

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestHomeTitleFallsBackToTheLogin(t *testing.T) {
	spotify := func(signedIn bool, name *string) state.State {
		return state.State{Provider: model.ProviderSpotify, Spotify: state.SpotifyState{SpotifyStatus: model.SpotifyStatus{SignedIn: signedIn, Name: name}}}
	}
	for _, test := range []struct {
		name     string
		snapshot state.State
		login    string
		want     string
	}{
		{"account name wins", spotify(true, new("Nero")), "login", "Good afternoon, Nero"},
		{"unknown account name", spotify(true, nil), "login", "Good afternoon, login"},
		{"empty account name", spotify(true, new("")), "login", "Good afternoon, login"},
		{"no name anywhere", spotify(true, nil), "", "Good afternoon"},
		{"signed out", spotify(false, nil), "login", "Good afternoon"},
		{"another service", state.State{Provider: model.ProviderYouTube, Auth: model.Account{SignedIn: true}}, "login", "Good afternoon, login"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := homeTitle(15, test.snapshot, func() string { return test.login }); got != test.want {
				t.Fatalf("title = %q, want %q", got, test.want)
			}
		})
	}
}
