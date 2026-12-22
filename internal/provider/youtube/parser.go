package youtube

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

var durationPattern = regexp.MustCompile(`^(?:\d+:)?\d{1,2}:\d{2}$`)

// playlistSetSentinel is YouTube's setVideoId for a recommendation row that is
// not a member of the playlist. Continuation pages that only carry these are
// the end of the playlist.
const playlistSetSentinel = "to_be_updated_by_client"

func walkMaps(value any, visit func(map[string]any)) {
	switch value := value.(type) {
	case map[string]any:
		visit(value)
		for _, child := range value {
			walkMaps(child, visit)
		}
	case []any:
		for _, child := range value {
			walkMaps(child, visit)
		}
	}
}

// walkMapsOrdered visits maps with sorted keys so helpers whose result depends
// on encounter order stay deterministic. Existing walkMaps callers stay on the
// unsorted walk (D5).
func walkMapsOrdered(value any, visit func(map[string]any)) {
	switch value := value.(type) {
	case map[string]any:
		visit(value)
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			walkMapsOrdered(value[key], visit)
		}
	case []any:
		for _, child := range value {
			walkMapsOrdered(child, visit)
		}
	}
}

func findString(value any, keys ...string) string {
	for _, key := range keys {
		var result string
		walkMaps(value, func(m map[string]any) {
			if result != "" {
				return
			}
			if s, ok := m[key].(string); ok && s != "" {
				result = s
			}
		})
		if result != "" {
			return result
		}
	}
	return ""
}
func findPrefixedString(value any, key, prefix string) string {
	var result string
	walkMaps(value, func(m map[string]any) {
		if result == "" {
			if candidate, ok := m[key].(string); ok && strings.HasPrefix(candidate, prefix) {
				result = candidate
			}
		}
	})
	return result
}

func findTextForKey(value any, key string) string {
	var result string
	walkMaps(value, func(m map[string]any) {
		if result == "" {
			result = deepText(m[key])
		}
	})
	return result
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := m[key].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

func deepText(value any) string {
	if value == nil {
		return ""
	}
	if s, ok := value.(string); ok {
		return s
	}
	if m, ok := value.(map[string]any); ok {
		if s, ok := m["simpleText"].(string); ok {
			return s
		}
		if runs, ok := m["runs"].([]any); ok {
			var b strings.Builder
			for _, raw := range runs {
				if run, ok := raw.(map[string]any); ok {
					b.WriteString(firstString(run, "text"))
				}
			}
			return b.String()
		}
	}
	return ""
}

func textRuns(value any) []map[string]any {
	m, _ := value.(map[string]any)
	raw, _ := m["runs"].([]any)
	result := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if run, ok := item.(map[string]any); ok {
			result = append(result, run)
		}
	}
	return result
}

func deepThumbnail(value any) string {
	var result string
	walkMaps(value, func(m map[string]any) {
		if raw, ok := m["thumbnails"].([]any); ok {
			for _, item := range raw {
				if thumb, ok := item.(map[string]any); ok {
					if url := firstString(thumb, "url"); url != "" {
						result = url
					}
				}
			}
		}
	})
	return result
}

func findThumbnail(value any) string { return deepThumbnail(value) }

// thumbnailAt picks the largest thumbnail URL from one thumbnails array.
func thumbnailAt(value any) string {
	raw, ok := value.([]any)
	if !ok {
		return ""
	}
	bestURL, bestWidth := "", -1
	for _, item := range raw {
		thumb, ok := item.(map[string]any)
		if !ok {
			continue
		}
		url := firstString(thumb, "url")
		if url == "" {
			continue
		}
		width := 0
		switch w := thumb["width"].(type) {
		case float64:
			width = int(w)
		case int:
			width = w
		case string:
			width, _ = strconv.Atoi(w)
		}
		if width >= bestWidth {
			bestWidth, bestURL = width, url
		}
	}
	return bestURL
}

