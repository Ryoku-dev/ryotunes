package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// One queryArtistOverview artistUnion payload: the overview's own release
// groups, a wrapped and a flat playlist row, a repeated playlist, a nested
// and a flat appears-on row, and two related artists.
const artistOverviewFixture = `{
	"profile": {"name": "Kite Assembly", "biography": {"text": "A patient record."}},
	"visuals": {"avatarImage": {"sources": [
		{"url": "https://i.scdn.co/image/a64", "height": 64},
		{"url": "https://i.scdn.co/image/a320", "height": 320}
	]}},
	"discography": {
		"albums": {"items": [{"releases": {"items": [
			{"id": "album1", "name": "Mineral Lines", "date": {"year": 2021},
			 "coverArt": {"sources": [{"url": "https://i.scdn.co/image/c300", "height": 300}]}}
		]}}]},
		"singles": {"items": [{"releases": {"items": [{"id": "single1", "name": "Copper Ring", "date": {"year": 2024}}]}}]},
		"compilations": {"items": [{"releases": {"items": [{"id": "comp1", "name": "Room Tone", "date": {"year": 2019}}]}}]}
	},
	"relatedContent": {
		"relatedArtists": {"items": [
			{"uri": "spotify:artist:related1", "profile": {"name": "Mira North"},
			 "visuals": {"avatarImage": {"sources": [{"url": "https://i.scdn.co/image/r320", "height": 320}]}}},
			{"uri": "spotify:artist:related2", "profile": {"name": "Glass Harbour"}}
		]},
		"appearsOn": {"items": [
			{"releases": {"items": [
				{"id": "appears1", "name": "Night Signals", "date": {"year": 2022},
				 "artists": {"items": [{"uri": "spotify:artist:other", "profile": {"name": "Low Weather"}}]}}
			]}},
			{"uri": "spotify:album:appears2", "name": "Borrowed Light", "date": {"year": 2020}}
		]},
		"featuringV2": {"items": [
			{"data": {"uri": "spotify:playlist:feat1", "name": "This Is Kite Assembly",
			 "ownerV2": {"data": {"name": "Spotify"}},
			 "images": {"items": [{"sources": [{"url": "https://i.scdn.co/image/p300", "height": 300}]}]}}}
		]},
		"discoveredOnV2": {"items": [
			{"uri": "spotify:playlist:disc1", "name": "Evening Records", "ownerV2": {"data": {"name": "A Listener"}}},
			{"data": {"uri": "spotify:playlist:feat1", "name": "This Is Kite Assembly"}}
		]}
	}
}`

func TestArtistShelvesReadTheOverview(t *testing.T) {
	var a pfArtistOverview
	if err := json.Unmarshal([]byte(artistOverviewFixture), &a); err != nil {
		t.Fatal(err)
	}
	// The full discography repeats the overview's album and adds one release
	// of each kind; the duplicate must not appear twice.
	var all struct {
		Items []pfRelease `json:"items"`
	}
	if err := json.Unmarshal([]byte(`{"items": [
		{"uri": "spotify:album:album1", "name": "Mineral Lines", "type": "ALBUM"},
		{"uri": "spotify:album:album2", "name": "Wire Light", "type": "ALBUM", "date": {"year": 2026}},
		{"uri": "spotify:album:ep1", "name": "Borrowed Light EP", "type": "EP", "date": {"year": 2025}},
		{"uri": "spotify:album:comp2", "name": "Field Notes", "type": "COMPILATION", "date": {"year": 2018}}
	]}`), &all); err != nil {
		t.Fatal(err)
	}
	sections := artistShelves(&a, all.Items)
	var titles []string
	for _, section := range sections {
		titles = append(titles, section.Title)
	}
	want := []string{"Albums", "Singles and EPs", "Compilations", "Appears on", "Featured on", "Fans also like"}
	if !slices.Equal(titles, want) {
		t.Fatalf("sections = %v, want %v", titles, want)
	}
	byTitle := map[string][]model.BrowseItem{}
	for _, section := range sections {
		byTitle[section.Title] = section.Items
	}
	albums := byTitle["Albums"]
	if len(albums) != 2 || albums[0].ID != "spotify:album:album1" || albums[1].ID != "spotify:album:album2" {
		t.Fatalf("albums = %+v", albums)
	}
	if albums[0].Subtitle == nil || *albums[0].Subtitle != "2021" || albums[1].Subtitle == nil || *albums[1].Subtitle != "2026" {
		t.Fatalf("album years = %+v", albums)
	}
	if albums[0].Thumbnail == nil || *albums[0].Thumbnail != "https://i.scdn.co/image/c300" {
		t.Fatalf("album cover = %+v", albums[0])
	}
	if items := byTitle["Singles and EPs"]; len(items) != 2 || items[0].ID != "spotify:album:single1" || items[1].ID != "spotify:album:ep1" {
		t.Fatalf("singles = %+v", items)
	}
	if items := byTitle["Compilations"]; len(items) != 2 || items[0].ID != "spotify:album:comp1" || items[1].ID != "spotify:album:comp2" {
		t.Fatalf("compilations = %+v", items)
	}
	appears := byTitle["Appears on"]
	if len(appears) != 2 || appears[0].ID != "spotify:album:appears1" || appears[1].ID != "spotify:album:appears2" {
		t.Fatalf("appears on = %+v", appears)
	}
	if appears[0].Subtitle == nil || *appears[0].Subtitle != "Low Weather" {
		t.Fatalf("appears-on artist = %+v", appears[0])
	}
	if appears[1].Subtitle == nil || *appears[1].Subtitle != "2020" {
		t.Fatalf("flat appears-on row lost its year: %+v", appears[1])
	}
	playlists := byTitle["Featured on"]
	if len(playlists) != 2 || playlists[0].Kind != "playlist" || playlists[0].ID != "spotify:playlist:feat1" || playlists[1].ID != "spotify:playlist:disc1" {
		t.Fatalf("featured on = %+v", playlists)
	}
	if playlists[0].Subtitle == nil || *playlists[0].Subtitle != "Spotify" || playlists[0].Thumbnail == nil || *playlists[0].Thumbnail != "https://i.scdn.co/image/p300" {
		t.Fatalf("playlist card = %+v", playlists[0])
	}
	related := byTitle["Fans also like"]
	if len(related) != 2 || related[0].Kind != "artist" || related[0].ID != "spotify:artist:related1" || related[0].Title != "Mira North" {
		t.Fatalf("fans also like = %+v", related)
	}
	if related[0].Thumbnail == nil || *related[0].Thumbnail != "https://i.scdn.co/image/r320" {
		t.Fatalf("related artist art = %+v", related[0])
	}
	if sections := artistShelves(&pfArtistOverview{}, nil); len(sections) != 0 {
		t.Fatalf("an empty overview made %d sections", len(sections))
	}
}

