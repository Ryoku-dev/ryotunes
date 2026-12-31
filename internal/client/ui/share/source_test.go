package share

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// An address on this computer holds the relay's secret, so the song is piped to
// ffmpeg and its address is not on the command line.
func TestALocalSongIsPipedToFFmpeg(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "audio") }))
	defer server.Close()
	args, body, err := Stream{URL: server.URL + "/the-secret/stream"}.source(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if got, _ := io.ReadAll(body); string(got) != "audio" || !slices.Contains(args, "cache:pipe:0") || strings.Contains(strings.Join(args, " "), "the-secret") {
		t.Fatalf("args = %v, body = %q", args, got)
	}
	if args, body, _ := (Stream{URL: "https://example.com/a"}).source(context.Background()); body != nil || !slices.Contains(args, "https://example.com/a") {
		t.Fatalf("a remote song was not left to ffmpeg: %v", args)
	}
}

// ffmpeg's own M4A has its index at the end, which a plain pipe cannot reach.
func TestAPipedM4AIsHeard(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	file := filepath.Join(t.TempDir(), "a.m4a")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=d=3", file).CombinedOutput(); err != nil {
		t.Skipf("cannot make an M4A: %s", out)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, file) }))
	defer server.Close()
	args, body, err := Stream{URL: server.URL}.source(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	cmd := exec.Command("ffmpeg", append(args, "-f", "s16le", "-")...)
	cmd.Stdin = body
	if pcm, err := cmd.Output(); err != nil || len(pcm) < 100_000 {
		t.Fatalf("decoded %d bytes, %v", len(pcm), err)
	}
}
