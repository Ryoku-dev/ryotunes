package subsonic

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// A server that transcodes to MP3, answers Opus with MP3 and ignores AAC.
func TestFormatsAreJudgedByWhatIsSent(t *testing.T) {
	streams := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/getRandomSongs.view":
			io.WriteString(w, `{"subsonic-response":{"status":"ok","randomSongs":{"song":[{"id":"m","suffix":"mp3","bitRate":320},{"id":"nil","suffix":"flac","bitRate":900},{"id":"low","suffix":"flac","duration":100,"bitRate":123},{"id":"mix","suffix":"flac","duration":3600,"bitRate":900},{"id":"long","suffix":"flac","duration":500,"bitRate":900},{"id":"f","suffix":"flac","duration":200,"bitRate":900}]}}}`)
		case "/rest/getSong.view":
			io.WriteString(w, `{"subsonic-response":{"status":"ok","song":{"id":"f","suffix":"flac","bitRate":900}}}`)
		case "/rest/stream.view":
			streams++
			r.ParseForm()
			if r.Form.Get("id") != "f" {
				t.Errorf("probed with %q, want the FLAC", r.Form.Get("id"))
			}
			if r.Form.Get("format") == "aac" {
				w.Header().Set("Content-Type", "audio/flac")
			} else {
				w.Header().Set("Content-Type", "audio/mpeg")
			}
		default:
			io.WriteString(w, `{"subsonic-response":{"status":"ok"}}`)
		}
	}))
	defer server.Close()
	settings := model.Settings{SubsonicFormat: "aac"}
	p, err := New(Options{Settings: func() model.Settings { return settings }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.SignIn(t.Context(), protocol.SubsonicSignInParams{URL: server.URL, Username: "u", Password: "p"}); err != nil {
		t.Fatal(err)
	}
	if got := p.UnsupportedFormats(t.Context()); !slices.Equal(got, []string{"opus", "aac"}) {
		t.Fatalf("unsupported = %v", got)
	}
	// Playback does not wait on the check, and a second look does not ask again.
	for _, format := range formats {
		settings.SubsonicFormat = format
		if _, err := p.Resolve(t.Context(), model.Track{VideoID: p.TrackPrefix() + "f"}, model.QualityHigh); err != nil {
			t.Fatal(err)
		}
	}
	p.UnsupportedFormats(t.Context())
	if streams != 3 {
		t.Errorf("asked %d times, want once per format", streams)
	}
}