func TestDiscographyAllWalksThePages(t *testing.T) {
	pages := []string{
		`{"artistUnion":{"discography":{"all":{"items":[{"uri":"spotify:album:a1","name":"One"}],"pagingInfo":{"nextOffset":1}}}}}`,
		`{"artistUnion":{"discography":{"all":{"items":[{"uri":"spotify:album:a2","name":"Two"}],"pagingInfo":{"nextOffset":null}}}}}`,
	}
	var asked []int
	got := discographyAll(t.Context(), "spotify:artist:x", func(_ context.Context, offset int, target any) error {
		asked = append(asked, offset)
		if offset >= len(pages) {
			return errors.New("no such page")
		}
		return json.Unmarshal([]byte(pages[offset]), target)
	})
	if len(got) != 2 || got[0].Name != "One" || got[1].Name != "Two" || !slices.Equal(asked, []int{0, 1}) {
		t.Fatalf("got %d releases, asked %v", len(got), asked)
	}
}

func TestDiscographyAllKeepsWhatItHasOnError(t *testing.T) {
	got := discographyAll(t.Context(), "spotify:artist:x", func(_ context.Context, offset int, target any) error {
		if offset > 0 {
			return errors.New("the registry lost the query")
		}
		return json.Unmarshal([]byte(`{"artistUnion":{"discography":{"all":{"items":[{"uri":"spotify:album:a1","name":"One"}],"pagingInfo":{"nextOffset":1}}}}}`), target)
	})
	if len(got) != 1 || got[0].Name != "One" {
		t.Fatalf("a failed page lost the gathered releases: %+v", got)
	}
}

func TestDiscographyAllStopsAtTheCap(t *testing.T) {
	got := discographyAll(t.Context(), "spotify:artist:x", func(_ context.Context, offset int, target any) error {
		return json.Unmarshal([]byte(fmt.Sprintf(`{"artistUnion":{"discography":{"all":{"items":[{"uri":"spotify:album:a%d","name":"R"}],"pagingInfo":{"nextOffset":%d}}}}}`, offset, offset+1)), target)
	})
	if len(got) != 500 {
		t.Fatalf("walk gathered %d releases, want the 500 cap", len(got))
	}
}

func TestDiscographyAllPagesByTotalCountWithoutNextOffset(t *testing.T) {
	var asked []int
	got := discographyAll(t.Context(), "spotify:artist:x", func(_ context.Context, offset int, target any) error {
		asked = append(asked, offset)
		items := make([]string, 0, 50)
		for i := offset; i < min(offset+50, 120); i++ {
			items = append(items, fmt.Sprintf(`{"uri":"spotify:album:a%d","name":"R"}`, i))
		}
		return json.Unmarshal([]byte(fmt.Sprintf(`{"artistUnion":{"discography":{"all":{"totalCount":120,"items":[%s]}}}}`, strings.Join(items, ","))), target)
	})
	if len(got) != 120 || !slices.Equal(asked, []int{0, 50, 100}) {
		t.Fatalf("got %d releases, asked %v", len(got), asked)
	}
}
