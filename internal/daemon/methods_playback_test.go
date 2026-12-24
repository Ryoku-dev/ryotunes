package daemon

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/player"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/provider/spotify"
	"github.com/ryoku-dev/ryotunes/internal/queue"
)

// A pasted Spotify link carries only the id, so play must fetch the metadata
// before queueing instead of storing a blank row.
func TestSpotifyPlayItemFillsBareTrack(t *testing.T) {
	bare := model.Track{VideoID: "spotify:track:t1"}
	filled := model.Track{VideoID: "spotify:track:t1", Title: "Stone in the water", Artists: "Kite Assembly"}
	lookupErr := errors.New("lookup failed")
	for _, test := range []struct {
		name    string
		item    model.Track
		lookup  func(context.Context, string) (model.Track, error)
		want    model.Track
		wantErr error
	}{
		{name: "bare track filled", item: bare, lookup: func(_ context.Context, uri string) (model.Track, error) {
			if uri != bare.VideoID {
				t.Errorf("lookup uri = %q, want %q", uri, bare.VideoID)
			}
			return filled, nil
		}, want: filled},
		{name: "lookup failure errors", item: bare, lookup: func(context.Context, string) (model.Track, error) {
			return model.Track{}, lookupErr
		}, wantErr: lookupErr},
		{name: "titled spotify passes through", item: filled, lookup: func(context.Context, string) (model.Track, error) {
			t.Error("lookup called for a track that already has a title")
			return model.Track{}, nil
		}, want: filled},
		{name: "youtube passes through", item: model.Track{VideoID: "abc123"}, lookup: func(context.Context, string) (model.Track, error) {
			t.Error("lookup called for a YouTube track")
			return model.Track{}, nil
		}, want: model.Track{VideoID: "abc123"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := spotifyPlayItem(context.Background(), test.item, test.lookup)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("err = %v, want %v", err, test.wantErr)
			}
			if test.wantErr == nil && !reflect.DeepEqual(got, test.want) {
				t.Fatalf("item = %+v, want %+v", got, test.want)
			}
		})
	}
}

// Without a signed-in Spotify the bare track must error, not enter the queue
// as a blank row that Now Playing, MPRIS and history would all record.
func TestPlayBareSpotifyTrackErrorsWhenSignedOut(t *testing.T) {
	client, err := spotify.New(spotify.Options{DataDir: t.TempDir(), Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	q, err := queue.New(queue.Options{
		Player: &ratingsTransport{events: make(chan player.Event)}, Registry: provider.NewRegistry(),
		Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(q.Close)
	app := &App{Spotify: client, Queue: q}
	bare := model.Track{VideoID: "spotify:track:t1"}
	if _, err := play(context.Background(), app, protocol.PlayParams{Item: bare}); !errors.Is(err, provider.ErrSignInRequired) {
		t.Fatalf("play err = %v, want sign-in required", err)
	}
	if _, err := playAt(context.Background(), app, protocol.PlayAtParams{Item: bare}); !errors.Is(err, provider.ErrSignInRequired) {
		t.Fatalf("playAt err = %v, want sign-in required", err)
	}
	if items := q.Snapshot().Items; len(items) != 0 {
		t.Fatalf("queue holds %+v, want no blank row", items)
	}
}

// A card of a Spotify or TIDAL song takes its sound from the same recording
// on YouTube; every other song's own stream is used as it is.
func TestShareTakesASongsSoundFromWhereThereIsOne(t *testing.T) {
	asked := ""
	match := func(_ context.Context, id, title, artists string) (string, error) {
		asked = id + "|" + title + "|" + artists
		return "yt123456789", nil
	}
	for _, id := range []string{"spotify:track:t1", "tidal:track:9"} {
		got, err := streamTrack(context.Background(), model.Track{VideoID: id, Title: "Song", Artists: "Artist"}, match)
		if err != nil || got.VideoID != "yt123456789" || asked != id+"|Song|Artist" {
			t.Errorf("%s: %+v, %v, asked %q", id, got, err, asked)
		}
		if _, err := streamTrack(context.Background(), model.Track{VideoID: id}, match); !errors.Is(err, provider.ErrUnsupported) {
			t.Errorf("%s with no title: %v", id, err)
		}
	}
	asked = ""
	own := model.Track{VideoID: "abc123", IsUpload: true}
	if got, err := streamTrack(context.Background(), own, match); err != nil || !reflect.DeepEqual(got, own) || asked != "" {
		t.Errorf("a YouTube upload became %+v, %v", got, err)
	}
}
