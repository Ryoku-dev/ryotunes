package youtube

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestCommunityVideoKeepsSeparateArtworkMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint string
		community      bool
	}{
		{"community", `"videoId":"track","musicVideoType":"MUSIC_VIDEO_TYPE_UGC"`, true},
		{"personal", `"videoId":"track","musicVideoType":"MUSIC_VIDEO_TYPE_UPLOAD"`, false},
		{"explicit upload", `"videoId":"track","musicVideoType":"MUSIC_VIDEO_TYPE_UGC","isUpload":true`, false},
		{"private community video", `"videoId":"track","musicVideoType":"MUSIC_VIDEO_TYPE_UGC","isPrivate":true`, false},
		{"unlisted community video", `"videoId":"track","musicVideoType":"MUSIC_VIDEO_TYPE_UGC","isUnlisted":true`, false},
		{"different video", `"videoId":"other","musicVideoType":"MUSIC_VIDEO_TYPE_UGC"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := browseRoot(t, `{"videoId":"track","title":{"runs":[{"text":"Song"}]},"navigationEndpoint":{"watchEndpoint":{"videoId":"track"}},"related":{"watchEndpoint":{`+tc.endpoint+`}}}`).(map[string]any)
			track, ok := parseTrack(row)
			if !ok || track.VideoID != "track" {
				t.Fatalf("wrong track: %+v", track)
			}
			data, err := json.Marshal(track)
			if err != nil {
				t.Fatal(err)
			}
			var wire struct {
				IsUpload         bool `json:"is_upload"`
				IsCommunityVideo bool `json:"is_community_video"`
			}
			if err := json.Unmarshal(data, &wire); err != nil || !wire.IsUpload || wire.IsCommunityVideo != tc.community {
				t.Fatalf("wrong upload/community classification: %+v (err %v)", wire, err)
			}
		})
	}
}

func browseRoot(t *testing.T, raw string) any {
	t.Helper()
	var root any
	if err := json.Unmarshal([]byte(raw), &root); err != nil {
		t.Fatal(err)
	}
	return root
}

// An answer with no header, no songs and no continuation (what YouTube sent for Liked music
// at a relaunch) is refused, so the client shows Retry instead of a blank playlist.
func TestPlaylistPageRefusesABlankAnswer(t *testing.T) {
	for name, raw := range map[string]string{
		"nothing":    `{}`,
		"bare shell": `{"responseContext":{"visitorData":"x"},"contents":{"singleColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[]}}}}]}}}`,
	} {
		page, err := playlistPageOf(browseRoot(t, raw))
		if !errors.Is(err, errEmptyPlaylistPage) {
			t.Errorf("%s: err = %v, page %+v; want the empty-page error", name, err, page)
		}
	}
	if errEmptyPlaylistPage.Error() != "YouTube Music sent an empty page. Try again." {
		t.Fatalf("wording = %q", errEmptyPlaylistPage)
	}
}

// A real playlist with no songs keeps its header and still loads, as does Liked music,
// whose header is its cover alone.
func TestPlaylistPageKeepsARealEmptyPlaylist(t *testing.T) {
	titled := `{"header":{"musicEditablePlaylistDetailHeaderRenderer":{"header":{"musicDetailHeaderRenderer":{"title":{"runs":[{"text":"Road trip"}]}}}}},
		"contents":{"singleColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[]}}}}]}}}`
	page, err := playlistPageOf(browseRoot(t, titled))
	if err != nil || page.Title == nil || len(page.Items) != 0 {
		t.Fatalf("empty titled playlist: err %v, title %v, %d songs", err, page.Title, len(page.Items))
	}

	coverOnly := `{"header":{"musicImmersiveHeaderRenderer":{"thumbnail":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":"https://img.test/liked-songs.png","width":544,"height":544}]}}}}}}`
	page, err = playlistPageOf(browseRoot(t, coverOnly))
	if err != nil || page.Thumbnail == nil || *page.Thumbnail != "https://img.test/liked-songs.png" {
		t.Fatalf("cover-only header: err %v, thumbnail %v", err, page.Thumbnail)
	}
}

// Album rows carry no art and, on a single-artist album, no artist: they take the header's cover,
// artist and title, while a compilation row keeps its own artist and the avatar is never the cover.
func TestAlbumRowsTakeTheHeaderCoverArtistAndTitle(t *testing.T) {
	root := browseRoot(t, `{"contents":{"twoColumnBrowseResultsRenderer":{
		"tabs":[{"tabRenderer":{"content":{"sectionListRenderer":{"contents":[{"musicResponsiveHeaderRenderer":{
			"title":{"runs":[{"text":"Blue Hour"}]},
			"straplineTextOne":{"runs":[{"text":"Mika Sato","navigationEndpoint":{"browseEndpoint":{"browseId":"UCmika"}}}]},
			"straplineThumbnail":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":"https://avatar"}]}}},
			"thumbnail":{"musicThumbnailRenderer":{"thumbnail":{"thumbnails":[{"url":"https://cover-small"},{"url":"https://cover"}]}}}}}]}}}}],
		"secondaryContents":{"sectionListRenderer":{"contents":[{"musicShelfRenderer":{"contents":[
			{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"v1"},"flexColumns":[
				{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Opening"}]}}},
				{"musicResponsiveListItemFlexColumnRenderer":{"text":{}}}]}},
			{"musicResponsiveListItemRenderer":{"playlistItemData":{"videoId":"v2"},"flexColumns":[
				{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Duet"}]}}},
				{"musicResponsiveListItemFlexColumnRenderer":{"text":{"runs":[{"text":"Guest","navigationEndpoint":{"browseEndpoint":{"browseId":"UCguest"}}}]}}}]}}]}}]}}}}}`)
	page := parsePlaylistPage(root)
	applyAlbumHeader(root, &page)
	if page.Title == nil || *page.Title != "Blue Hour" {
		t.Fatalf("title = %v", page.Title)
	}
	if page.Cover == nil || *page.Cover != "https://cover" {
		t.Fatalf("cover = %v", page.Cover)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %+v", page.Items)
	}
	for _, track := range page.Items {
		if track.Thumbnail == nil || *track.Thumbnail != "https://cover" {
			t.Errorf("%s thumbnail = %v", track.VideoID, track.Thumbnail)
		}
		if track.Album == nil || *track.Album != "Blue Hour" {
			t.Errorf("%s album = %v", track.VideoID, track.Album)
		}
	}
	first, second := page.Items[0], page.Items[1]
	if first.Artists != "Mika Sato" || first.ArtistID == nil || *first.ArtistID != "UCmika" || len(first.ArtistRuns) != 1 {
		t.Errorf("first artist = %q %v %+v", first.Artists, first.ArtistID, first.ArtistRuns)
	}
	if second.Artists != "Guest" {
		t.Errorf("compilation row artist = %q, want its own", second.Artists)
	}
}