// itemThumbnail is the cover of one track renderer. It reads the renderer's
// own thumbnail paths first so a nested artist avatar or menu icon cannot win.
func itemThumbnail(renderer map[string]any) string {
	if thumb, ok := renderer["thumbnail"].(map[string]any); ok {
		if music, ok := thumb["musicThumbnailRenderer"].(map[string]any); ok {
			if nested, ok := music["thumbnail"].(map[string]any); ok {
				if url := thumbnailAt(nested["thumbnails"]); url != "" {
					return url
				}
			}
			if url := thumbnailAt(music["thumbnails"]); url != "" {
				return url
			}
		}
		if url := thumbnailAt(thumb["thumbnails"]); url != "" {
			return url
		}
	}
	if rendererThumb, ok := renderer["thumbnailRenderer"].(map[string]any); ok {
		if url := thumbnailAt(rendererThumb["thumbnails"]); url != "" {
			return url
		}
		if music, ok := rendererThumb["musicThumbnailRenderer"].(map[string]any); ok {
			if nested, ok := music["thumbnail"].(map[string]any); ok {
				if url := thumbnailAt(nested["thumbnails"]); url != "" {
					return url
				}
			}
		}
	}
	var ordered string
	walkMapsOrdered(renderer, func(m map[string]any) {
		if ordered != "" {
			return
		}
		if raw, ok := m["thumbnails"].([]any); ok {
			ordered = thumbnailAt(raw)
		}
	})
	return ordered
}

func setStringPtr(dst **string, value string) {
	if value != "" {
		*dst = &value
	}
}

func endpointIDs(value any) (videoID, browseID, params string) {
	walkMaps(value, func(m map[string]any) {
		if videoID == "" {
			videoID = firstString(m, "videoId")
		}
		if browseID == "" {
			browseID = firstString(m, "browseId")
		}
		if params == "" {
			params = firstString(m, "params")
		}
	})
	return
}

func continuation(value any) *string {
	token := findStringOrdered(value, "continuation", "token")
	if token == "" {
		return nil
	}
	return &token
}

func findStringOrdered(value any, keys ...string) string {
	for _, key := range keys {
		var result string
		walkMapsOrdered(value, func(m map[string]any) {
			if result != "" {
				return
			}
			if s, ok := m[key].(string); ok && s != "" {
				result = s
			}
		})
		if result != "" {
			return result
		}
	}
	return ""
}

// A dedicated playlist shelf owns both the rows and pagination, even when
// its final page has no token and a sibling suggestions shelf does.
func playlistShelf(root any) map[string]any {
	var shelf, fallback map[string]any
	walkMapsOrdered(root, func(m map[string]any) {
		if shelf == nil {
			shelf, _ = m["musicPlaylistShelfRenderer"].(map[string]any)
		}
		if shelf == nil {
			shelf, _ = m["musicPlaylistShelfContinuation"].(map[string]any)
		}
		if fallback == nil {
			fallback, _ = m["musicShelfRenderer"].(map[string]any)
		}
	})
	if shelf == nil {
		return fallback
	}
	return shelf
}

func playlistShelfContinuation(root any) *string {
	if token := shelfContinuationToken(playlistShelf(root)); token != "" {
		return &token
	}
	return nil
}

func shelfContinuationToken(shelf map[string]any) string {
	if raw, ok := shelf["continuations"].([]any); ok {
		for _, item := range raw {
			cont, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if next, ok := cont["nextContinuationData"].(map[string]any); ok {
				if t := firstString(next, "continuation"); t != "" {
					return t
				}
			}
		}
	}
	return findStringOrdered(shelf, "continuation", "token")
}

