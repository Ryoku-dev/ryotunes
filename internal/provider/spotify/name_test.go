package spotify

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/devgianlu/go-librespot/session"
	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

func TestRecheckKeepsTheNameForTheNextStart(t *testing.T) {
	client, _ := profileServer(t, func(response http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(response, `{"id":"1234567890","display_name":"Nero","product":"premium"}`)
	})
	dir := t.TempDir()
	provider := newTestProvider(t, Options{DataDir: dir, HTTPClient: client})
	owner := new(session.Session)
	provider.installSession(owner, accountProfile{recheckAt: time.Now().Add(-time.Second)})
	if name := provider.Status().Name; name != nil {
		t.Fatalf("name before Spotify answered = %q, want none", *name)
	}
	provider.recheckProfile(context.Background(), owner, fixtureToken)

	restarted := newTestProvider(t, Options{DataDir: dir})
	if got := restarted.readName("1234567890"); got != "Nero" {
		t.Fatalf("name after a restart = %q, want Nero", got)
	}
	if got := restarted.readName("9876543210"); got != "" {
		t.Fatalf("another account got the saved name %q", got)
	}
}

// The reported bug: Spotify rate limits the profile at start and the account
// number took the place of the name.
func TestRateLimitedStartUsesTheSavedNameNotTheNumber(t *testing.T) {
	client, _ := profileServer(t, func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Retry-After", "30")
		response.WriteHeader(http.StatusTooManyRequests)
	})
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client})
	profile, err := provider.namedProfile(context.Background(), "1234567890", fixtureToken)
	if err != nil || profile.DisplayName != "" {
		t.Fatalf("first start name = %q, %v, want none", profile.DisplayName, err)
	}
	owner := new(session.Session)
	provider.installSession(owner, profile)
	if account, err := provider.Account(context.Background()); err != nil || account.Name != nil {
		t.Fatalf("account = %#v, %v, want no name", account, err)
	}

	// An install after an answered profile saves the name for the next start.
	provider.installSession(owner, accountProfile{ID: "1234567890", DisplayName: "Nero", Product: "premium"})
	profile, err = provider.namedProfile(context.Background(), "1234567890", fixtureToken)
	if err != nil || profile.DisplayName != "Nero" {
		t.Fatalf("later start name = %q, %v, want Nero", profile.DisplayName, err)
	}
	if profile, _ = provider.namedProfile(context.Background(), "9876543210", fixtureToken); profile.DisplayName != "" {
		t.Fatalf("another account got the saved name %q", profile.DisplayName)
	}
}

func TestRecoveryAnnouncesOnlyAChangedProfile(t *testing.T) {
	var events []model.SpotifyAuthEvent
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), Events: bus.SinkFunc(func(event string, value any) {
		if event == protocol.EventSpotifyAuth {
			events = append(events, value.(model.SpotifyAuthEvent))
		}
	})})
	owner := new(session.Session)
	provider.installSession(owner, accountProfile{})
	before := provider.Status()
	provider.installSession(owner, accountProfile{ID: "1234567890", DisplayName: "Nero", Product: "premium"})
	provider.announceProfileChange(before)
	if len(events) != 1 || events[0].State != "profile" || events[0].Name == nil || *events[0].Name != "Nero" {
		t.Fatalf("events after a new name = %#v, want one profile event", events)
	}
	provider.announceProfileChange(provider.Status())
	if len(events) != 1 {
		t.Fatalf("an unchanged profile sent an event: %#v", events[1:])
	}
}

func TestSignOutForgetsTheName(t *testing.T) {
	provider := newTestProvider(t, Options{DataDir: t.TempDir()})
	provider.mu.Lock()
	provider.keepNameLocked(accountProfile{ID: "1234567890", DisplayName: "Nero"})
	provider.mu.Unlock()
	if !fileExists(provider.namePath) {
		t.Fatal("the name was not saved")
	}
	if err := provider.SignOut(); err != nil {
		t.Fatal(err)
	}
	if fileExists(provider.namePath) {
		t.Fatal("the name outlived the sign-out")
	}
}

func TestProfileNameIsNeverTheAccountNumber(t *testing.T) {
	for _, test := range []struct{ name, body, want string }{
		{"no name", `{"id":"1234567890","display_name":null,"product":"premium"}`, ""},
		{"number as name", `{"id":"1234567890","display_name":"1234567890","product":"premium"}`, ""},
		{"chosen id as name", `{"id":"nero","display_name":"nero","product":"premium"}`, "nero"},
		{"numeric name of its own", `{"id":"nero","display_name":"1984","product":"premium"}`, "1984"},
	} {
		t.Run(test.name, func(t *testing.T) {
			client, _ := profileServer(t, func(response http.ResponseWriter, _ *http.Request) { fmt.Fprint(response, test.body) })
			provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client})
			profile, _, err := provider.fetchProfile(context.Background(), "fixture-token")
			if err != nil || profile.DisplayName != test.want {
				t.Fatalf("name = %q, %v, want %q", profile.DisplayName, err, test.want)
			}
		})
	}
}

