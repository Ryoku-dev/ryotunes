package downloads

import (
	"slices"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestSubsonicDownloadsStayOnThisComputer(t *testing.T) {
	if source, err := sourceOf("subsonic:track:0123456789ab:0vJpY8QH"); err != nil || source != subsonicSource {
		t.Fatalf("sourceOf = %q, %v", source, err)
	}
	for address, want := range map[string]bool{
		"http://127.0.0.1:4000/key/stream/1": true,
		"http://127.0.0.1.example.com/x":     false,
		"https://music.example.com/x":        false,
	} {
		if loopbackTarget(address) != want {
			t.Errorf("loopbackTarget(%q) = %v", address, !want)
		}
	}
	// The address holds a secret, so it must not end up in the file's tags.
	args := buildYTDLPArgs("stage", model.DownloadOriginal, true, "http://127.0.0.1:4000/key/stream/1", "")
	if slices.Contains(args, "--embed-metadata") || !slices.Contains(args, "--proxy") {
		t.Fatalf("args = %v", args)
	}
	if slices.ContainsFunc(args, func(arg string) bool { return strings.Contains(arg, "/key/") }) {
		t.Fatalf("the secret is on the command line: %v", args)
	}
}

func TestAnyServerIDDownloadsAndErrorsHideTheRelay(t *testing.T) {
	if _, err := sourceOf("subsonic:track:0123456789ab:music/a b.ü:1"); err != nil {
		t.Fatal(err)
	}
	got := processError("ERROR: Unsupported URL: http://127.0.0.1:4000/0123secret/stream/k/1", nil)
	if strings.Contains(got, "secret") {
		t.Fatalf("error = %q", got)
	}
}
