package youtube

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider/browsercookies"
	"golang.org/x/net/http/httpguts"
)

const ytdlpCookiePrefix = "ryotunes-ytdlp-cookies-"

var runYTDLP = func(ctx context.Context, args []string) ([]byte, error) {
	return exec.CommandContext(ctx, "yt-dlp", args...).Output()
}

// prepareYTDLPCookieFile writes the signed-in browser session for yt-dlp.
// The returned cleanup always removes the file. A signed-out client gets an
// empty path and a no-op cleanup.
func (c *Client) prepareYTDLPCookieFile() (string, func()) {
	cookies := c.ytdlpCookies()
	if len(cookies) == 0 {
		return "", func() {}
	}
	path, err := writeYTDLPCookieFile(cookies)
	if err != nil {
		return "", func() {}
	}
	return path, func() { _ = os.Remove(path) }
}

// DownloadCookieFile is prepareYTDLPCookieFile for the download manager.
func (c *Client) DownloadCookieFile() (string, func()) { return c.prepareYTDLPCookieFile() }

// RemoveStaleCookieFiles deletes cookie files a crashed daemon left behind.
// Call it before any yt-dlp run starts.
func RemoveStaleCookieFiles() {
	matches, _ := filepath.Glob(filepath.Join(protocol.RuntimeDir(), ytdlpCookiePrefix+"*"))
	for _, path := range matches {
		_ = os.Remove(path)
	}
}

func (c *Client) ytdlpCookies() []browsercookies.Cookie {
	c.mu.RLock()
	cookie := c.cookie
	source := c.cookieSource
	storeReader := c.cookies
	c.mu.RUnlock()
	if cookie == "" {
		return nil
	}
	if source != nil && storeReader != nil {
		if selected := readYTDLPStoreCookies(storeReader, *source); len(selected) > 0 {
			return selected
		}
	}
	return cookiesFromYouTubeHeader(cookie)
}

func readYTDLPStoreCookies(source CookieSource, session browsercookies.SessionSource) []browsercookies.Cookie {
	store, err := source.Resolve(session)
	if err != nil {
		return nil
	}
	cookies, err := source.Read(store, "youtube.com", "google.com")
	if err != nil {
		return nil
	}
	return filterYTDLPCookies(cookies, session.Container, time.Now())
}

func filterYTDLPCookies(cookies []browsercookies.Cookie, container string, now time.Time) []browsercookies.Cookie {
	selected := make([]browsercookies.Cookie, 0, len(cookies))
	for _, cookie := range cookies {
		if ytdlpCookieEligible(cookie, container, now) {
			selected = append(selected, cookie)
		}
	}
	return selected
}

func ytdlpCookieEligible(cookie browsercookies.Cookie, container string, now time.Time) bool {
	if cookie.Container != container || cookie.Partitioned {
		return false
	}
	if !cookie.Expires.IsZero() && !cookie.Expires.After(now) {
		return false
	}
	if !ytdlpCookieHost(cookie.Host) {
		return false
	}
	if cookie.Name == "" || !httpguts.ValidHeaderFieldName(cookie.Name) {
		return false
	}
	if strings.ContainsAny(cookie.Name, "\t\r\n") || strings.ContainsAny(cookie.Value, "\t\r\n;") {
		return false
	}
	return httpguts.ValidHeaderFieldValue(cookie.Name + "=" + cookie.Value)
}

func ytdlpCookieHost(host string) bool {
	host = strings.ToLower(strings.TrimPrefix(host, "."))
	return host == "youtube.com" || strings.HasSuffix(host, ".youtube.com") ||
		host == "google.com" || strings.HasSuffix(host, ".google.com")
}

func cookiesFromYouTubeHeader(header string) []browsercookies.Cookie {
	var cookies []browsercookies.Cookie
	for _, part := range strings.Split(header, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		cookie := browsercookies.Cookie{Name: name, Value: value, Host: ".youtube.com", Path: "/"}
		if ytdlpCookieEligible(cookie, "", time.Now()) {
			cookies = append(cookies, cookie)
		}
	}
	return cookies
}

func writeYTDLPCookieFile(cookies []browsercookies.Cookie) (string, error) {
	dir := protocol.RuntimeDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, ytdlpCookiePrefix)
	if err != nil {
		return "", err
	}
	path := file.Name()
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		os.Remove(path)
		return "", err
	}
	if _, err := file.WriteString(netscapeCookies(cookies)); err != nil {
		file.Close()
		os.Remove(path)
		return "", err
	}
	if err := file.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

func netscapeCookies(cookies []browsercookies.Cookie) string {
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n")
	for _, cookie := range cookies {
		domain := cookie.Host
		includeSubdomains := "FALSE"
		if strings.HasPrefix(domain, ".") {
			includeSubdomains = "TRUE"
		}
		path := cookie.Path
		if path == "" {
			path = "/"
		}
		expiry := int64(0)
		if !cookie.Expires.IsZero() {
			expiry = cookie.Expires.Unix()
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\tTRUE\t%d\t%s\t%s\n", domain, includeSubdomains, path, expiry, cookie.Name, cookie.Value)
	}
	return b.String()
}

func ytdlpArgs(proxy, cookieFile, videoID string) []string {
	args := []string{"-J", "--no-playlist", "-f", "bestaudio"}
	if proxy != "" {
		args = append(args, "--proxy", proxy)
	}
	if cookieFile != "" {
		args = append(args, "--cookies", cookieFile)
	}
	// shortcut: youtube.com watch URLs skipped web_music and finished sooner, but those stream links often 403 on the open-ended range mpv uses; switch when a youtube.com client returns a link that opens.
	return append(args, "https://music.youtube.com/watch?v="+videoID)
}
