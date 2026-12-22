package youtube

import (
	"net/http"
	"strings"
	"testing"
)

func listItem(videoID, setID, title, artist, art, artistArt string) map[string]any {
	artistRun := map[string]any{
		"text": artist,
		"navigationEndpoint": map[string]any{
			"browseEndpoint": map[string]any{"browseId": "UCartist"},
		},
	}
	if artistArt != "" {
		artistRun["thumbnail"] = map[string]any{
			"thumbnails": []any{map[string]any{"url": artistArt, "width": 60.0}},
		}
	}
	return map[string]any{
		"musicResponsiveListItemRenderer": map[string]any{
			"playlistItemData": map[string]any{"videoId": videoID, "playlistSetVideoId": setID},
			"flexColumns": []any{
				map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{
					"text": map[string]any{"runs": []any{map[string]any{"text": title}}},
				}},
				map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{
					"text": map[string]any{"runs": []any{
						artistRun,
						map[string]any{"text": "3:21"},
					}},
				}},
			},
			"thumbnail": map[string]any{
				"musicThumbnailRenderer": map[string]any{
					"thumbnail": map[string]any{
						"thumbnails": []any{
							map[string]any{"url": art, "width": 120.0},
							map[string]any{"url": art + "-lg", "width": 544.0},
						},
					},
				},
			},
			"menu": map[string]any{
				"menuRenderer": map[string]any{
					"items": []any{map[string]any{
						"menuNavigationItemRenderer": map[string]any{
							"text": map[string]any{"runs": []any{map[string]any{"text": "Like this song"}}},
							"icon": map[string]any{"thumbnails": []any{map[string]any{"url": "https://menu.example/icon.png"}}},
						},
					}},
				},
			},
		},
	}
}

func TestPlaylistLikeActionIsNotARating(t *testing.T) {
	item := listItem("song", "SET", "Song", "Artist", "cover", "")
	row := item["musicResponsiveListItemRenderer"].(map[string]any)
	row["menu"] = map[string]any{"defaultServiceEndpoint": map[string]any{"likeEndpoint": map[string]any{"likeStatus": "LIKE"}}}
	if got := parsePlaylistTracks(item)[0].Rating; got != nil {
		t.Fatalf("like action became rating %q", *got)
	}
	row["menu"] = map[string]any{"topLevelButtons": []any{map[string]any{"likeButtonRenderer": map[string]any{"likeStatus": "LIKE"}}}}
	if got := parsePlaylistTracks(item)[0].Rating; got == nil || *got != "like" {
		t.Fatal("lost the song's like button state")
	}
}

func TestLikedMusicExcludesOtherShelves(t *testing.T) {
	for _, key := range []string{"musicPlaylistShelfContinuation", "musicShelfRenderer"} {
		page := parsePlaylistPage([]any{
			map[string]any{key: map[string]any{"contents": []any{listItem("liked", "", "Song", "Artist", "cover", "")}}},
			map[string]any{"musicShelfRenderer": map[string]any{
				"contents":      []any{listItem("other", "", "Other", "Artist", "cover", "")},
				"continuations": []any{map[string]any{"nextContinuationData": map[string]any{"continuation": "wrong"}}},
			}},
		})
		if page.Continuation != nil || len(page.Items) != 1 || page.Items[0].VideoID != "liked" {
			t.Fatalf("%s included suggestions: %+v", key, page)
		}
	}
}