func TestRecoveryAnnouncesARenameOrANewPlan(t *testing.T) {
	nero := accountProfile{ID: "1234567890", DisplayName: "Nero", Product: "premium"}
	renamed, lapsed := nero, nero
	renamed.DisplayName = "Nerone"
	lapsed.Product = "free"
	for _, test := range []struct {
		name        string
		profile     accountProfile
		signOut     bool
		wantName    string
		wantPremium bool
	}{
		{name: "renamed", profile: renamed, wantName: "Nerone", wantPremium: true},
		{name: "new plan", profile: lapsed, wantName: "Nero"},
		{name: "signed out meanwhile", profile: lapsed, signOut: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var events []model.SpotifyAuthEvent
			provider := newTestProvider(t, Options{DataDir: t.TempDir(), Events: bus.SinkFunc(func(event string, value any) {
				if event == protocol.EventSpotifyAuth {
					events = append(events, value.(model.SpotifyAuthEvent))
				}
			})})
			owner := new(session.Session)
			provider.installSession(owner, nero)
			before := provider.Status()
			provider.installSession(owner, test.profile)
			if test.signOut {
				provider.clearSession()
			}
			provider.announceProfileChange(before)
			if test.signOut {
				if len(events) != 0 {
					t.Fatalf("a signed-out account sent %#v", events)
				}
				return
			}
			if len(events) != 1 || events[0].State != "profile" || events[0].Name == nil || *events[0].Name != test.wantName ||
				events[0].Premium == nil || *events[0].Premium != test.wantPremium {
				t.Fatalf("events = %#v, want one profile event for %s, premium %v", events, test.wantName, test.wantPremium)
			}
		})
	}
}

// The accounts Spotify names by their number have no name at all: a re-check
// still has a plan to tell, and must not put the number back.
func TestRecheckOfANamelessAccountSendsThePlanWithoutAName(t *testing.T) {
	client, _ := profileServer(t, func(response http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(response, `{"id":"1234567890","display_name":"1234567890","product":"free"}`)
	})
	var events []model.SpotifyAuthEvent
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client, Events: bus.SinkFunc(func(event string, value any) {
		if event == protocol.EventSpotifyAuth {
			events = append(events, value.(model.SpotifyAuthEvent))
		}
	})})
	owner := new(session.Session)
	provider.installSession(owner, accountProfile{recheckAt: time.Now().Add(-time.Second)})
	provider.recheckProfile(context.Background(), owner, fixtureToken)
	if len(events) != 1 || events[0].Name != nil || events[0].Premium == nil || *events[0].Premium {
		t.Fatalf("events = %#v, want one Free plan event without a name", events)
	}
	if status := provider.Status(); status.Name != nil {
		t.Fatalf("status name = %q, want none", *status.Name)
	}
}

func TestRecoveryAnnouncesTheNewPlanOfANamelessAccount(t *testing.T) {
	var events []model.SpotifyAuthEvent
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), Events: bus.SinkFunc(func(event string, value any) {
		if event == protocol.EventSpotifyAuth {
			events = append(events, value.(model.SpotifyAuthEvent))
		}
	})})
	owner := new(session.Session)
	provider.installSession(owner, accountProfile{Product: "premium"})
	before := provider.Status()
	provider.installSession(owner, accountProfile{Product: "free"})
	provider.announceProfileChange(before)
	provider.announceProfileChange(provider.Status())
	if len(events) != 1 || events[0].Name != nil || events[0].Premium == nil || *events[0].Premium {
		t.Fatalf("events = %#v, want one Free plan event without a name", events)
	}
}

func TestSavedNameFollowsTheLatestOne(t *testing.T) {
	provider := newTestProvider(t, Options{DataDir: t.TempDir()})
	owner := new(session.Session)
	for _, profile := range []accountProfile{
		{ID: "1234567890", DisplayName: "Nero"},
		{ID: "1234567890", DisplayName: "Nerone"},
		{}, // rate limited: nothing to replace it with
	} {
		provider.installSession(owner, profile)
	}
	if got := provider.readName("1234567890"); got != "Nerone" {
		t.Fatalf("saved name = %q, want Nerone", got)
	}
}