func parseTracks(root any) []model.Track {
	seen := make(map[string]bool)
	var result []model.Track
	// Only list-item renderers are tracks. musicPlaylistShelfRenderer is a
	// container: feeding it to parseTrack built a phantom row 0 that stole
	// another song's art and a random title from the shelf. Ordered walk keeps
	// document order stable across parses.
	walkMapsOrdered(root, func(m map[string]any) {
		for _, key := range []string{"musicResponsiveListItemRenderer", "playlistPanelVideoRenderer"} {
			renderer, ok := m[key].(map[string]any)
			if !ok {
				continue
			}
			track, ok := parseTrack(renderer)
			if ok && !seen[track.VideoID+"\x00"+valueOrEmpty(track.SetVideoID)] {
				seen[track.VideoID+"\x00"+valueOrEmpty(track.SetVideoID)] = true
				result = append(result, track)
			}
		}
	})
	return result
}

// parsePlaylistTracks is parseTracks with recommendation rows removed. Album
// pages share this parser and have no setVideoId; those rows are kept.
func parsePlaylistTracks(root any) []model.Track {
	if shelf := playlistShelf(root); shelf != nil {
		root = shelf
	}
	return filterPlaylistMembers(parseTracks(root))
}

func filterPlaylistMembers(tracks []model.Track) []model.Track {
	playlistShaped := false
	for _, track := range tracks {
		setID := valueOrEmpty(track.SetVideoID)
		if setID != "" && setID != playlistSetSentinel {
			playlistShaped = true
			break
		}
	}
	out := make([]model.Track, 0, len(tracks))
	for _, track := range tracks {
		setID := valueOrEmpty(track.SetVideoID)
		if setID == playlistSetSentinel {
			continue
		}
		if playlistShaped && setID == "" {
			continue
		}
		out = append(out, track)
	}
	return out
}

func parseTrack(renderer map[string]any) (model.Track, bool) {
	videoID, _, _ := endpointIDs(renderer)
	if videoID == "" {
		videoID = firstString(renderer, "videoId")
	}
	if videoID == "" {
		return model.Track{}, false
	}
	track := model.Track{VideoID: videoID}
	readRuns := func(runs []map[string]any) {
		for _, run := range runs {
			label := firstString(run, "text")
			_, browseID, _ := endpointIDs(run)
			switch {
			case strings.HasPrefix(browseID, "UC"):
				id := browseID
				track.ArtistRuns = append(track.ArtistRuns, model.Artist{Text: label, ID: &id})
			case strings.HasPrefix(browseID, "MPRE"), strings.HasPrefix(browseID, "OLAK"):
				if label != "" {
					setStringPtr(&track.Album, label)
					setStringPtr(&track.AlbumID, browseID)
				}
			case strings.HasSuffix(label, " views"), strings.HasSuffix(label, " plays"):
				setStringPtr(&track.PlayCount, label)
			case strings.HasSuffix(label, " likes"):
				setStringPtr(&track.Likes, label)
			case durationPattern.MatchString(label):
				setStringPtr(&track.Duration, label)
			}
		}
	}
	if columns, ok := renderer["flexColumns"].([]any); ok {
		for i, raw := range columns {
			if i == 0 {
				track.Title = findFirstText(raw)
			}
			readRuns(findRuns(raw))
		}
	} else {
		readRuns(textRuns(renderer["longBylineText"]))
	}
	if track.Title == "" {
		track.Title = deepText(renderer["title"])
	}
	if track.Title == "" {
		// Prefer an ordered title key over findFirstText, which can pick
		// "1:41", "Start mix" or "Like this song" from menu chrome.
		track.Title = findStringOrdered(renderer, "title")
	}
	if track.Title == "" {
		for _, run := range findRuns(renderer) {
			if label := firstString(run, "text"); label != "" && !durationPattern.MatchString(label) {
				track.Title = label
				break
			}
		}
	}
	if track.Title == "" {
		return model.Track{}, false
	}
	if len(track.ArtistRuns) != 0 {
		names := make([]string, 0, len(track.ArtistRuns))
		for _, artist := range track.ArtistRuns {
			names = append(names, artist.Text)
		}
		track.Artists = strings.Join(names, ", ")
		track.ArtistID = track.ArtistRuns[0].ID
	}
	if track.Artists == "" {
		track.Artists = strings.TrimSpace(deepText(renderer["shortBylineText"]))
	}
	if track.Artists == "" {
		track.Artists = findByLabel(renderer, "ARTIST")
	}
	setStringPtr(&track.Thumbnail, itemThumbnail(renderer))
	setStringPtr(&track.SetVideoID, findString(renderer, "playlistSetVideoId", "setVideoId"))
	setStringPtr(&track.AddedBy, findString(renderer, "name"))
	if duration := findDuration(renderer); duration != "" {
		setStringPtr(&track.Duration, duration)
	}
	musicVideoType := strings.ToUpper(findString(renderer, "musicVideoType"))
	track.IsVideo = findBool(renderer, "isVideo") || musicVideoType != "" && !strings.Contains(musicVideoType, "ATV")
	track.IsUpload = findBool(renderer, "isUpload") || strings.Contains(musicVideoType, "UGC") || strings.Contains(musicVideoType, "UPLOAD")
	track.IsCommunityVideo = isCommunityVideo(renderer, videoID)
	track.Explicit = hasBadge(renderer, "EXPLICIT")
	// Menu actions describe what a click would do, not the current rating.
	status := firstString(renderer, "likeStatus")
	if status == "" {
		walkMapsOrdered(renderer, func(m map[string]any) {
			if button, ok := m["likeButtonRenderer"].(map[string]any); ok && status == "" {
				status = firstString(button, "likeStatus")
			}
		})
	}
	if rating := parseRating(status); rating != "" {
		track.Rating = &rating
	}
	return track, true
}

