package downloads

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestBuildYTDLPArgsFormats(t *testing.T) {
	tests := []struct {
		name   string
		format model.DownloadFormat
		want   []string
	}{
		{name: "original", format: model.DownloadOriginal, want: []string{"--audio-format", "best"}},
		{name: "mp3", format: model.DownloadMP3, want: []string{"--audio-format", "mp3", "--audio-quality", "320K"}},
		{name: "opus", format: model.DownloadOpus, want: []string{"--audio-format", "opus", "--audio-quality", "160K"}},
		{name: "flac", format: model.DownloadFLAC, want: []string{"--audio-format", "flac", "--postprocessor-args", "ExtractAudio:-sample_fmt s16"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			args := buildYTDLPArgs("/tmp/stage", test.format, true, "target", "")
			if !containsSequence(args, test.want) {
				t.Fatalf("argv %q does not contain %q", args, test.want)
			}
			common := []string{"--ignore-config", "--no-plugin-dirs", "--no-playlist", "--no-exec", "--no-continue", "--newline", "--no-color", "--progress", "--progress-delta", "0.4"}
			if !reflect.DeepEqual(args[:len(common)], common) {
				t.Fatalf("common argv = %q", args[:len(common)])
			}
			if !containsSequence(args, []string{"--embed-metadata", "--", "target"}) {
				t.Fatalf("terminal argv = %q", args)
			}
		})
	}
}

func TestParseProgress(t *testing.T) {
	tests := []struct {
		line string
		want int
		ok   bool
	}{
		{"[download]  12.6% of 3MiB", 13, true},
		{"[download] 100.0% of 3MiB", 99, true},
		{"[download] Destination: song", 0, false},
		{"[ExtractAudio] 50.0%", 0, false},
	}
	for _, test := range tests {
		got, ok := parseProgress(test.line)
		if got != test.want || ok != test.ok {
			t.Errorf("parseProgress(%q) = %d, %v; want %d, %v", test.line, got, ok, test.want, test.ok)
		}
	}
}

func TestSanitizeAndCollisionSuffix(t *testing.T) {
	if got := sanitizeComponent(" ../A/B:*?  Song\t. "); got != "_A_B___ Song" {
		t.Fatalf("sanitizeComponent = %q", got)
	}
	long := strings.Repeat("界", 50)
	if got := sanitizeComponent(long); len(got) > 120 || !strings.HasSuffix(got, "界") {
		t.Fatalf("UTF-8 bound failed: %q (%d bytes)", got, len(got))
	}
	base := filepath.Join("music", "Artist - Song.mp3")
	if got := collisionPath(base, 0); got != base {
		t.Fatalf("zero suffix = %q", got)
	}
	if got := collisionPath(base, 7); got != filepath.Join("music", "Artist - Song (7).mp3") {
		t.Fatalf("collision suffix = %q", got)
	}
}

func TestAdmissionCountsReservedCancelledAttempt(t *testing.T) {
	manager := &Manager{
		jobs: []model.DownloadEntry{
			{ID: "queued", Status: model.DownloadStatusQueued},
			{ID: "cancelled", Status: model.DownloadStatusCancelled},
			{ID: "done", Status: model.DownloadStatusCompleted},
		},
		running: map[string]*attempt{"cancelled": {cancel: make(chan struct{})}},
	}
	if got := manager.admissionLocked(); got != 2 {
		t.Fatalf("admission = %d, want queued + reserved = 2", got)
	}
}

func TestLoadedSettingsFallback(t *testing.T) {
	settings := normalizeLoadedSettings(model.DownloadSettings{Path: "/tmp/music", Format: "future", Workers: 12})
	if settings.Format != model.DownloadOriginal {
		t.Fatalf("format = %q", settings.Format)
	}
	if settings.Workers != 4 {
		t.Fatalf("workers = %d", settings.Workers)
	}
}

