package youtube

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/provider/browsercookies"
)

func TestYTDLPCookieFilterAndNetscape(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cookies := []browsercookies.Cookie{
		{Name: "LOGIN_INFO", Value: "keep", Host: ".youtube.com", Path: "/", Container: "1"},
		{Name: "SID", Value: "google", Host: ".google.com", Path: "/", Container: "1"},
		{Name: "OTHER", Value: "drop-container", Host: ".youtube.com", Path: "/", Container: "2"},
		{Name: "OLD", Value: "expired", Host: ".youtube.com", Path: "/", Container: "1", Expires: now.Add(-time.Hour)},
		{Name: "PART", Value: "partitioned", Host: ".youtube.com", Path: "/", Container: "1", Partitioned: true},
		{Name: "NID", Value: "other-host", Host: ".example.com", Path: "/", Container: "1"},
	}
	selected := filterYTDLPCookies(cookies, "1", now)
	if len(selected) != 2 || selected[0].Name != "LOGIN_INFO" || selected[1].Name != "SID" {
		t.Fatalf("selected = %#v", selected)
	}
	text := netscapeCookies(selected)
	if !strings.HasPrefix(text, "# Netscape HTTP Cookie File\n") {
		t.Fatalf("missing Netscape header: %q", text)
	}
	if !strings.Contains(text, ".youtube.com\tTRUE\t/\tTRUE\t0\tLOGIN_INFO\tkeep\n") {
		t.Fatalf("youtube cookie line missing: %q", text)
	}
	if !strings.Contains(text, ".google.com\tTRUE\t/\tTRUE\t0\tSID\tgoogle\n") {
		t.Fatalf("google cookie line missing: %q", text)
	}
	if strings.Contains(text, "expired") || strings.Contains(text, "partitioned") || strings.Contains(text, "other-host") {
		t.Fatalf("filtered cookies leaked into Netscape file: %q", text)
	}
}

func TestYTDLPArgsCookieModes(t *testing.T) {
	signedOut := ytdlpArgs("", "", "SvNbi7X4fJE")
	if containsArg(signedOut, "--cookies") {
		t.Fatalf("signed-out args = %v", signedOut)
	}
	if signedOut[len(signedOut)-1] != "https://music.youtube.com/watch?v=SvNbi7X4fJE" {
		t.Fatalf("signed-out watch URL = %v", signedOut)
	}
	signedIn := ytdlpArgs("http://127.0.0.1:8080", "/tmp/cookies", "SvNbi7X4fJE")
	if !containsArgPair(signedIn, "--cookies", "/tmp/cookies") || !containsArgPair(signedIn, "--proxy", "http://127.0.0.1:8080") {
		t.Fatalf("signed-in args = %v", signedIn)
	}
	if signedIn[len(signedIn)-1] != "https://music.youtube.com/watch?v=SvNbi7X4fJE" {
		t.Fatalf("signed-in watch URL = %v", signedIn)
	}
	if containsArg(signedIn, "--extractor-args") {
		t.Fatalf("signed-in args pinned a player client: %v", signedIn)
	}
}

func TestPrepareYTDLPCookieFileUsesStoreThenHeader(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)

	store := browsercookies.Store{Kind: browsercookies.Gecko, Path: "zen-profile"}
	source := &fakeCookieSource{
		stores: []browsercookies.Store{store},
		cookies: map[string][]browsercookies.Cookie{
			store.Path: {
				{Name: "LOGIN_INFO", Value: "from-store", Host: ".youtube.com", Path: "/"},
				{Name: "SID", Value: "google-store", Host: ".google.com", Path: "/"},
			},
		},
	}
	client, err := New(Options{
		KV: provider.MapKV{
			"visitor_data":  "visitor",
			cookieKey:       "SAPISID=header-only",
			cookieSourceKey: `{"kind":"gecko","path":"zen-profile"}`,
		},
		Cookies: source,
		DataDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	path, cleanup := client.prepareYTDLPCookieFile()
	if path == "" {
		t.Fatal("signed-in store produced no cookie file")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "LOGIN_INFO\tfrom-store") || !strings.Contains(string(body), "SID\tgoogle-store") {
		t.Fatalf("store cookies missing from file")
	}
	if strings.Contains(string(body), "header-only") {
		t.Fatal("header fallback used while the store was readable")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("cookie file mode = %o", info.Mode().Perm())
	}
	cleanup()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("cookie file remained after cleanup")
	}

	source.missing = map[string]bool{store.Path: true}
	path, cleanup = client.prepareYTDLPCookieFile()
	defer cleanup()
	body, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "SAPISID\theader-only") {
		t.Fatal("unreadable store did not fall back to the in-memory YouTube cookie header")
	}
}