func isCommunityVideo(renderer map[string]any, videoID string) bool {
	if videoID == "" || findBool(renderer, "isUpload") || findBool(renderer, "isPrivate") || findBool(renderer, "isUnlisted") {
		return false
	}
	var community, upload bool
	walkMaps(renderer, func(m map[string]any) {
		endpoint, _ := m["watchEndpoint"].(map[string]any)
		if firstString(endpoint, "videoId") != videoID {
			return
		}
		kind := strings.ToUpper(findString(endpoint, "musicVideoType"))
		community = community || kind == "MUSIC_VIDEO_TYPE_UGC"
		upload = upload || strings.Contains(kind, "UPLOAD")
	})
	return community && !upload
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func findFirstText(value any) string {
	var result string
	walkMaps(value, func(m map[string]any) {
		if result == "" {
			result = deepText(m)
		}
	})
	return result
}

func findRuns(value any) []map[string]any {
	var result []map[string]any
	walkMaps(value, func(m map[string]any) {
		if raw, ok := m["runs"].([]any); ok {
			for _, item := range raw {
				if run, ok := item.(map[string]any); ok {
					result = append(result, run)
				}
			}
		}
	})
	return result
}

func findByLabel(value any, label string) string {
	var result string
	walkMaps(value, func(m map[string]any) {
		if result != "" || firstString(m, "musicPageType") != label {
			return
		}
		result = deepText(m)
	})
	return result
}

func findDuration(value any) string {
	for _, run := range findRuns(value) {
		if text := firstString(run, "text"); durationPattern.MatchString(text) {
			return text
		}
	}
	return ""
}

func findBool(value any, key string) bool {
	result := false
	walkMaps(value, func(m map[string]any) {
		if b, ok := m[key].(bool); ok && b {
			result = true
		}
	})
	return result
}

func hasBadge(value any, marker string) bool {
	found := false
	walkMaps(value, func(m map[string]any) {
		for _, key := range []string{"label", "iconType"} {
			if text, ok := m[key].(string); ok && strings.Contains(strings.ToUpper(text), marker) {
				found = true
			}
		}
	})
	return found
}

func parseRating(value string) model.Rating {
	switch strings.ToUpper(value) {
	case "LIKE", "LIKED":
		return model.RatingLike
	case "DISLIKE", "DISLIKED":
		return model.RatingDislike
	case "INDIFFERENT":
		return model.RatingIndifferent
	default:
		return ""
	}
}

func parseBrowseItems(root any) []model.BrowseItem {
	seen := make(map[string]bool)
	var result []model.BrowseItem
	walkMaps(root, func(m map[string]any) {
		for _, key := range []string{"musicTwoRowItemRenderer", "musicResponsiveListItemRenderer", "musicNavigationButtonRenderer"} {
			renderer, ok := m[key].(map[string]any)
			if !ok {
				continue
			}
			item, ok := parseBrowseItem(renderer)
			if ok && !seen[item.Kind+"\x00"+item.ID] {
				seen[item.Kind+"\x00"+item.ID] = true
				result = append(result, item)
			}
		}
	})
	return result
}

func parseSearchRows(root any) []model.BrowseItem {
	seen := make(map[string]bool)
	var result []model.BrowseItem
	walkMaps(root, func(m map[string]any) {
		section, ok := m["itemSectionRenderer"].(map[string]any)
		if !ok {
			return
		}
		for _, item := range parseBrowseItems(section["contents"]) {
			key := item.Kind + "\x00" + item.ID
			if !seen[key] {
				seen[key] = true
				result = append(result, item)
			}
		}
	})
	return result
}

func parseTopItems(root any) []model.BrowseItem {
	seen := make(map[string]bool)
	var result []model.BrowseItem
	walkMaps(root, func(m map[string]any) {
		card, ok := m["musicCardShelfRenderer"].(map[string]any)
		if !ok {
			return
		}
		if item, ok := parseBrowseItem(card); ok && !item.IsVideo {
			key := item.Kind + "\x00" + item.ID
			if !seen[key] {
				seen[key] = true
				result = append(result, item)
			}
		}
		for _, item := range parseBrowseItems(card["contents"]) {
			key := item.Kind + "\x00" + item.ID
			if !item.IsVideo && !seen[key] {
				seen[key] = true
				result = append(result, item)
			}
		}
	})
	return result
}

func itemNavigation(renderer map[string]any) map[string]any {
	for _, key := range []string{"navigationEndpoint", "onTap", "clickCommand"} {
		if endpoint, ok := renderer[key].(map[string]any); ok {
			return endpoint
		}
	}
	if title, ok := renderer["title"].(map[string]any); ok {
		for _, run := range textRuns(title) {
			if endpoint, ok := run["navigationEndpoint"].(map[string]any); ok {
				return endpoint
			}
		}
	}
	return nil
}

func itemTarget(renderer map[string]any) (videoID, browseID string) {
	if data, ok := renderer["playlistItemData"].(map[string]any); ok {
		videoID = firstString(data, "videoId")
	}
	if videoID == "" {
		videoID = firstString(renderer, "videoId")
	}
	endpoint := itemNavigation(renderer)
	if videoID == "" && endpoint != nil {
		if watch, ok := endpoint["watchEndpoint"].(map[string]any); ok {
			videoID = firstString(watch, "videoId")
		}
	}
	if endpoint != nil {
		if browse, ok := endpoint["browseEndpoint"].(map[string]any); ok {
			browseID = firstString(browse, "browseId")
		}
	}
	if videoID == "" {
		videoID = findString(renderer["overlay"], "videoId")
	}
	return videoID, browseID
}

func itemTitleAndSubtitle(renderer map[string]any) (string, string) {
	if columns, ok := renderer["flexColumns"].([]any); ok {
		title := ""
		subtitle := ""
		if len(columns) > 0 {
			title = findFirstText(columns[0])
		}
		if len(columns) > 1 {
			subtitle = findFirstText(columns[1])
		}
		return title, subtitle
	}
	return deepText(renderer["title"]), deepText(renderer["subtitle"])
}

func parseBrowseItem(renderer map[string]any) (model.BrowseItem, bool) {
	videoID, browseID := itemTarget(renderer)
	id := browseID
	kind := browseKind(browseID, videoID, renderer)
	if videoID != "" && (kind == "song" || id == "") {
		id = videoID
	}
	if id == "" {
		return model.BrowseItem{}, false
	}
	title, subtitle := itemTitleAndSubtitle(renderer)
	item := model.BrowseItem{Kind: kind, ID: id, Title: title}
	if item.Title == "" {
		item.Title = findFirstText(renderer)
	}
	setStringPtr(&item.Subtitle, subtitle)
	setStringPtr(&item.Thumbnail, deepThumbnail(renderer))
	setStringPtr(&item.Duration, findDuration(renderer))
	endpoint := itemNavigation(renderer)
	musicVideoType := strings.ToUpper(findString(endpoint, "musicVideoType"))
	item.IsVideo = findBool(renderer, "isVideo") || musicVideoType != "" && !strings.Contains(musicVideoType, "ATV")
	item.IsUpload = findBool(renderer, "isUpload") || strings.Contains(musicVideoType, "UGC") || strings.Contains(musicVideoType, "UPLOAD")
	item.IsCommunityVideo = kind == "song" && isCommunityVideo(renderer, videoID)
	item.Explicit = hasBadge(renderer, "EXPLICIT")
	for _, run := range findRuns(renderer) {
		_, artistID, _ := endpointIDs(run)
		if strings.HasPrefix(artistID, "UC") {
			id := artistID
			item.ArtistRuns = append(item.ArtistRuns, model.Artist{Text: firstString(run, "text"), ID: &id})
		}
	}
	return item, item.Title != ""
}

func browseKind(browseID, videoID string, value any) string {
	switch {
	case videoID != "":
		return "song"
	case strings.HasPrefix(browseID, "UC"):
		return "artist"
	case strings.HasPrefix(browseID, "MPRE"), strings.HasPrefix(browseID, "OLAK"):
		return "album"
	case strings.HasPrefix(browseID, "VL"), strings.HasPrefix(browseID, "PL"), strings.HasPrefix(browseID, "RD"):
		return "playlist"
	}
	pageType := strings.ToUpper(findString(value, "pageType", "musicPageType"))
	switch {
	case strings.Contains(pageType, "ALBUM"):
		return "album"
	case strings.Contains(pageType, "ARTIST"):
		return "artist"
	case strings.Contains(pageType, "PLAYLIST"):
		return "playlist"
	}
	if videoID != "" {
		return "song"
	}
	return "playlist"
}

func parseShelves(root any) []model.Shelf {
	var result []model.Shelf
	walkMaps(root, func(m map[string]any) {
		for _, key := range []string{"musicCarouselShelfRenderer", "musicShelfRenderer"} {
			renderer, ok := m[key].(map[string]any)
			if !ok {
				continue
			}
			title := findTextForKey(renderer["header"], "title")
			if title == "" {
				title = findFirstText(renderer["title"])
			}
			items := parseBrowseItems(renderer["contents"])
			if title == "" || len(items) == 0 {
				continue
			}
			shelf := model.Shelf{Title: title, Items: items}
			moreID, params := "", ""
			for _, endpointKey := range []string{"moreContentButton", "bottomEndpoint", "bottomButton"} {
				_, candidateID, candidateParams := endpointIDs(renderer[endpointKey])
				if moreID == "" {
					moreID = candidateID
				}
				if params == "" {
					params = candidateParams
				}
			}
			setStringPtr(&shelf.MoreBrowseID, moreID)
			setStringPtr(&shelf.MoreParams, params)
			shelf.TitleIsArtist = strings.HasPrefix(moreID, "UC")
			result = append(result, shelf)
		}
	})
	return result
}

func parseChips(root any) []model.FeedChip {
	seen := make(map[string]bool)
	var chips []model.FeedChip
	walkMaps(root, func(m map[string]any) {
		renderer, ok := m["chipCloudChipRenderer"].(map[string]any)
		if !ok {
			return
		}
		title := deepText(renderer["text"])
		_, _, params := endpointIDs(renderer)
		if title != "" && params != "" && !seen[params] {
			seen[params] = true
			chips = append(chips, model.FeedChip{Title: title, Params: params})
		}
	})
	return chips
}

func parsePlaylistPage(root any) model.PlaylistPage {
	items := parsePlaylistTracks(root)
	cont := playlistShelfContinuation(root)
	if len(items) == 0 {
		cont = nil
	}
	page := model.PlaylistPage{Items: items, Continuation: cont}
	setStringPtr(&page.Title, findHeaderText(root, "title"))
	setStringPtr(&page.Subtitle, findHeaderText(root, "subtitle"))
	setStringPtr(&page.Description, findHeaderText(root, "description"))
	setStringPtr(&page.Thumbnail, findThumbnail(root))
	page.Cover = page.Thumbnail
	privacy := strings.ToUpper(findString(root, "privacy"))
	if privacy != "" {
		page.Privacy = &privacy
	}
	page.Owned = findBool(root, "isEditable") || findBool(root, "owned")
	page.Collaborative = findBool(root, "isCollaborative")
	selected := model.PlaylistSortDefault
	if value := findString(root, "selectedSortOption"); value != "" {
		selected = parsePlaylistSort(value)
	}
	page.SortMenu = &model.PlaylistSortMenu{Selected: &selected, Editable: page.Owned}
	if total := playlistTotal(root); total > 0 {
		page.Total = &total
	}
	return page
}

// playlistTotal reads the playlist's own song count from a subtitle or shelf
// second line ("265 songs"). Nil/0 when YouTube does not state one.
func playlistTotal(root any) int {
	candidates := []string{
		findHeaderText(root, "subtitle"),
		findHeaderText(root, "secondSubtitle"),
	}
	walkMapsOrdered(root, func(m map[string]any) {
		for _, key := range []string{"musicPlaylistShelfRenderer", "musicShelfRenderer"} {
			if shelf, ok := m[key].(map[string]any); ok {
				candidates = append(candidates, deepText(shelf["subtitle"]), deepText(shelf["secondSubtitle"]))
			}
		}
	})
	for _, text := range candidates {
		if n := parseSongCount(text); n > 0 {
			return n
		}
	}
	return 0
}

// songCountPattern matches YouTube's library card ("265 songs") and the
// playlist header's secondSubtitle ("265 tracks").
var songCountPattern = regexp.MustCompile(`(?i)([\d,]+)\s+(?:songs?|tracks?)\b`)

func parseSongCount(text string) int {
	match := songCountPattern.FindStringSubmatch(text)
	if match == nil {
		return 0
	}
	digits := strings.ReplaceAll(match[1], ",", "")
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0
	}
	return n
}

