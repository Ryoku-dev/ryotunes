package subsonic

import (
	"context"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"net/url"
	"slices"
	"strings"

	"github.com/ryoku-dev/ryotunes/internal/model"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

const (
	// sonicExtension is advertised by a server that can compare how songs
	// sound, Navidrome with a similarity plugin for one.
	sonicExtension = "sonicSimilarity"
	autoplayCount  = 20
	radioCount     = 50
)

// supports reports whether the server offers an OpenSubsonic extension. The
// answer is kept until the next sign in; an unreachable server is asked again.
func (p *Provider) supports(ctx context.Context, name string) bool {
	s, err := p.current()
	if err != nil {
		return false
	}
	p.mu.RLock()
	known, server := p.extensions, p.extServer
	p.mu.RUnlock()
	if server == s.Server {
		return known[name]
	}
	out, err := p.api(ctx, "getOpenSubsonicExtensions", nil)
	if err != nil {
		p.log.Debug("subsonic: extensions were not read", "error", err)
		if ctx.Err() != nil || errors.Is(err, baseprovider.ErrOffline) {
			return false
		}
	}
	known = map[string]bool{}
	for _, e := range out.Extensions {
		known[e.Name] = true
	}
	p.mu.Lock()
	p.extensions, p.extServer = known, s.Server
	p.mu.Unlock()
	return known[name]
}

// similar returns songs like one song, leaving out those in skip. It asks the
// sonic analysis directly where there is one, which is quicker, and falls back
// to the call every server has when that gives nothing new.
func (p *Provider) similar(ctx context.Context, songID string, count int, skip map[string]bool) ([]model.Track, error) {
	values := url.Values{"id": {songID}, "count": {fmt.Sprint(count)}}
	if p.supports(ctx, sonicExtension) {
		out, err := p.api(ctx, "getSonicSimilarTracks", values)
		if err == nil {
			songs := make([]song, 0, len(out.SonicMatch))
			for _, match := range out.SonicMatch {
				songs = append(songs, match.Entry)
			}
			if found := unseen(p.tracks(songs), skip); len(found) != 0 {
				return found, nil
			}
		} else {
			p.log.Info("subsonic: sonic similarity failed", "error", err)
		}
	}
	out, err := p.api(ctx, "getSimilarSongs", values)
	if err != nil {
		return nil, err
	}
	return unseen(p.tracks(out.SimilarSongs.Song), skip), nil
}

func unseen(tracks []model.Track, skip map[string]bool) []model.Track {
	return slices.DeleteFunc(tracks, func(t model.Track) bool { return skip[t.VideoID] })
}

// Next returns similar songs not already played, where the server has any.
func (p *Provider) Next(ctx context.Context, seed model.Track, played []string) ([]model.Track, error) {
	id, err := p.serverID(seed.VideoID, trackPrefix)
	if err != nil {
		return nil, err
	}
	skip := map[string]bool{seed.VideoID: true}
	for _, id := range played {
		skip[id] = true
	}
	return p.similar(ctx, id, autoplayCount, skip)
}

// StartRadio starts a station from a song, album, artist or playlist. A song
// opens its own station; a playlist's is built from one of its songs.
func (p *Provider) StartRadio(ctx context.Context, _, id string) ([]model.Track, string, error) {
	var items []model.Track
	var err error
	switch {
	case strings.HasPrefix(id, trackPrefix):
		items, err = p.songRadio(ctx, id)
	case strings.HasPrefix(id, playlistPrefix):
		var page model.PlaylistPage
		if page, err = p.Playlist(ctx, id, model.PlaylistSortDefault, false); err == nil && len(page.Items) != 0 {
			items, err = p.songRadio(ctx, page.Items[mrand.IntN(len(page.Items))].VideoID)
		}
	default:
		prefix := albumPrefix
		if strings.HasPrefix(id, artistPrefix) {
			prefix = artistPrefix
		}
		var raw string
		if raw, err = p.serverID(id, prefix); err != nil {
			return nil, "", err
		}
		var out response
		if out, err = p.api(ctx, "getSimilarSongs", url.Values{"id": {raw}, "count": {fmt.Sprint(radioCount)}}); err == nil {
			items = p.tracks(out.SimilarSongs.Song)
		}
	}
	if err != nil {
		return nil, "", err
	}
	if len(items) == 0 {
		return nil, "", fmt.Errorf("%w: the server found nothing similar", baseprovider.ErrNotFound)
	}
	return items, "", nil
}

// songRadio is the song followed by those like it, or nothing when none are.
func (p *Provider) songRadio(ctx context.Context, trackID string) ([]model.Track, error) {
	id, err := p.serverID(trackID, trackPrefix)
	if err != nil {
		return nil, err
	}
	out, err := p.api(ctx, "getSong", url.Values{"id": {id}})
	if err != nil {
		return nil, err
	}
	like, err := p.similar(ctx, id, radioCount, map[string]bool{trackID: true})
	if err != nil || len(like) == 0 {
		return nil, err
	}
	return append(p.tracks([]song{out.Song}), like...), nil
}

var _ baseprovider.Radio = (*Provider)(nil)