func TestResolveYTDLPRemovesCookieFile(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)

	client, err := New(Options{
		KV:      provider.MapKV{"visitor_data": "visitor", cookieKey: "SAPISID=session"},
		Cookies: &fakeCookieSource{},
		DataDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)

	var seenFile string
	previous := runYTDLP
	runYTDLP = func(_ context.Context, args []string) ([]byte, error) {
		for i := 0; i < len(args)-1; i++ {
			if args[i] == "--cookies" {
				seenFile = args[i+1]
			}
		}
		if seenFile == "" {
			t.Fatal("signed-in yt-dlp run had no --cookies file")
		}
		if _, err := os.Stat(seenFile); err != nil {
			t.Fatalf("cookie file missing during yt-dlp: %v", err)
		}
		return []byte(`{"url":"https://example.invalid/audio","acodec":"opus","abr":128}`), nil
	}
	t.Cleanup(func() { runYTDLP = previous })

	stream, err := client.resolveYTDLP(context.Background(), "SvNbi7X4fJE", model.QualityHigh)
	if err != nil {
		t.Fatal(err)
	}
	if stream.URL == "" {
		t.Fatal("expected a stream URL from the fake yt-dlp output")
	}
	if _, err := os.Stat(seenFile); !os.IsNotExist(err) {
		t.Fatal("cookie file remained after yt-dlp returned")
	}
	matches, err := filepath.Glob(filepath.Join(runtime, "ryotunes", ytdlpCookiePrefix+"*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("leftover cookie files: %v", matches)
	}
}

func TestResolveYTDLPSignedOutHasNoCookieFile(t *testing.T) {
	client, err := New(Options{
		KV:      provider.MapKV{"visitor_data": "visitor"},
		Cookies: &fakeCookieSource{},
		DataDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	previous := runYTDLP
	runYTDLP = func(_ context.Context, args []string) ([]byte, error) {
		if containsArg(args, "--cookies") {
			t.Fatalf("signed-out yt-dlp args = %v", args)
		}
		return []byte(`{"url":"https://example.invalid/audio","acodec":"opus","abr":128}`), nil
	}
	t.Cleanup(func() { runYTDLP = previous })
	if _, err := client.resolveYTDLP(context.Background(), "SvNbi7X4fJE", model.QualityHigh); err != nil {
		t.Fatal(err)
	}
}

func containsArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func containsArgPair(args []string, key, value string) bool {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == key && args[i+1] == value {
			return true
		}
	}
	return false
}

// yt-dlp can fail with the account's cookies on a song it plays without them.
func TestResolveYTDLPRetriesWithoutCookies(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	client, err := New(Options{
		KV:      provider.MapKV{"visitor_data": "visitor", cookieKey: "SAPISID=session"},
		Cookies: &fakeCookieSource{},
		DataDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	previous := runYTDLP
	runYTDLP = func(_ context.Context, args []string) ([]byte, error) {
		if containsArg(args, "--cookies") {
			return nil, os.ErrInvalid
		}
		return []byte(`{"url":"https://example.invalid/audio","acodec":"opus","abr":128}`), nil
	}
	t.Cleanup(func() { runYTDLP = previous })
	if _, err := client.resolveYTDLP(context.Background(), "SvNbi7X4fJE", model.QualityHigh); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveStaleCookieFilesClearsCrashLeftovers(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	dir := filepath.Join(runtime, "ryotunes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, ytdlpCookiePrefix+"leftover")
	keep := filepath.Join(dir, "ryotunesd.sock")
	for _, path := range []string{stale, keep} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	RemoveStaleCookieFiles()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale cookie file survived")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("unrelated runtime file was removed")
	}
}