func findHeaderText(root any, key string) string {
	var result string
	walkMaps(root, func(m map[string]any) {
		if result != "" {
			return
		}
		for _, rendererKey := range []string{"musicDetailHeaderRenderer", "musicEditablePlaylistDetailHeaderRenderer", "musicImmersiveHeaderRenderer", "musicVisualHeaderRenderer", "musicResponsiveHeaderRenderer"} {
			if renderer, ok := m[rendererKey].(map[string]any); ok {
				result = deepText(renderer[key])
			}
		}
	})
	return result
}

// applyAlbumHeader gives album rows what only the header carries. Rows ship no art, and on a
// single-artist album no artist either, so a playing track showed neither. A compilation names
// its artists per row; those stay. The cover comes from the header's own thumbnail, never the
// artist avatar under straplineThumbnail.
func applyAlbumHeader(root any, page *model.AlbumPage) {
	var header map[string]any
	walkMaps(root, func(m map[string]any) {
		for _, key := range []string{"musicResponsiveHeaderRenderer", "musicDetailHeaderRenderer"} {
			if h, ok := m[key].(map[string]any); ok && header == nil {
				header = h
			}
		}
	})
	if header == nil {
		return
	}
	cover := ""
	for _, key := range []string{"thumbnail", "thumbnailRenderer", "foregroundThumbnail"} {
		if cover = deepThumbnail(header[key]); cover != "" {
			break
		}
	}
	if cover != "" {
		page.Thumbnail, page.Cover = &cover, &cover
	}
	title := deepText(header["title"])
	artist := deepText(header["straplineTextOne"])
	var runs []model.Artist
	for _, run := range textRuns(header["straplineTextOne"]) {
		if _, browseID, _ := endpointIDs(run); strings.HasPrefix(browseID, "UC") {
			runs = append(runs, model.Artist{Text: firstString(run, "text"), ID: &browseID})
		}
	}
	for i := range page.Items {
		track := &page.Items[i]
		if track.Thumbnail == nil {
			setStringPtr(&track.Thumbnail, cover)
		}
		if track.Artists == "" && artist != "" {
			track.Artists = artist
			track.ArtistRuns = slices.Clone(runs)
			if len(runs) != 0 {
				track.ArtistID = runs[0].ID
			}
		}
		if track.Album == nil {
			setStringPtr(&track.Album, title)
		}
	}
}