func TestMetadataBlockPicture(t *testing.T) {
	var pngBytes bytes.Buffer
	picture := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	picture.Set(0, 0, color.NRGBA{R: 255, A: 255})
	if err := png.Encode(&pngBytes, picture); err != nil {
		t.Fatal(err)
	}
	encoded, err := encodeMetadataBlockPicture(pngBytes.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	block, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	cursor := 0
	readUint32 := func() uint32 {
		value := binary.BigEndian.Uint32(block[cursor : cursor+4])
		cursor += 4
		return value
	}
	if got := readUint32(); got != 3 {
		t.Fatalf("picture type = %d", got)
	}
	mimeLength := int(readUint32())
	mime := string(block[cursor : cursor+mimeLength])
	cursor += mimeLength
	if mime != "image/png" || readUint32() != 0 {
		t.Fatalf("mime/description = %q", mime)
	}
	width, height, depth, colours := readUint32(), readUint32(), readUint32(), readUint32()
	if width != 3 || height != 2 || depth != 32 || colours != 0 {
		t.Fatalf("geometry = %dx%d depth=%d colours=%d", width, height, depth, colours)
	}
	dataLength := int(readUint32())
	if dataLength != len(pngBytes.Bytes()) || !bytes.Equal(block[cursor:], pngBytes.Bytes()) {
		t.Fatal("picture payload differs")
	}
}
func TestCompletedDownloadResolvesToExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Saved track.opus")
	if err := os.WriteFile(path, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{jobs: []model.DownloadEntry{{
		VideoID: "video-id", Status: model.DownloadStatusCompleted, FilePath: &path,
	}}}
	manager.rebuildFileIndexLocked()
	stream, ok := manager.Stream("video-id")
	if !ok {
		t.Fatal("completed download did not resolve")
	}
	parsed, err := url.Parse(stream.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "file" || parsed.Path != path {
		t.Fatalf("stream URL = %q", stream.URL)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, ok := manager.Stream("video-id"); ok {
		t.Fatal("missing download must fall back to provider resolution")
	}
}

func TestDownloadedStreamLookupDoesNotWaitForManagerLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Saved track.opus")
	if err := os.WriteFile(path, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{jobs: []model.DownloadEntry{{
		VideoID: "video-id", Status: model.DownloadStatusCompleted, FilePath: &path,
	}}}
	manager.rebuildFileIndexLocked()
	manager.mu.Lock()
	result := make(chan bool, 1)
	go func() {
		_, ok := manager.Stream("video-id")
		result <- ok
	}()
	select {
	case ok := <-result:
		if !ok {
			t.Fatal("completed download did not resolve")
		}
	case <-time.After(time.Second):
		t.Fatal("stream lookup waited for the manager lock")
	}
	manager.mu.Unlock()
}

func containsSequence(values, sequence []string) bool {
	for index := range values {
		if index+len(sequence) <= len(values) && reflect.DeepEqual(values[index:index+len(sequence)], sequence) {
			return true
		}
	}
	return false
}

const fakeYTDLP = `#!/bin/sh
# Stands in for yt-dlp: needs --cookies to pass, records what it saw.
cookies=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--cookies" ]; then cookies="$2"; fi
  echo "$1" >> "$FAKE_ARGS"
  shift
done
if [ -n "$cookies" ]; then
  stat -c %a "$cookies" > "$FAKE_MODE"
  cp "$cookies" "$FAKE_JAR"
  exit 0
fi
echo "ERROR: [youtube] abc: Sign in to confirm your age. Use --cookies-from-browser or --cookies for the authentication." >&2
exit 1
`

func signedInFixture(t *testing.T, body string, signedIn bool) (*Manager, map[string]string, *[]string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "yt-dlp")
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"FAKE_ARGS": filepath.Join(dir, "args"), "FAKE_MODE": filepath.Join(dir, "mode"), "FAKE_JAR": filepath.Join(dir, "jar"),
		"FAKE_NOISE": filepath.Join(dir, "noise"), "FAKE_STOPPED": filepath.Join(dir, "stopped"),
	}
	for key, value := range files {
		t.Setenv(key, value)
	}
	var written []string
	manager := &Manager{ytdlp: script, progressAt: map[string]time.Time{}, log: slog.Default()}
	manager.cookies = func() (string, func()) {
		if !signedIn {
			return "", func() {}
		}
		path := filepath.Join(dir, "cookies.txt")
		if err := os.WriteFile(path, []byte(".youtube.com\tTRUE\t/\tTRUE\t0\tSID\tsecret-value\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		written = append(written, path)
		return path, func() { _ = os.Remove(path) }
	}
	return manager, files, &written
}

// loudSignInYTDLP stands for a yt-dlp that exits while a long error page is still on
// its way out, so the request for a sign-in is the last text in flight.
const loudSignInYTDLP = `#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "--cookies" ]; then exit 0; fi
done
cat "$FAKE_NOISE" >&2 &
exit 1
`

const loudSignInPage = "ERROR: [youtube] abc: Sign in to confirm you are not a bot. Use --cookies-from-browser or --cookies for the authentication."

// lingeringYTDLP stands for a yt-dlp that keeps working until something stops it.
const lingeringYTDLP = `#!/bin/sh
trap 'echo stopped >> "$FAKE_STOPPED"' TERM
echo "[download]  10.0% of 3MiB"
sleep 30
`

func TestSignInRequestSurvivesALongErrorPage(t *testing.T) {
	manager, files, written := signedInFixture(t, loudSignInYTDLP, true)
	noise := strings.Repeat("x", 1<<20) + "\n" + loudSignInPage + "\n"
	if err := os.WriteFile(files["FAKE_NOISE"], []byte(noise), 0o600); err != nil {
		t.Fatal(err)
	}
	job := model.DownloadEntry{ID: "job", Settings: model.DownloadSettings{Format: model.DownloadOriginal}}
	stage := t.TempDir()
	target := "https://www.youtube.com/watch?v=abc"
	stderr, err := manager.download(context.Background(), job, stage, target, "")
	if err == nil {
		t.Fatal("the signed-out run ends with exit 1 and must report it")
	}
	if !strings.Contains(stderr, "Sign in to confirm") {
		t.Fatalf("lost the last line of stderr, tail ends with %q", tail(stderr, 60))
	}
	if len(stderr) != 8192 {
		t.Fatalf("stderr tail = %d bytes, want the last 8192", len(stderr))
	}
	if _, err := manager.downloadSigned(context.Background(), job, stage, target); err != nil {
		t.Fatalf("download with the session: %v", err)
	}
	if len(*written) != 1 {
		t.Fatalf("cookie files written = %d, want 1 (only after the sign-in error)", len(*written))
	}
}

func tail(value string, count int) string {
	if len(value) > count {
		return value[len(value)-count:]
	}
	return value
}

func TestProcessStreamSplitsLinesAcrossWrites(t *testing.T) {
	var lines []string
	stream := &processStream{lineFn: func(line string) { lines = append(lines, line) }}
	if _, err := stream.Write([]byte("[download]  4")); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Write([]byte("0.0% of 3MiB\n[download] Destination: song")); err != nil {
		t.Fatal(err)
	}
	stream.finish()
	if len(lines) != 2 || lines[0] != "[download]  40.0% of 3MiB" || lines[1] != "[download] Destination: song" {
		t.Fatalf("lines = %q", lines)
	}
}

func TestDownloadIsNotHeldByAChildKeepingStderrOpen(t *testing.T) {
	manager, _, _ := signedInFixture(t, `#!/bin/sh
# Stands for a yt-dlp that finishes and leaves a child holding the error stream.
sleep 5 &
exit 0
`, false)
	done := make(chan error, 1)
	go func() {
		_, err := manager.download(context.Background(), model.DownloadEntry{ID: "job"}, t.TempDir(), "https://example.com/a", "")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("a leftover child must not fail a download that exited with 0: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("still waiting for the streams three seconds after yt-dlp exited")
	}
}

func TestCancelledDownloadStopsTheProcessGroup(t *testing.T) {
	manager, files, _ := signedInFixture(t, lingeringYTDLP, false)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	done := make(chan error, 1)
	go func() {
		_, err := manager.download(ctx, model.DownloadEntry{ID: "job"}, t.TempDir(), "https://example.com/a", "")
		done <- err
	}()
	var err error
	select {
	case err = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the cancelled download did not give up within three seconds")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled download error = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(files["FAKE_STOPPED"]); err != nil {
		t.Fatalf("the download was never asked to stop: %v", err)
	}
}

func TestSignInErrorRetriesWithSessionCookiesAndRemovesThem(t *testing.T) {
	manager, files, written := signedInFixture(t, fakeYTDLP, true)
	job := model.DownloadEntry{ID: "job", Settings: model.DownloadSettings{Format: model.DownloadOriginal}}
	if _, err := manager.downloadSigned(context.Background(), job, t.TempDir(), "https://www.youtube.com/watch?v=abc"); err != nil {
		t.Fatalf("download with session: %v", err)
	}
	if len(*written) != 1 {
		t.Fatalf("cookie files written = %d, want 1 (only after the sign-in error)", len(*written))
	}
	if _, err := os.Stat((*written)[0]); !os.IsNotExist(err) {
		t.Fatalf("cookie file survived the job: %v", err)
	}
	if mode, _ := os.ReadFile(files["FAKE_MODE"]); strings.TrimSpace(string(mode)) != "600" {
		t.Fatalf("cookie file mode = %q", mode)
	}
	args, _ := os.ReadFile(files["FAKE_ARGS"])
	if strings.Contains(string(args), "secret-value") || !strings.Contains(string(args), "--cookies\n") {
		t.Fatalf("argv leaks the session or lacks --cookies: %q", args)
	}
}

func TestSessionCookiesAreNotUsedForOtherHostsOrWhenSignedOut(t *testing.T) {
	manager, _, written := signedInFixture(t, fakeYTDLP, true)
	job := model.DownloadEntry{ID: "job", Settings: model.DownloadSettings{Format: model.DownloadOriginal}}
	if _, err := manager.downloadSigned(context.Background(), job, t.TempDir(), "https://soundcloud.com/a/b"); err == nil {
		t.Fatal("SoundCloud download must stay signed out and fail here")
	}
	if len(*written) != 0 {
		t.Fatal("cookie file written for a SoundCloud item")
	}
	manager, _, written = signedInFixture(t, fakeYTDLP, false)
	if _, err := manager.downloadSigned(context.Background(), job, t.TempDir(), "https://www.youtube.com/watch?v=abc"); err == nil {
		t.Fatal("signed-out download keeps today's behaviour and fails")
	}
	if len(*written) != 0 {
		t.Fatal("cookie file written while signed out")
	}
}
