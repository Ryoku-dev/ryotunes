package subsonic

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/ryoku-dev/ryotunes/internal/model"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

const (
	trackPrefix    = "subsonic:track:"
	albumPrefix    = "subsonic:album:"
	artistPrefix   = "subsonic:artist:"
	playlistPrefix = "subsonic:playlist:"
)

// flexID reads an id a server sends as a string (Navidrome) or a number.
type flexID string

func (id *flexID) UnmarshalJSON(raw []byte) error {
	if len(raw) != 0 && raw[0] == '"' {
		var s string
		err := json.Unmarshal(raw, &s)
		*id = flexID(s)
		return err
	}
	var n json.Number
	err := json.Unmarshal(raw, &n)
	*id = flexID(n.String())
	return err
}

// number is a count or length. Servers disagree on its JSON type, and one odd
// value must not lose the whole answer; what cannot be read is 0.
type number int

func (n *number) UnmarshalJSON(raw []byte) error {
	f, err := strconv.ParseFloat(strings.Trim(string(raw), `"`), 64)
	if err == nil && f > 0 && f < 1<<31 {
		*n = number(f)
	}
	return nil
}

type response struct {
	Status string `json:"status"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	AlbumList2 struct {
		Album []album `json:"album"`
	} `json:"albumList2"`
	Album     album    `json:"album"`
	Artist    artist   `json:"artist"`
	Song      song     `json:"song"`
	Playlist  playlist `json:"playlist"`
	Playlists struct {
		Playlist []playlist `json:"playlist"`
	} `json:"playlists"`
	Artists struct {
		Index []struct {
			Artist []artist `json:"artist"`
		} `json:"index"`
	} `json:"artists"`
	SearchResult3 struct {
		Artist []artist `json:"artist"`
		Album  []album  `json:"album"`
		Song   []song   `json:"song"`
	} `json:"searchResult3"`
	TopSongs struct {
		Song []song `json:"song"`
	} `json:"topSongs"`
	Starred2 struct {
		Song []song `json:"song"`
	} `json:"starred2"`
	Extensions []extension `json:"openSubsonicExtensions"`
	SonicMatch []struct {
		Entry song `json:"entry"`
	} `json:"sonicMatch"`
	SimilarSongs struct {
		Song []song `json:"song"`
	} `json:"similarSongs"`
	RandomSongs struct {
		Song []song `json:"song"`
	} `json:"randomSongs"`
}

type extension struct {
	Name string `json:"name"`
}

type song struct {
	ID             flexID `json:"id"`
	Title          string `json:"title"`
	Album          string `json:"album"`
	AlbumID        flexID `json:"albumId"`
	Artist         string `json:"artist"`
	ArtistID       flexID `json:"artistId"`
	Duration       number `json:"duration"`
	CoverArt       flexID `json:"coverArt"`
	Suffix         string `json:"suffix"`
	BitRate        number `json:"bitRate"`
	ExplicitStatus string `json:"explicitStatus"`
	Starred        string `json:"starred"`
}

type album struct {
	ID        flexID `json:"id"`
	Name      string `json:"name"`
	Artist    string `json:"artist"`
	CoverArt  flexID `json:"coverArt"`
	Year      number `json:"year"`
	SongCount number `json:"songCount"`
	Song      []song `json:"song"`
}

type artist struct {
	ID       flexID  `json:"id"`
	Name     string  `json:"name"`
	CoverArt flexID  `json:"coverArt"`
	Album    []album `json:"album"`
}

type playlist struct {
	ID        flexID `json:"id"`
	Name      string `json:"name"`
	Comment   string `json:"comment"`
	CoverArt  flexID `json:"coverArt"`
	SongCount number `json:"songCount"`
	Owner     string `json:"owner"`
	Public    bool   `json:"public"`
	Created   string `json:"created"`
	// ReadOnly is OpenSubsonic: a playlist the server builds itself.
	ReadOnly bool   `json:"readonly"`
	Entry    []song `json:"entry"`
}

func text(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// id is a wire id. It names the server, because servers reuse small ids and
// saved songs outlive a change of server.
func (p *Provider) id(prefix string, raw flexID) string {
	return prefix + serverKey(p.currentServer()) + ":" + string(raw)
}

// TrackPrefix starts the id of every song of the signed-in server.
func (p *Provider) TrackPrefix() string { return p.id(trackPrefix, "") }

// currentServer is the session's server, or "" when there is none to use.
func (p *Provider) currentServer() string {
	s, err := p.current()
	if err != nil {
		return ""
	}
	return s.Server
}

func (p *Provider) optionalID(prefix string, raw flexID) *string {
	if raw == "" {
		return nil
	}
	return text(p.id(prefix, raw))
}

// serverID takes the server's id back out of a wire id.
func (p *Provider) serverID(id, prefix string) (string, error) {
	rest, ok := strings.CutPrefix(id, prefix)
	if !ok {
		return "", fmt.Errorf("invalid Subsonic id")
	}
	s, err := p.current()
	if err != nil {
		return "", err
	}
	out, ok := strings.CutPrefix(rest, serverKey(s.Server)+":")
	if !ok || out == "" {
		// A HoldError, so the queue keeps the row for when that server is back.
		return "", &baseprovider.HoldError{Message: "This is from another Subsonic server."}
	}
	return out, nil
}

func duration(seconds int) *string {
	if seconds <= 0 {
		return nil
	}
	if seconds >= 3600 {
		return text(fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60))
	}
	return text(fmt.Sprintf("%d:%02d", seconds/60, seconds%60))
}

func songCount(n int) string {
	if n == 1 {
		return "1 track"
	}
	return fmt.Sprintf("%d tracks", n)
}

func (p *Provider) track(s song) model.Track {
	t := model.Track{
		VideoID: p.id(trackPrefix, s.ID), Title: s.Title, Artists: s.Artist,
		ArtistID: p.optionalID(artistPrefix, s.ArtistID), Album: text(s.Album), AlbumID: p.optionalID(albumPrefix, s.AlbumID),
		Duration: duration(int(s.Duration)), Thumbnail: p.coverURL(string(s.CoverArt)), Explicit: s.ExplicitStatus == "explicit",
	}
	if t.ArtistID != nil && s.Artist != "" {
		t.ArtistRuns = []model.Artist{{Text: s.Artist, ID: t.ArtistID}}
	}
	return t
}

func (p *Provider) tracks(songs []song) []model.Track {
	out := make([]model.Track, 0, len(songs))
	for _, s := range songs {
		out = append(out, p.track(s))
	}
	return out
}

func (p *Provider) songCard(s song) model.BrowseItem {
	t := p.track(s)
	return model.BrowseItem{Kind: "song", ID: t.VideoID, Title: t.Title, Subtitle: text(t.Artists), Thumbnail: t.Thumbnail, Duration: t.Duration, ArtistRuns: t.ArtistRuns, Explicit: t.Explicit}
}

func (p *Provider) albumCard(a album) model.BrowseItem {
	return model.BrowseItem{Kind: "album", ID: p.id(albumPrefix, a.ID), Title: a.Name, Subtitle: text(a.Artist), Thumbnail: p.coverURL(string(a.CoverArt))}
}

func (p *Provider) artistCard(a artist) model.BrowseItem {
	return model.BrowseItem{Kind: "artist", ID: p.id(artistPrefix, a.ID), Title: a.Name, Thumbnail: p.coverURL(string(a.CoverArt))}
}

// editable reports a playlist the signed-in account may change.
func (p *Provider) editable(l playlist) bool {
	name := p.Status().Name
	return name != nil && strings.EqualFold(l.Owner, *name) && !l.ReadOnly
}

func (p *Provider) playlistCard(l playlist) model.BrowseItem {
	mine := p.editable(l)
	return model.BrowseItem{Kind: "playlist", ID: p.id(playlistPrefix, l.ID), Title: l.Name, Subtitle: text(songCount(int(l.SongCount))), Thumbnail: p.coverURL(string(l.CoverArt)), Editable: mine, Owned: mine}
}

func cards[T any](items []T, card func(T) model.BrowseItem) []model.BrowseItem {
	out := make([]model.BrowseItem, 0, len(items))
	for _, item := range items {
		out = append(out, card(item))
	}
	return out
}
