package subsonic

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

// liked reads the account's starred songs.
func (p *Provider) liked(ctx context.Context, max int) (*songList, error) {
	list := &songList{max: max}
	_, err := p.api(ctx, "getStarred2", nil, list)
	return list, err
}

// likedReuse is how long one read of the liked list serves: a like makes the
// side bar and the open pages all ask at once.
const likedReuse = 30 * time.Second

type likedRead struct {
	key    string
	gen    uint64
	list   *songList
	expiry *time.Timer
}

type likedFailure struct {
	key string
	gen uint64
	at  time.Time
	err error
}

// likedShared reads the liked list once for everyone asking. A rating made here
// or another sign-in ends the reuse.
func (p *Provider) likedShared(ctx context.Context) (*songList, error) {
	s, err := p.current()
	if err != nil {
		return nil, err
	}
	key := s.Server + "\x00" + s.Salt
	asked := time.Now()
	select {
	case p.likedLock <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-p.likedLock }()
	// taken before the read, so a rating made during it is not hidden
	gen := p.likedGen.Load()
	if last := p.lastLiked; last != nil && last.key == key && last.gen == gen {
		return last.list, nil
	}
	// whoever waited for a read that failed gets its answer, not another timeout
	if f := p.likedFailed; f != nil && f.key == key && f.gen == gen && f.at.After(asked) {
		return nil, f.err
	}
	list, err := p.liked(ctx, listMax)
	if err != nil {
		if ctx.Err() == nil { // a reader giving up says nothing about the server
			p.likedFailed = &likedFailure{key: key, gen: gen, at: time.Now(), err: err}
		}
		return nil, err
	}
	read := &likedRead{key: key, gen: gen, list: list}
	// a timer left running would hold its list for the rest of the 30 seconds
	if p.lastLiked != nil {
		p.lastLiked.expiry.Stop()
	}
	p.lastLiked = read
	// let the songs go once nobody can want them
	read.expiry = time.AfterFunc(likedReuse, func() {
		p.likedLock <- struct{}{}
		defer func() { <-p.likedLock }()
		if p.lastLiked == read {
			p.lastLiked = nil
		}
	})
	return list, nil
}

// LikedIDs lists the ids of all the account's starred songs.
func (p *Provider) LikedIDs(ctx context.Context) ([]string, error) {
	liked, err := p.likedShared(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(liked.ids))
	for _, id := range liked.ids {
		ids = append(ids, p.id(trackPrefix, id))
	}
	return ids, nil
}

// Rate stars a liked song. Subsonic has no dislike, so anything else unstars.
func (p *Provider) Rate(ctx context.Context, trackID string, rating model.Rating) error {
	id, err := p.serverID(trackID, trackPrefix)
	if err != nil {
		return err
	}
	method := "unstar"
	if rating == model.RatingLike {
		method = "star"
	}
	_, err = p.api(ctx, method, url.Values{"id": {id}})
	p.likedGen.Add(1) // even a failed call may have reached the server
	return err
}

// Scrobble tells the server a song is playing, or, with played, that it
// counts as listened to.
func (p *Provider) Scrobble(ctx context.Context, trackID string, played bool) error {
	id, err := p.serverID(trackID, trackPrefix)
	if err != nil {
		return err
	}
	_, err = p.api(ctx, "scrobble", url.Values{"id": {id}, "submission": {strconv.FormatBool(played)}})
	return err
}

// CreatePlaylist makes an empty playlist on the server.
func (p *Provider) CreatePlaylist(ctx context.Context, title string) (string, error) {
	out, err := p.api(ctx, "createPlaylist", url.Values{"name": {title}})
	if err != nil {
		return "", err
	}
	if out.Playlist.ID == "" {
		// Airsonic answers a bare "ok": the newest list of that name is it.
		listed, err := p.api(ctx, "getPlaylists", nil)
		if err != nil {
			return "", err
		}
		newest := ""
		for _, list := range listed.Playlists.Playlist {
			if list.Name == title && list.Created >= newest {
				newest, out.Playlist.ID = list.Created, list.ID
			}
		}
	}
	if out.Playlist.ID == "" {
		return "", errors.New("Subsonic did not return the new playlist")
	}
	return p.id(playlistPrefix, out.Playlist.ID), nil
}

