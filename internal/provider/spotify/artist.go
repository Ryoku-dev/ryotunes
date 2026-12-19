package spotify

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/devgianlu/go-librespot/spclient"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

// SetArtistSubscribed implements provider.ArtistSubscriber by following or
// unfollowing the artist in the account's own artist collection set.
func (p *Spotify) SetArtistSubscribed(ctx context.Context, channelID string, subscribed bool) error {
	defer p.forgetLibrary(false)
	bare, err := bareID(channelID, "artist")
	if err != nil {
		return err
	}
	sess, err := p.session(ctx)
	if err != nil {
		return err
	}
	return mapProviderError(sess.Spclient().CollectionWrite(ctx, sess.Username(), artistSet, []string{"spotify:artist:" + bare}, !subscribed))
}

// artistSubscribed asks the collection service whether the account follows the
// artist, so the page shows the truth without waiting for a full library read.
func artistSubscribed(ctx context.Context, sp *spclient.Spclient, username, uri string) bool {
	found, err := sp.CollectionContains(ctx, username, artistSet, []string{uri})
	return err == nil && len(found) > 0 && found[0]
}

// Artist implements provider.Provider.
func (p *Spotify) Artist(ctx context.Context, id string) (model.ArtistPage, error) {
	bare, err := bareID(id, "artist")
	if err != nil {
		return model.ArtistPage{}, err
	}
	sess, err := p.session(ctx)
	if err != nil {
		return model.ArtistPage{}, err
	}
	var data struct {
		Artist *pfArtistOverview `json:"artistUnion"`
	}
	uri := "spotify:artist:" + bare
	vars := map[string]any{"uri": uri, "locale": "", "preReleaseV2": true}
	if err := p.pathfinderQuery(ctx, sess, "queryArtistOverview", vars, &data); err != nil {
		return model.ArtistPage{}, mapProviderError(err)
	}
	if data.Artist == nil {
		return model.ArtistPage{}, fmt.Errorf("artist Pathfinder response has no artist")
	}
	a := data.Artist
	page := model.ArtistPage{Name: new(a.Profile.Name), Thumbnail: imageFrom(a.Visuals.Avatar.Sources, true), ChannelID: uri}
	page.Subscribed = artistSubscribed(ctx, sess.Spclient(), sess.Username(), page.ChannelID)
	if a.Profile.Biography != nil {
		page.Description = a.Profile.Biography.Text
	}
	if a.Stats != nil {
		page.MonthlyListeners = countLabel(a.Stats.Monthly)
	}
	var uris []string
	plays := map[string]*string{}
	if a.Discography.Top != nil {
		for _, item := range a.Discography.Top.Items {
			uris = append(uris, item.Track.URI)
			if n, e := strconv.ParseUint(item.Track.Playcount, 10, 64); e == nil {
				plays[item.Track.URI] = countLabel(n)
			}
		}
	}
	known, err := p.trackMetadata(ctx, sess.Spclient(), uris)
	if err != nil {
		return page, mapProviderError(err)
	}
	for _, trackURI := range uris {
		if track, ok := known[trackURI]; ok {
			track.PlayCount = plays[trackURI]
			page.TopSongs = append(page.TopSongs, track)
		}
	}
	all := discographyAll(ctx, uri, func(ctx context.Context, offset int, target any) error {
		return p.pathfinderQuery(ctx, sess, "queryArtistDiscographyAll", map[string]any{"uri": uri, "offset": offset, "limit": 50, "order": "DATE_DESC"}, target)
	})
	page.Sections = artistShelves(a, all)
	return page, nil
}

