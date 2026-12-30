package subsonic

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

func TestOnlyWhatStartsLikeAudioIsPassedOn(t *testing.T) {
	for body, want := range map[string]bool{
		"#EXTM3U\nhttp://elsewhere/": true, "  <html>": true, "\xef\xbb\xbf[playlist]": true, strings.Repeat("\n", 600): true,
		"\f#EXTM3U": true, "\v<html": true, "\xff\xfe#\x00": true, "\xfe\xff\x00<": true, "#!AMR\n": false, "#!AMR-WB\n": false, "ID3\x04": false, "fLaC": false, "OggS": false, "\xff\xfb": false, "\x00\x00\x00\x20ftyp": false, "": false,
	} {
		if got := notAudio(bufio.NewReader(strings.NewReader(body))); got != want {
			t.Errorf("notAudio(%.12q) = %v, want %v", body, got, want)
		}
	}
}

// Neither the current song nor the held one reaches the player as a playlist,
// however the server answers.
func TestAPlaylistIsNeverPassedToThePlayer(t *testing.T) {
	const list = "#EXTM3U\nhttp://127.0.0.1:9/elsewhere\n"
	for _, test := range []struct {
		name, body string
		part, held bool
	}{
		{"a part from the start", list, true, false},
		{"the held song", list, false, true},
		{"no header", "http://127.0.0.1:9/elsewhere", false, false},
		{"no header, held", "http://127.0.0.1:9/elsewhere", false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := audioServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "audio/x-mpegurl")
				if test.part && r.Header.Get("Range") != "" {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(test.body)-1, len(test.body)))
					w.WriteHeader(http.StatusPartialContent)
				}
				io.WriteString(w, test.body)
			})
			address := p.streamURL("s1", false)
			if test.held {
				p.Fetch(model.Stream{URL: address})
			}
			req, _ := http.NewRequest(http.MethodGet, address, nil)
			req.Header.Set("Range", "bytes=0-")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			kind := resp.Header.Get("Content-Type")
			if strings.Contains(kind, "mpegurl") || resp.StatusCode < 300 && strings.HasPrefix(test.body, "#") {
				t.Fatalf("passed on: %d %q", resp.StatusCode, kind)
			}
		})
	}
}

// The second address was typed for one server; another's sign-in must not reach it.
func TestTheAlternativeIsForgottenWithItsServer(t *testing.T) {
	forgot := 0
	var calls []string
	one, two := recorder(t, &calls), recorder(t, &calls)
	p, err := New(Options{KV: baseprovider.MapKV{}, ForgetAlternative: func() { forgot++ }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	in := func(url string) {
		t.Helper()
		if err := p.SignIn(context.Background(), protocol.SubsonicSignInParams{URL: url, Username: "tester", Password: testPassword}); err != nil {
			t.Fatal(err)
		}
	}
	in(one.URL)
	in(one.URL)
	if forgot != 0 {
		t.Fatal("forgotten on signing in to the same server")
	}
	in(two.URL)
	if forgot != 1 {
		t.Fatalf("another server: forgotten %d times, want 1", forgot)
	}
	if err := p.SignOut(); err != nil || forgot != 2 {
		t.Fatalf("sign out: %v, forgotten %d times, want 2", err, forgot)
	}
}

// The downloader must not be left to read a response to see whether it is a page.
func TestADownloadIsAlwaysCalledAudio(t *testing.T) {
	p := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		io.WriteString(w, "fLaC\x00")
	})
	resp, err := http.Get(p.streamURL("s1", false) + "&original=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if kind := resp.Header.Get("Content-Type"); !strings.HasPrefix(kind, "audio/") {
		t.Fatalf("called %q", kind)
	}
}