func parsePlaylistSort(value string) model.PlaylistSort {
	value = strings.ToLower(value)
	for _, sort := range []model.PlaylistSort{model.PlaylistSortNewest, model.PlaylistSortOldest, model.PlaylistSortTitle, model.PlaylistSortArtist, model.PlaylistSortAlbum, model.PlaylistSortTop} {
		if strings.Contains(value, string(sort)) {
			return sort
		}
	}
	return model.PlaylistSortDefault
}

func parseArtistPage(root any) model.ArtistPage {
	page := model.ArtistPage{Sections: nil}
	setStringPtr(&page.Name, findHeaderText(root, "title"))
	setStringPtr(&page.Thumbnail, findThumbnail(root))
	setStringPtr(&page.Description, findHeaderText(root, "description"))
	setStringPtr(&page.Subscribers, findTextForKey(root, "subscriberCountText"))
	setStringPtr(&page.MonthlyListeners, findTextForKey(root, "monthlyAudience"))
	page.ChannelID = findString(root, "channelId", "externalChannelId")
	page.Subscribed = findBool(root, "subscribed")
	page.TopSongs = parseTracks(root)
	if id := findPrefixedString(root, "playlistId", "RD"); id != "" {
		page.RadioPlaylistID = &id
	}
	for _, shelf := range parseShelves(root) {
		items := make([]model.BrowseItem, 0, len(shelf.Items))
		for _, item := range shelf.Items {
			if !item.IsVideo {
				items = append(items, item)
			}
		}
		if len(items) != 0 {
			page.Sections = append(page.Sections, model.ArtistSection{Title: shelf.Title, Items: items, MoreBrowseID: shelf.MoreBrowseID, MoreParams: shelf.MoreParams})
		}
	}
	return page
}

