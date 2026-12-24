package state

import (
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"net/url"
	"regexp"
	"strings"
)

// SpotifyLink is the pure parse result for a pasted Spotify link.
type SpotifyLink struct {
	OK      bool
	Kind    string // track, album, playlist or artist
	ID      string // spotify:<kind>:<id>
	Reason  string
	Message string
}

var spotifyLinkKinds = map[string]struct{}{
	"track": {}, "album": {}, "playlist": {}, "artist": {},
}

var spotifyIDPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

// ParseSpotifyLink resolves an open.spotify.com link or a spotify: URI without
// fetching it. Short spotify.link addresses need a redirect, so they are not read here.
func ParseSpotifyLink(input string) SpotifyLink {
	text := strings.TrimSpace(input)
	if text == "" {
		return spotifyLinkFailure("empty", "")
	}
	if len(text) > 4096 {
		return spotifyLinkFailure("invalid", i18n.T("That link is too long."))
	}
	if strings.HasPrefix(text, "spotify:") {
		return parseSpotifyURI(text)
	}
	// Share sheets sometimes drop the scheme; the host is unambiguous.
	if strings.HasPrefix(strings.ToLower(text), "open.spotify.com/") {
		text = "https://" + text
	}
	parsed, err := url.Parse(text)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return spotifyLinkFailure("scheme", i18n.T("Only Spotify links are supported."))
	}
	if parsed.User != nil {
		return spotifyLinkFailure("invalid", i18n.T("Paste a public share link without login details."))
	}
	if strings.ToLower(parsed.Hostname()) != "open.spotify.com" {
		return spotifyLinkFailure("host", i18n.T("Only Spotify links are supported."))
	}
	segments := splitPath(parsed.Path)
	// An optional intl-xx locale prefix sits before the item kind.
	if len(segments) > 0 && strings.HasPrefix(segments[0], "intl-") {
		segments = segments[1:]
	}
	// Embed players share the same item paths under /embed/.
	if len(segments) > 0 && segments[0] == "embed" {
		segments = segments[1:]
	}
	if len(segments) < 2 {
		return spotifyLinkFailure("no-item", i18n.T("That link has no track, album, playlist or artist."))
	}
	return spotifyLinkItem(segments[0], segments[1])
}

func parseSpotifyURI(text string) SpotifyLink {
	parts := strings.Split(text, ":")
	if len(parts) != 3 {
		return spotifyLinkFailure("invalid", i18n.T("That does not look like a Spotify link."))
	}
	return spotifyLinkItem(parts[1], parts[2])
}

func spotifyLinkItem(kind, id string) SpotifyLink {
	if _, ok := spotifyLinkKinds[kind]; !ok {
		return spotifyLinkFailure("no-item", i18n.T("That link is not a track, album, playlist or artist."))
	}
	if !spotifyIDPattern.MatchString(id) {
		return spotifyLinkFailure("bad-id", i18n.T("That does not look like a valid Spotify id."))
	}
	return SpotifyLink{OK: true, Kind: kind, ID: "spotify:" + kind + ":" + id}
}

func spotifyLinkFailure(reason, message string) SpotifyLink {
	return SpotifyLink{Reason: reason, Message: message}
}
