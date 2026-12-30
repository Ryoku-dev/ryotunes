package art

import "testing"

func TestSubsonicCoversAskForTheDrawnSize(t *testing.T) {
	const cover = "http://127.0.0.1:4000/key/subsonic-cover/ab/c1"
	for size, want := range map[int]string{64: "?size=64", 384: "?size=384", 1024: "?size=600"} {
		if got := highResolutionSource(cover, size); got != cover+want {
			t.Errorf("size %d: %s", size, got)
		}
	}
	const elsewhere = "https://example.com/subsonic-cover/1"
	if got := highResolutionSource(elsewhere, 64); got != elsewhere {
		t.Errorf("rewrote %s", got)
	}
}
