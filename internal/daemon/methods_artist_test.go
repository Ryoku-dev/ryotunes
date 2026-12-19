package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

func TestSetArtistSubscribedValidatesID(t *testing.T) {
	_, err := setArtistSubscribed(context.Background(), &App{}, protocol.SetArtistSubscribedParams{Subscribed: true})
	if err == nil {
		t.Fatal("empty artist id was accepted")
	}
}

// fakeArtistProvider answers only what setArtistSubscribed asks of it.
type fakeArtistProvider struct {
	provider.Provider
	id model.Provider
}

func (f *fakeArtistProvider) ID() model.Provider { return f.id }

type fakeArtistSubscriber struct {
	fakeArtistProvider
	calls []protocol.SetArtistSubscribedParams
}

func (f *fakeArtistSubscriber) SetArtistSubscribed(_ context.Context, channelID string, subscribed bool) error {
	f.calls = append(f.calls, protocol.SetArtistSubscribedParams{ID: channelID, Subscribed: subscribed})
	return nil
}

func TestSetArtistSubscribedRoutesToTheArtistsProvider(t *testing.T) {
	spotify := &fakeArtistSubscriber{fakeArtistProvider: fakeArtistProvider{id: model.ProviderSpotify}}
	youtube := &fakeArtistSubscriber{fakeArtistProvider: fakeArtistProvider{id: model.ProviderYouTube}}
	// SoundCloud has no artist following; it must stay unsupported, not error elsewhere.
	soundcloud := &fakeArtistProvider{id: model.ProviderSoundCloud}
	a := &App{Providers: provider.NewRegistry(spotify, youtube, soundcloud)}
	for _, test := range []struct {
		id      string
		want    *fakeArtistSubscriber
		wantErr bool
	}{
		{id: "spotify:artist:abc", want: spotify},
		{id: "UCchannel", want: youtube},
		{id: "sc:user:12", wantErr: true},
	} {
		result, err := setArtistSubscribed(context.Background(), a, protocol.SetArtistSubscribedParams{ID: test.id, Subscribed: true})
		if test.wantErr {
			if !errors.Is(err, provider.ErrUnsupported) {
				t.Fatalf("%s: err = %v, want unsupported", test.id, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", test.id, err)
		}
		if !result.Subscribed || len(test.want.calls) != 1 || test.want.calls[0].ID != test.id || !test.want.calls[0].Subscribed {
			t.Fatalf("%s: result %+v, calls %+v", test.id, result, test.want.calls)
		}
	}
}