// pfArtistOverview is the artistUnion payload of queryArtistOverview.
type pfArtistOverview struct {
	Profile struct {
		Name      string `json:"name"`
		Biography *struct {
			Text *string `json:"text"`
		} `json:"biography"`
	} `json:"profile"`
	Visuals struct {
		Avatar pfArtwork `json:"avatarImage"`
	} `json:"visuals"`
	Discography struct {
		Top *struct {
			Items []struct {
				Track pfTrack `json:"track"`
			} `json:"items"`
		} `json:"topTracks"`
		Albums       pfReleasePage `json:"albums"`
		Singles      pfReleasePage `json:"singles"`
		Compilations pfReleasePage `json:"compilations"`
	} `json:"discography"`
	Stats *struct {
		Monthly uint64 `json:"monthlyListeners"`
	} `json:"stats"`
	RelatedContent struct {
		RelatedArtists struct {
			Items []pfRelatedArtist `json:"items"`
		} `json:"relatedArtists"`
		AppearsOn   pfReleasePage `json:"appearsOn"`
		FeaturingV2 struct {
			Items []pfPlaylistItem `json:"items"`
		} `json:"featuringV2"`
		DiscoveredOnV2 struct {
			Items []pfPlaylistItem `json:"items"`
		} `json:"discoveredOnV2"`
	} `json:"relatedContent"`
}

type pfReleasePage struct {
	Items []pfRelease `json:"items"`
}

// pfRelease is one release. Overview and appears-on rows nest their releases
// under releases.items; a discography-all row may carry the fields directly.
type pfRelease struct {
	URI     string    `json:"uri"`
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Cover   pfArtwork `json:"coverArt"`
	Artists pfArtists `json:"artists"`
	Date    struct {
		Year int `json:"year"`
	} `json:"date"`
	Releases struct {
		Items []pfRelease `json:"items"`
	} `json:"releases"`
}

type pfRelatedArtist struct {
	URI     string `json:"uri"`
	Profile struct {
		Name string `json:"name"`
	} `json:"profile"`
	Visuals struct {
		Avatar pfArtwork `json:"avatarImage"`
	} `json:"visuals"`
}

// pfPlaylistItem is a featuring or discovered-on row: the playlist itself,
// or the playlist wrapped in data.
type pfPlaylistItem struct {
	pfBrowseEntity
	Data *pfBrowseEntity `json:"data"`
}

// discographyAll walks queryArtistDiscographyAll fifty releases at a time.
// A failed page keeps what was gathered, so the overview shelves still answer.
// The walk stops at five hundred releases to bound a prolific artist's page.
func discographyAll(ctx context.Context, uri string, fetch func(context.Context, int, any) error) []pfRelease {
	var out []pfRelease
	for offset := 0; offset < 500; {
		var data struct {
			Artist *struct {
				Discography struct {
					All struct {
						Items      []pfRelease `json:"items"`
						TotalCount int         `json:"totalCount"`
						PagingInfo struct {
							NextOffset *int `json:"nextOffset"`
						} `json:"pagingInfo"`
					} `json:"all"`
				} `json:"discography"`
			} `json:"artistUnion"`
		}
		if err := fetch(ctx, offset, &data); err != nil || data.Artist == nil {
			break
		}
		all := data.Artist.Discography.All
		out = append(out, all.Items...)
		// Some answers carry only totalCount; page on by what arrived then.
		next := offset + len(all.Items)
		if all.PagingInfo.NextOffset != nil {
			next = *all.PagingInfo.NextOffset
		} else if next >= all.TotalCount {
			break
		}
		if next <= offset {
			break
		}
		offset = next
	}
	return out
}