func (p *Provider) updatePlaylist(ctx context.Context, id string, values url.Values) error {
	raw, err := p.serverID(id, playlistPrefix)
	if err != nil {
		return fmt.Errorf("%w: this playlist can't be edited", baseprovider.ErrUnsupported)
	}
	values.Set("playlistId", raw)
	_, err = p.api(ctx, "updatePlaylist", values)
	return err
}

// EditPlaylist renames a playlist or changes its description or visibility.
func (p *Provider) EditPlaylist(ctx context.Context, id string, name, description *string, public *bool) error {
	values := url.Values{}
	if name != nil {
		values.Set("name", *name)
	}
	if description != nil {
		values.Set("comment", *description)
	}
	if public != nil {
		values.Set("public", strconv.FormatBool(*public))
	}
	return p.updatePlaylist(ctx, id, values)
}

// DeletePlaylist removes a playlist from the server.
func (p *Provider) DeletePlaylist(ctx context.Context, id string) error {
	raw, err := p.serverID(id, playlistPrefix)
	if err != nil {
		return fmt.Errorf("%w: this playlist can't be deleted", baseprovider.ErrUnsupported)
	}
	_, err = p.api(ctx, "deletePlaylist", url.Values{"id": {raw}})
	return err
}

// AddToPlaylist appends a song.
func (p *Provider) AddToPlaylist(ctx context.Context, playlistID, trackID string) error {
	song, err := p.serverID(trackID, trackPrefix)
	if err != nil {
		return err
	}
	return p.updatePlaylist(ctx, playlistID, url.Values{"songIdToAdd": {song}})
}

// RemoveFromPlaylist removes one row. The API takes a position, which an
// earlier removal may have shifted, so the playlist is read again and the
// song is looked for at the row's position first, and elsewhere only if it is
// there once.
func (p *Provider) RemoveFromPlaylist(ctx context.Context, playlistID, trackID, position string) error {
	raw, err := p.serverID(playlistID, playlistPrefix)
	if err != nil {
		return err
	}
	song, err := p.serverID(trackID, trackPrefix)
	if err != nil {
		return err
	}
	p.editMu.Lock()
	defer p.editMu.Unlock()
	list := &songList{}
	if _, err := p.api(ctx, "getPlaylist", url.Values{"id": {raw}}, list); err != nil {
		return err
	}
	entries := list.ids
	index, err := strconv.Atoi(position)
	if err != nil || index < 0 || index >= len(entries) || string(entries[index]) != song {
		// elsewhere now: only a song listed once can still be told apart
		index = -1
		for i, entry := range entries {
			if string(entry) != song {
				continue
			}
			if index >= 0 {
				return fmt.Errorf("%w: the playlist changed on the server, try again", baseprovider.ErrNotFound)
			}
			index = i
		}
	}
	if index < 0 {
		return fmt.Errorf("%w: the song is not in that playlist", baseprovider.ErrNotFound)
	}
	return p.updatePlaylist(ctx, playlistID, url.Values{"songIndexToRemove": {strconv.Itoa(index)}})
}

var (
	_ baseprovider.Rater          = (*Provider)(nil)
	_ baseprovider.PlaylistEditor = (*Provider)(nil)
)

var fileType = regexp.MustCompile(`^[a-z0-9]{1,8}$`)

// DownloadURL is the local address a download reads the original file from.
func (p *Provider) DownloadURL(ctx context.Context, trackID string) (string, error) {
	id, err := p.serverID(trackID, trackPrefix)
	if err != nil {
		return "", err
	}
	out, err := p.api(ctx, "getSong", url.Values{"id": {id}})
	if err != nil {
		return "", err
	}
	// A download keeps the file as it is; its format is a download setting.
	address, _, _ := strings.Cut(p.streamURL(id, false), "?")
	// The address ends in the file's own type, which tells the downloader what
	// it is getting.
	name := "/audio"
	if suffix := strings.ToLower(out.Song.Suffix); fileType.MatchString(suffix) {
		name += "." + suffix
	}
	return address + name + "?original=1", nil
}