func parseSuggestions(root any) []string {
	seen := make(map[string]bool)
	var result []string
	walkMaps(root, func(m map[string]any) {
		for _, key := range []string{"query", "suggestion"} {
			if value := firstString(m, key); value != "" && !seen[value] {
				seen[value] = true
				result = append(result, value)
			}
		}
	})
	return result
}

func parseTimedLyrics(root any) []model.LyricsLine {
	var lines []model.LyricsLine
	walkMaps(root, func(m map[string]any) {
		text := firstString(m, "text", "lyricLine")
		if text == "" {
			return
		}
		var ms uint64
		switch value := m["timeMs"].(type) {
		case float64:
			ms = uint64(value)
		case string:
			ms, _ = strconv.ParseUint(value, 10, 64)
		}
		if ms != 0 || m["timeMs"] != nil {
			value := ms
			lines = append(lines, model.LyricsLine{TimeMS: &value, Text: text})
		}
	})
	return lines
}

func parsePlainLyrics(root any) []model.LyricsLine {
	var text string
	walkMaps(root, func(m map[string]any) {
		if text == "" {
			if renderer, ok := m["musicDescriptionShelfRenderer"].(map[string]any); ok {
				text = deepText(renderer["description"])
			}
		}
	})
	if text == "" {
		return nil
	}
	parts := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	lines := make([]model.LyricsLine, 0, len(parts))
	for _, part := range parts {
		lines = append(lines, model.LyricsLine{Text: part})
	}
	return lines
}