// artistShelves lays out the artist's own releases, the releases they appear
// on, the playlists around them and the artists fans also like. The overview
// leads and the full discography fills in what the overview leaves out.
func artistShelves(a *pfArtistOverview, all []pfRelease) []model.ArtistSection {
	buckets := [3][]model.BrowseItem{}
	seen := map[string]bool{}
	addRelease := func(r pfRelease, bucket int, subtitle string) {
		card, ok := releaseCard(r, subtitle)
		if !ok || seen[card.ID] {
			return
		}
		seen[card.ID] = true
		buckets[bucket] = append(buckets[bucket], card)
	}
	for bucket, group := range []pfReleasePage{a.Discography.Albums, a.Discography.Singles, a.Discography.Compilations} {
		for _, r := range releaseRows(group.Items) {
			addRelease(r, bucket, releaseYear(r))
		}
	}
	for _, r := range releaseRows(all) {
		bucket := 0
		switch r.Type {
		case "SINGLE", "EP":
			bucket = 1
		case "COMPILATION":
			bucket = 2
		}
		addRelease(r, bucket, releaseYear(r))
	}
	var sections []model.ArtistSection
	for bucket, title := range []string{"Albums", "Singles and EPs", "Compilations"} {
		if len(buckets[bucket]) > 0 {
			sections = append(sections, model.ArtistSection{Title: title, Items: buckets[bucket]})
		}
	}
	var appears []model.BrowseItem
	for _, r := range releaseRows(a.RelatedContent.AppearsOn.Items) {
		subtitle := artistNames(mapArtists(r.Artists))
		if subtitle == "" {
			subtitle = releaseYear(r)
		}
		if card, ok := releaseCard(r, subtitle); ok && !seen[card.ID] {
			seen[card.ID] = true
			appears = append(appears, card)
		}
	}
	if len(appears) > 0 {
		sections = append(sections, model.ArtistSection{Title: "Appears on", Items: appears})
	}
	var playlists []model.BrowseItem
	hits := append(append([]pfPlaylistItem{}, a.RelatedContent.FeaturingV2.Items...), a.RelatedContent.DiscoveredOnV2.Items...)
	for _, hit := range hits {
		e := &hit.pfBrowseEntity
		if hit.Data != nil {
			e = hit.Data
		}
		if !strings.HasPrefix(e.URI, "spotify:playlist:") || seen[e.URI] {
			continue
		}
		seen[e.URI] = true
		var images []pfImage
		for _, group := range e.Images.Items {
			images = append(images, group.Sources...)
		}
		card := model.BrowseItem{Kind: "playlist", ID: e.URI, Title: e.Name, Thumbnail: imageFrom(images, true)}
		if e.Owner.Data != nil && e.Owner.Data.Name != "" {
			card.Subtitle = new(e.Owner.Data.Name)
		}
		playlists = append(playlists, card)
	}
	if len(playlists) > 0 {
		sections = append(sections, model.ArtistSection{Title: "Featured on", Items: playlists})
	}
	var related []model.BrowseItem
	for _, artist := range a.RelatedContent.RelatedArtists.Items {
		if !strings.HasPrefix(artist.URI, "spotify:artist:") || artist.Profile.Name == "" || seen[artist.URI] {
			continue
		}
		seen[artist.URI] = true
		related = append(related, model.BrowseItem{Kind: "artist", ID: artist.URI, Title: artist.Profile.Name, Thumbnail: imageFrom(artist.Visuals.Avatar.Sources, true)})
	}
	if len(related) > 0 {
		sections = append(sections, model.ArtistSection{Title: "Fans also like", Items: related})
	}
	return sections
}

// releaseRows flattens release groups; a row nests its releases or is one.
func releaseRows(rows []pfRelease) []pfRelease {
	var out []pfRelease
	for _, row := range rows {
		if len(row.Releases.Items) > 0 {
			out = append(out, row.Releases.Items...)
		} else {
			out = append(out, row)
		}
	}
	return out
}

func releaseCard(r pfRelease, subtitle string) (model.BrowseItem, bool) {
	id := r.ID
	if id == "" && strings.HasPrefix(r.URI, "spotify:album:") {
		id = strings.TrimPrefix(r.URI, "spotify:album:")
	}
	if id == "" {
		return model.BrowseItem{}, false
	}
	card := model.BrowseItem{Kind: "album", ID: "spotify:album:" + id, Title: r.Name, Thumbnail: imageFrom(r.Cover.Sources, true)}
	if subtitle != "" {
		card.Subtitle = new(subtitle)
	}
	return card, true
}

func releaseYear(r pfRelease) string {
	if r.Date.Year > 0 {
		return strconv.Itoa(r.Date.Year)
	}
	return ""
}
