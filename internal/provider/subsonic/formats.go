package subsonic

import (
	"context"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Formats are what a server can be asked to transcode to.
var formats = []string{"mp3", "opus", "aac"}

// probeWait bounds the check of one format, and probeLongest the song, in
// seconds, that a server is made to transcode for it.
const (
	probeWait    = 10 * time.Second
	probeLongest = 10 * 60
	probeRate    = 128
)

// UnsupportedFormats lists the formats the signed-in server answers with
// something else.
func (p *Provider) UnsupportedFormats(ctx context.Context) []string {
	unsupported := []string{}
	for _, format := range formats {
		if p.ignores(ctx, format) {
			unsupported = append(unsupported, format)
		}
	}
	return unsupported
}

// ignores asks for one song in format and reads only what kind of audio comes
// back. False means it was honoured, or could not be told. No list of servers
// is kept, so one whose setup differs is judged by what it does. Only the
// settings page asks: playback must never wait on this.
func (p *Provider) ignores(ctx context.Context, format string) bool {
	p.probeMu.Lock()
	defer p.probeMu.Unlock()
	// Read after waiting, so a switch of account meanwhile is seen.
	s, err := p.current()
	if err != nil {
		return false
	}
	key := s.Salt + "/" + format
	if known, ok := p.probed[key]; ok {
		return known
	}
	ctx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()
	out, err := p.api(ctx, "getRandomSongs", url.Values{"size": {"100"}})
	if err != nil {
		return false
	}
	// A song already in the format, or in a container named like it, would
	// prove nothing. FLAC is the clearest, then WAV.
	same := map[string][]string{"mp3": {"mp3"}, "opus": {"opus", "ogg", "oga"}, "aac": {"aac", "m4a", "mp4"}}[format]
	rank := func(suffix string) int {
		switch {
		case suffix == "flac":
			return 3
		case suffix == "wav":
			return 2
		case suffix == "" || slices.Contains(same, suffix):
			return 0
		}
		return 1
	}
	var pick song
	for _, candidate := range out.RandomSongs.Song {
		// A file already under the bit rate asked for may be sent as it is,
		// which would prove nothing either.
		if candidate.Duration <= 0 || candidate.Duration > probeLongest || candidate.BitRate <= probeRate {
			continue
		}
		// Of equally telling songs, the shortest is the least work.
		better, best := rank(strings.ToLower(candidate.Suffix)), rank(strings.ToLower(pick.Suffix))
		if better > best || better == best && better > 0 && candidate.Duration < pick.Duration {
			pick = candidate
		}
	}
	if pick.ID == "" {
		return false
	}
	values := s.values()
	values.Set("id", string(pick.ID))
	transcode(values, format, strconv.Itoa(probeRate))
	server := p.address(ctx, s)
	// These credentials must not follow a switch to another server's address.
	if now, err := p.current(); err != nil || now.Salt != s.Salt {
		return false
	}
	resp, err := p.ask(ctx, http.MethodGet, server, "stream", values, http.Header{})
	if err != nil {
		return false
	}
	resp.Body.Close()
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	major, sent, _ := strings.Cut(kind, "/")
	// An error page or an unnamed stream says nothing about the format.
	if resp.StatusCode != http.StatusOK || major != "audio" && kind != "application/ogg" {
		return false
	}
	honoured := map[string][]string{"mp3": {"mpeg", "mp3"}, "opus": {"ogg", "opus"}, "aac": {"aac", "aacp", "mp4", "m4a"}}[format]
	ignored := !slices.Contains(honoured, strings.TrimPrefix(sent, "x-"))
	if p.probed == nil {
		p.probed = map[string]bool{}
	}
	p.probed[key] = ignored
	return ignored
}
