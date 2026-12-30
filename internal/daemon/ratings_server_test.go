package daemon

import "testing"

func TestAnotherServersSongsHaveNoKnownRating(t *testing.T) {
	b := newRatingBook()
	epoch := b.beginLoad("subsonic", "")
	b.speakOnlyFor("subsonic", "subsonic:track:here:")
	b.finishLoad("subsonic", "", epoch, nil)
	if got := b.Rating("subsonic:track:here:1"); got == nil {
		t.Fatal("this server's song has no rating")
	}
	if got := b.Rating("subsonic:track:there:1"); got != nil {
		t.Fatalf("another server's song rated %v", *got)
	}
}