func TestLibraryLikesExcludeOtherShelves(t *testing.T) {
	client := newSessionTestClient(t, signedInKV("SAPISID=test", `{"signedIn":true}`), &fakeCookieSource{}, routeYouTube(func(_, _ string) *http.Response {
		return jsonResponse(http.StatusOK, `{"contents":[
			{"musicPlaylistShelfRenderer":{"contents":[{"playlistPanelVideoRenderer":{"videoId":"liked","title":"Liked"}}]}},
			{"musicShelfRenderer":{"contents":[{"playlistPanelVideoRenderer":{"videoId":"other","title":"Other"}}]}}]}`)
	}), nil)
	defer client.Close()
	library, err := client.Library(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(library.Liked) != 1 || library.Liked[0].VideoID != "liked" {
		t.Fatalf("library likes = %+v", library.Liked)
	}
}

func TestPlaylistFirstRowIsRealNotPhantomShelf(t *testing.T) {
	shelfArt := "https://yt3.example/behind-those-eyes"
	row0Art := "https://i.ytimg.com/vi/rtMyIrxh_6M/hqdefault.jpg"
	root := map[string]any{
		"contents": []any{
			map[string]any{
				"musicPlaylistShelfRenderer": map[string]any{
					"contents": []any{
						listItem("rtMyIrxh_6M", "26FA9422F1BD2376", "MALEMO (Slowed)", "Zericxxn", row0Art, "https://avatar.example/z.png"),
						listItem("FFE-h0n3sV0", "793C5949CF0051CF", "Tired to Be Sorry", "Edgars Bukovskis", "https://img.example/tired", ""),
					},
					"continuations": []any{
						map[string]any{"nextContinuationData": map[string]any{"continuation": "playlist-token"}},
					},
					"title": map[string]any{"runs": []any{map[string]any{"text": "Start mix"}}},
					"thumbnail": map[string]any{"thumbnails": []any{
						map[string]any{"url": shelfArt, "width": 800.0},
					}},
				},
			},
			map[string]any{
				"musicShelfRenderer": map[string]any{
					"contents": []any{
						listItem("rec1", playlistSetSentinel, "Radiohead", "Radiohead", "https://rec.example/1", ""),
					},
					"continuations": []any{
						map[string]any{"nextContinuationData": map[string]any{"continuation": "rec-token"}},
					},
				},
			},
		},
		"header": map[string]any{
			"musicResponsiveHeaderRenderer": map[string]any{
				"title": map[string]any{"runs": []any{map[string]any{"text": "Jamming out"}}},
				"subtitle": map[string]any{"runs": []any{
					map[string]any{"text": "Playlist"},
					map[string]any{"text": " • "},
					map[string]any{"text": "Unlisted"},
					map[string]any{"text": " • "},
					map[string]any{"text": "2026"},
				}},
				// live WEB_REMIX headers say "265 tracks", not "265 songs"
				"secondSubtitle": map[string]any{"runs": []any{
					map[string]any{"text": "12K views"},
					map[string]any{"text": " • "},
					map[string]any{"text": "265 tracks"},
					map[string]any{"text": " • "},
					map[string]any{"text": "14 hours"},
				}},
			},
		},
	}

	page := parsePlaylistPage(root)
	if len(page.Items) != 2 {
		t.Fatalf("items = %d, want 2 playlist members (got %#v)", len(page.Items), page.Items)
	}
	row0 := page.Items[0]
	if row0.VideoID != "rtMyIrxh_6M" || row0.Title != "MALEMO (Slowed)" {
		t.Fatalf("row0 = %#v", row0)
	}
	if row0.Artists != "Zericxxn" {
		t.Fatalf("row0 artists = %q", row0.Artists)
	}
	if row0.Thumbnail == nil || !strings.Contains(*row0.Thumbnail, "rtMyIrxh_6M") {
		t.Fatalf("row0 art = %#v, want the video's own cover", row0.Thumbnail)
	}
	if strings.Contains(*row0.Thumbnail, "behind-those-eyes") || strings.Contains(*row0.Thumbnail, "avatar.example") {
		t.Fatalf("row0 stole nested art: %s", *row0.Thumbnail)
	}
	if page.Continuation == nil || *page.Continuation != "playlist-token" {
		t.Fatalf("continuation = %#v, want the playlist shelf token", page.Continuation)
	}
	if page.Total == nil || *page.Total != 265 {
		t.Fatalf("total = %#v", page.Total)
	}
}

func TestParseSongCountTracksAndSongs(t *testing.T) {
	for _, test := range []struct {
		text string
		want int
	}{
		{"265 songs", 265},
		{"265 tracks", 265},
		{"1,204 tracks", 1204},
		{"12K views · 265 tracks · 14 hours", 265},
		{"Playlist · Unlisted · 2026", 0},
	} {
		if got := parseSongCount(test.text); got != test.want {
			t.Fatalf("parseSongCount(%q) = %d, want %d", test.text, got, test.want)
		}
	}
}

func TestParseDeterministic(t *testing.T) {
	root := map[string]any{"contents": []any{
		map[string]any{"musicPlaylistShelfRenderer": map[string]any{
			"contents": []any{
				listItem("a", "SETA", "Alpha", "Artist", "https://a.example/1", "https://a.example/avatar"),
				listItem("b", "SETB", "Beta", "Artist", "https://b.example/1", ""),
			},
			"continuations": []any{map[string]any{"nextContinuationData": map[string]any{"continuation": "tok"}}},
		}},
	}}
	first := parsePlaylistPage(root)
	for i := 0; i < 50; i++ {
		got := parsePlaylistPage(root)
		if len(got.Items) != len(first.Items) {
			t.Fatalf("parse %d item count %d != %d", i, len(got.Items), len(first.Items))
		}
		for j := range got.Items {
			a, b := got.Items[j], first.Items[j]
			if a.VideoID != b.VideoID || a.Title != b.Title || valueOrEmpty(a.Thumbnail) != valueOrEmpty(b.Thumbnail) {
				t.Fatalf("parse %d item %d = %#v, want %#v", i, j, a, b)
			}
		}
		if valueOrEmpty(got.Continuation) != valueOrEmpty(first.Continuation) {
			t.Fatalf("parse %d continuation drifted", i)
		}
	}
}

func TestPlaylistMoreDropsRecommendationSentinel(t *testing.T) {
	root := map[string]any{"contents": []any{
		map[string]any{"musicResponsiveListItemRenderer": map[string]any{
			"playlistItemData": map[string]any{"videoId": "rec1", "playlistSetVideoId": playlistSetSentinel},
			"flexColumns": []any{
				map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{
					"text": map[string]any{"runs": []any{map[string]any{"text": "Radiohead"}}},
				}},
			},
			"thumbnail": map[string]any{"musicThumbnailRenderer": map[string]any{
				"thumbnail": map[string]any{"thumbnails": []any{map[string]any{"url": "https://rec"}}},
			}},
		}},
	}}
	items := parsePlaylistTracks(root)
	if len(items) != 0 {
		t.Fatalf("recommendation rows leaked: %#v", items)
	}
}

