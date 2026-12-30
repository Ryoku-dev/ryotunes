package downloads

import (
	"strings"
	"testing"
)

// A full disk must not be reported as the server's fault.
func TestSubsonicFailureWording(t *testing.T) {
	for message, want := range map[string]string{
		"ERROR: unable to download video data: HTTP Error 502: Bad Gateway":                        "server did not send",
		"ERROR: unable to write data: [Errno 28] No space left on device":                          "No space left",
		"ERROR: The extracted extension ('wv') is unusual and will be skipped for safety reasons.": "Set the download format to FLAC",
	} {
		if got := subsonicFailure(message); !strings.Contains(got, want) {
			t.Errorf("subsonicFailure(%q) = %q", message, got)
		}
	}
}
