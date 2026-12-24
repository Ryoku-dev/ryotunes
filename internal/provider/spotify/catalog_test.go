package spotify

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// SP-2: a browse/category card keeps its spotify:page: id so the grid it opens
// routes to Spotify, not to YouTube's browse endpoint.
func TestBrowseCardKeepsSpotifyPagePrefix(t *testing.T) {
	body := `{"uri":"spotify:page:abc123","content":{"data":{"__typename":"BrowseSectionContainer","uri":"spotify:page:abc123","data":{"cardRepresentation":{"title":{"transformedLabel":"Pop"},"artwork":{"sources":[{"url":"https://img/x","height":64}]}}}}}}`
	var item pfBrowseItem
	if err := json.Unmarshal([]byte(body), &item); err != nil {
		t.Fatal(err)
	}
	card, ok := browseCard(item)
	if !ok {
		t.Fatal("browseCard dropped a BrowseSectionContainer")
	}
	if card.Kind != "browse" || card.ID != "spotify:page:abc123" {
		t.Fatalf("card = %+v, want browse spotify:page:abc123", card)
	}
	if got := model.ProviderOf(card.ID); got != model.ProviderSpotify {
		t.Fatalf("ProviderOf(%q) = %q, want spotify", card.ID, got)
	}
}

// The personal home maps its sections through the browse card mapper, including
// the tracks and artists a "Recently played" shelf holds.
func TestHomeShelvesMapPersonalSections(t *testing.T) {
	body := `{"home":{"__typename":"HomeResponsePayload","greeting":{"transformedLabel":"Good evening"},"sectionContainer":{"sections":{"items":[
		{"data":{},"sectionItems":{"items":[{"content":{"data":{"__typename":"Playlist","uri":"spotify:playlist:p1","name":"Daily"}}}]}},
		{"data":{"title":{"transformedLabel":"Recently played"}},"sectionItems":{"items":[
			{"uri":"spotify:track:t1","content":{"data":{"__typename":"Track","uri":"spotify:track:t1","name":"Stone in the water","artists":{"items":[{"uri":"spotify:artist:a1","profile":{"name":"Kite Assembly"}}]},"albumOfTrack":{"coverArt":{"sources":[{"url":"https://img/c","height":300}]}},"duration":{"totalMilliseconds":198000}}}},
			{"uri":"spotify:album:al1","content":{"data":{"__typename":"Album","uri":"spotify:album:al1","name":"Mineral lines","coverArt":{"sources":[{"url":"https://img/a","height":300}]},"artists":{"items":[{"uri":"spotify:artist:a1","profile":{"name":"Kite Assembly"}}]}}}}
		]}},
		{"data":{"title":{"transformedLabel":"Jump back in"}},"sectionItems":{"items":[
			{"uri":"spotify:artist:a1","content":{"data":{"__typename":"Artist","uri":"spotify:artist:a1","profile":{"name":"Kite Assembly"},"visuals":{"avatarImage":{"sources":[{"url":"https://img/p","height":300}]}}}}}
		]}}
	]}}}}`
	var data struct {
		Home *pfHome `json:"home"`
	}
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		t.Fatal(err)
	}
	feed, err := data.Home.feed()
	if err != nil {
		t.Fatal(err)
	}
	shelves := feed.Sections
	if len(shelves) != 3 {
		t.Fatalf("shelves = %d, want 3", len(shelves))
	}
	if shelves[0].Title != "Good evening" || shelves[0].Items[0].ID != "spotify:playlist:p1" {
		t.Fatalf("shortcuts = %+v", shelves[0])
	}
	shelves = shelves[1:]
	if shelves[0].Title != "Recently played" || len(shelves[0].Items) != 2 {
		t.Fatalf("recently played = %+v", shelves[0])
	}
	track := shelves[0].Items[0]
	if track.Kind != "track" || track.ID != "spotify:track:t1" || track.Thumbnail == nil || track.Duration == nil {
		t.Fatalf("track card = %+v, want a covered, timed track", track)
	}
	artist := shelves[1].Items[0]
	if artist.Kind != "artist" || artist.ID != "spotify:artist:a1" || artist.Thumbnail == nil {
		t.Fatalf("artist card = %+v, want a portrait", artist)
	}
}

// Spotify refuses a home query it no longer understands with a home of another
// type and no error. Taking that for an empty home hid the personal one.
func TestARefusedHomeIsAnError(t *testing.T) {
	if feed, err := (&pfHome{Type: "GenericError"}).feed(); err == nil {
		t.Fatalf("a refused home read as %+v", feed)
	}
}

// Search artist results carry their portrait, and the combined search's top hit
// can be an artist.
func TestSearchDesktopArtistsHavePortraits(t *testing.T) {
	body := `{"searchV2":{"artists":{"items":[
		{"data":{"uri":"spotify:artist:a1","profile":{"name":"Kite Assembly"},"visuals":{"avatarImage":{"sources":[{"url":"https://img/p","height":300}]}}}}
	]},"topResultsV2":{"itemsV2":[
		{"item":{"data":{"uri":"spotify:artist:a1","profile":{"name":"Kite Assembly"},"visuals":{"avatarImage":{"sources":[{"url":"https://img/p","height":300}]}}}}}
	]}}}`
	var data pfSearchDesktop
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		t.Fatal(err)
	}
	artists := searchDesktopArtists(&data)
	if len(artists) != 1 || artists[0].Kind != "artist" || artists[0].Title != "Kite Assembly" || artists[0].Thumbnail == nil {
		t.Fatalf("artists = %+v, want one pictured artist", artists)
	}
	top, ok := searchDesktopTop(&data)
	if !ok || top.Kind != "artist" || top.ID != "spotify:artist:a1" {
		t.Fatalf("top = %+v ok=%v, want the artist", top, ok)
	}
}