func TestTrackThumbnailIgnoresNestedArt(t *testing.T) {
	renderer := listItem("vid", "SET", "Song", "Band", "https://cover.example/song.jpg", "https://avatar.example/band.png")["musicResponsiveListItemRenderer"].(map[string]any)
	got := itemThumbnail(renderer)
	if !strings.Contains(got, "cover.example/song") {
		t.Fatalf("thumbnail = %q", got)
	}
	if strings.Contains(got, "avatar.example") {
		t.Fatalf("avatar won: %q", got)
	}
}

func TestNoRowsFromShelfAlone(t *testing.T) {
	root := map[string]any{
		"musicPlaylistShelfRenderer": map[string]any{
			"playlistItemData": map[string]any{"videoId": "rtMyIrxh_6M", "playlistSetVideoId": "26FA"},
			"title":            map[string]any{"runs": []any{map[string]any{"text": "Start mix"}}},
			"thumbnail":        map[string]any{"thumbnails": []any{map[string]any{"url": "https://wrong"}}},
		},
	}
	if tracks := parseTracks(root); len(tracks) != 0 {
		t.Fatalf("shelf parsed as a track: %#v", tracks)
	}
}

func TestPlaylistEndsBeforeSuggestedShelf(t *testing.T) {
	root := []any{
		map[string]any{"musicPlaylistShelfRenderer": map[string]any{
			"contents": []any{listItem("song", "", "Song", "Artist", "cover", "")},
		}},
		map[string]any{"musicShelfRenderer": map[string]any{
			"contents":      []any{listItem("suggestion", "", "Suggestion", "Artist", "cover", "")},
			"continuations": []any{map[string]any{"nextContinuationData": map[string]any{"continuation": "wrong"}}},
		}},
	}
	page := parsePlaylistPage(root)
	if page.Continuation != nil || len(page.Items) != 1 || page.Items[0].VideoID != "song" {
		t.Fatalf("playlist included suggestions: %+v", page)
	}
}
