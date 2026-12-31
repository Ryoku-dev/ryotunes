package daemon

import (
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/provider/subsonic"
)

// What the desktop media controls are given never holds the media key.
func TestPublicArtworkHoldsNoMediaKey(t *testing.T) {
	const key = "the-media-key"
	kv := provider.MapKV{"subsonic_media_key": key}
	p, err := subsonic.New(subsonic.Options{KV: kv})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	port, _ := kv.Get("subsonic_port")
	cover := "http://127.0.0.1:" + port + "/" + key + "/subsonic-cover/server/c1"
	now := &model.PlaybackTrack{VideoID: "subsonic:track:server:s1", Thumbnail: &cover}
	got := (&App{Subsonic: p}).publicArtwork(model.PlaybackSnapshot{Now: now})
	public := *got.Now.Thumbnail
	if strings.Contains(public, key) || !strings.HasSuffix(public, "/subsonic-cover/server/c1") {
		t.Fatalf("published %q", public)
	}
	if *now.Thumbnail != cover {
		t.Fatal("the app's own copy was changed")
	}
}
