package version

import (
	"os"
	"strconv"
	"testing"
)

// release/test-release-tracks.sh links this test with -X prerelease=true and
// =false and says which it expects in RYOTUNES_WANT_PRERELEASE. Without it,
// an unflagged build must keep following prereleases, as before the flag.
func TestPrereleaseFollowsTheBuildFlag(t *testing.T) {
	want, set := os.LookupEnv("RYOTUNES_WANT_PRERELEASE")
	if !set {
		want = "true"
	}
	if got := strconv.FormatBool(Prerelease()); got != want {
		t.Fatalf("Prerelease() = %s with prerelease=%q, want %s", got, prerelease, want)
	}
}