// The live searchDesktop wraps top hits as itemsV2/item/data. A song-title
// query must surface the track as the top result, not the first artist.
func TestSearchDesktopTopReadsItemsV2Track(t *testing.T) {
	body := `{"searchV2":{"artists":{"items":[
		{"data":{"uri":"spotify:artist:a1","profile":{"name":"Kite Assembly"}}}
	]},"topResultsV2":{"itemsV2":[
		{"item":{"__typename":"Track","data":{"uri":"spotify:track:t1","name":"Stone in the water","artists":{"items":[{"uri":"spotify:artist:a1","profile":{"name":"Kite Assembly"}}]},"albumOfTrack":{"coverArt":{"sources":[{"url":"https://img/c","height":300}]}},"duration":{"totalMilliseconds":198000}}}}
	]}}}`
	var data pfSearchDesktop
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		t.Fatal(err)
	}
	top, ok := searchDesktopTop(&data)
	if !ok || top.Kind != "track" || top.ID != "spotify:track:t1" || top.Title != "Stone in the water" {
		t.Fatalf("top = %+v ok=%v, want the track hit", top, ok)
	}
	if top.Thumbnail == nil || top.Duration == nil {
		t.Fatalf("top = %+v, want cover and duration", top)
	}
	row := searchTop(model.SearchAll{Artists: searchDesktopArtists(&data)}, &data)
	if len(row) == 0 || row[0].Kind != "track" {
		t.Fatalf("top row = %+v, want the track first", row)
	}
}

// TrackByURI is what play calls for a pasted link: the fake spclient answers
// extended metadata, and the bare id must come back as a titled track.
func TestTrackByURIFillsMetadata(t *testing.T) {
	fake := newFakeSpotify(t)
	p, sp := fake.provider(t, filepath.Join(t.TempDir(), "library.json"))
	track, err := p.trackByURI(t.Context(), sp, "spotify:track:4uLU6hMCjMI75M1A2tKUQC")
	if err != nil {
		t.Fatal(err)
	}
	if track.VideoID != "spotify:track:4uLU6hMCjMI75M1A2tKUQC" || track.Title != "Track spotify:track:4uLU6hMCjMI75M1A2tKUQC" {
		t.Fatalf("track = %+v, want the metadata answer", track)
	}
	if _, err := p.trackByURI(t.Context(), sp, "spotify:album:4uLU6hMCjMI75M1A2tKUQC"); err == nil {
		t.Fatal("album uri accepted as a track")
	}
}

func TestSearchEntityCardKinds(t *testing.T) {
	for _, c := range []struct{ uri, kind string }{
		{"spotify:track:t1", "track"},
		{"spotify:album:al1", "album"},
		{"spotify:playlist:p1", "playlist"},
		{"spotify:artist:a1", "artist"},
	} {
		entity := &pfSearchEntity{URI: c.uri, Name: "X"}
		if c.kind == "artist" {
			entity.Profile.Name = "X"
		}
		card, ok := searchEntityCard(entity)
		if !ok || card.Kind != c.kind || card.ID != c.uri {
			t.Fatalf("%s -> %+v ok=%v, want kind %s", c.uri, card, ok, c.kind)
		}
	}
}

func TestArtistsFromTracksDedupes(t *testing.T) {
	id := "spotify:artist:a1"
	tracks := []model.Track{
		{ArtistRuns: []model.Artist{{Text: "Kite Assembly", ID: &id}}},
		{ArtistRuns: []model.Artist{{Text: "Kite Assembly", ID: &id}}},
	}
	artists := artistsFromTracks(tracks)
	if len(artists) != 1 || artists[0].ID != id {
		t.Fatalf("artists = %+v, want one deduped artist", artists)
	}
}

// The Top row leads with an artist or album when there is one, else a song.
func TestSearchTopLeadsWithArtistOrAlbum(t *testing.T) {
	song := model.BrowseItem{Kind: "track", ID: "spotify:track:t1", Title: "Song"}
	artist := model.BrowseItem{Kind: "artist", ID: "spotify:artist:a1", Title: "Artist"}
	album := model.BrowseItem{Kind: "album", ID: "spotify:album:al1", Title: "Album"}
	for _, c := range []struct {
		name   string
		result model.SearchAll
		want   string
	}{
		{"artist", model.SearchAll{Artists: []model.BrowseItem{artist}, Songs: []model.BrowseItem{song}}, "artist"},
		{"album", model.SearchAll{Albums: []model.BrowseItem{album}, Songs: []model.BrowseItem{song}}, "album"},
		{"song", model.SearchAll{Songs: []model.BrowseItem{song}}, "track"},
	} {
		top := searchTop(c.result, nil)
		if len(top) == 0 || top[0].Kind != c.want {
			t.Fatalf("%s: top = %+v, want %s first", c.name, top, c.want)
		}
	}
}
