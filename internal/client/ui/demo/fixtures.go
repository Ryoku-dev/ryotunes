package demo

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/eq"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/spatial"
)

// Catalogue IDs are bare YouTube Music identifiers used by demo detail routes.
const (
	ArtistID   = "UCkA2M8xJQ6nR5vT9sP3wL7q"
	AlbumID    = "MPREb_KiteMineralLines"
	PlaylistID = "PL_KiteNightSignals"
)

// SpectrumLevels returns the fixed 64-band demo analyser frame.
func SpectrumLevels() []float32 {
	shape := [...]float32{.18, .24, .33, .46, .61, .76, .9, .72, .55, .41, .3, .22, .28, .39, .58, .8}
	levels := make([]float32, 64)
	for index := range levels {
		level := shape[index%len(shape)] - float32(index/16)*.035
		levels[index] = max(.08, level)
	}
	return levels
}

type fixtures struct {
	snapshot         protocol.Snapshot
	tracks           []model.Track
	cards            []model.BrowseItem
	library          []model.BrowseItem
	feed             model.Feed
	focusFeed        model.Feed
	search           model.SearchAll
	playlist         model.PlaylistPage
	album            model.AlbumPage
	artist           model.ArtistPage
	lyrics           model.Lyrics
	radio            []model.RadioStation
	logs             model.LogsResult
	stats            model.ListeningStats
	days             model.ListeningDays
	recap            model.WeekRecap
	downloadSettings model.DownloadSettings
	equalizerPresets []model.EQPreset
	spatialPresets   []model.SpatialPreset
}

func makeFixtures(directory string, playing, empty bool) (fixtures, error) {
	artwork, err := writeArtwork(directory)
	if err != nil {
		return fixtures{}, err
	}

	tracks := make([]model.Track, 12)
	titles := []string{"Stone in the water", "Night train", "Soft voltage", "Aperture", "Borrowed light", "Still room", "Northbound", "Paper satellite", "Low tide", "Signal path", "Warm circuit", "After image"}
	artists := []string{"Kite Assembly", "Mira North", "Glass Harbour", "Low Weather"}
	for index := range tracks {
		albumName := []string{"Mineral lines", "Distance studies", "Quiet machines"}[index%3]
		duration := fmt.Sprintf("%d:%02d", 3+index%3, (index*13+17)%60)
		if index == 0 {
			duration = "3:18"
		}
		thumbnail := artwork[index%len(artwork)]
		albumID := fmt.Sprintf("album-%d", index%3+1)
		artistID := fmt.Sprintf("artist-%d", index%len(artists)+1)
		plays := fmt.Sprintf("%d.%dM", 1+index/4, 2+index%7)
		rating := model.RatingIndifferent
		if index == 0 {
			rating = model.RatingLike
		}
		tracks[index] = model.Track{
			VideoID: fmt.Sprintf("demo-track-%02d", index+1), Title: titles[index], Artists: artists[index%len(artists)],
			ArtistID: &artistID, Album: &albumName, AlbumID: &albumID, Duration: &duration, Thumbnail: &thumbnail,
			ArtistRuns: []model.Artist{{Text: artists[index%len(artists)], ID: &artistID}}, Explicit: index == 7,
			PlayCount: &plays, Plays: &plays, Rating: &rating,
		}
	}

	cards := make([]model.BrowseItem, 32)
	kinds := []string{"album", "artist", "playlist", "song"}
	for index := range cards {
		kind := kinds[index%len(kinds)]
		subtitle := artists[index%len(artists)]
		thumbnail := artwork[index%len(artwork)]
		title := fmt.Sprintf("%s %d", map[string]string{"album": "Record", "artist": "Artist", "playlist": "Mix", "song": "Track"}[kind], index/4+1)
		cards[index] = model.BrowseItem{
			Kind: kind, ID: fmt.Sprintf("demo-%s-%02d", kind, index+1), Title: title,
			Subtitle: &subtitle, Thumbnail: &thumbnail, Explicit: kind == "song" && index%8 == 7,
		}
	}
	shelves := make([]model.Shelf, 3)
	for index, title := range []string{"New from your artists", "Deep focus", "Evening records"} {
		more := fmt.Sprintf("demo-shelf-%d", index+1)
		shelves[index] = model.Shelf{Title: title, Items: append([]model.BrowseItem(nil), cards[index*8:index*8+8]...), MoreBrowseID: &more}
	}
	feed := model.Feed{
		Chips:    []model.FeedChip{{Title: "Energise", Params: "energy"}, {Title: "Focus", Params: "focus"}, {Title: "Unwind", Params: "unwind"}},
		Sections: shelves,
	}
	focusFeed := model.Feed{
		Chips: feed.Chips,
		Sections: []model.Shelf{
			{Title: "Focus rotation", Items: append([]model.BrowseItem(nil), cards[16:24]...)},
			{Title: "Quiet signals", Items: append([]model.BrowseItem(nil), cards[24:32]...)},
		},
	}

	likedSubtitle := "128 songs"
	liked := model.BrowseItem{Kind: "playlist", ID: "RYOTUNES_LIKED", Title: "Liked songs", Subtitle: &likedSubtitle, Thumbnail: &artwork[7]}
	library := []model.BrowseItem{liked}
	library = append(library, derivedPlaylists(artwork)...)
	library = append(library, cardsOfKind(cards, "playlist")[:8]...)

	sourceName := "Mineral lines"
	queue := model.QueueSnapshot{
		Items: append([]model.Track(nil), tracks[:11]...), CurrentIndex: 0, PlayedFrom: 0,
		Repeat: model.RepeatOff, SourceName: &sourceName,
	}
	for index := 1; index <= 6; index++ {
		queue.Items[index].Queued = true
		queue.Items[index].QueuedFrom = &sourceName
	}
	for index := 7; index < len(queue.Items); index++ {
		queue.Items[index].Autoplay = true
	}
	now := model.PlaybackTrack{
		VideoID: tracks[0].VideoID, Title: tracks[0].Title, Artists: tracks[0].Artists,
		ArtistID: tracks[0].ArtistID, ArtistRuns: tracks[0].ArtistRuns, Thumbnail: tracks[0].Thumbnail,
		Duration: tracks[0].Duration, StreamClient: "Web Remixed", Rating: tracks[0].Rating,
		Plays: tracks[0].Plays, Genre: new("Alternative"),
	}
	settings := model.SettingsSnapshot{
		"volume": "68", "proxy": "", "quality": "AUTO", "enable_history": "true", "discord_rpc": "true",
		"close_to_tray": "true", "autostart": "true", "autoplay": "true", "prevent_duplicates": "true",
		"lyrics_boidu": "true", "lyrics_romanize": "true", "low_resource_mode": "false",
		"disabled_stream_clients": "", "ui_scale": "100", "discord_presence_name": "Ryotunes",
	}
	name, handle, email, channel := "Nero", "@nero", "nero@example.invalid", "demo-channel"
	account := model.Account{SignedIn: true, Name: &name, Handle: &handle, Email: &email, ChannelID: &channel}

	nowUnix := time.Now().Unix()
	downloadSettings := model.DownloadSettings{Path: filepath.Join(directory, "Music"), Format: model.DownloadOpus, Workers: 2, OrganizeByArtist: true, EmbedMetadata: true}
	if err := os.MkdirAll(downloadSettings.Path, 0o700); err != nil {
		return fixtures{}, err
	}
	collection, collectionKind := "Mineral lines", "album"
	downloads := model.DownloadSnapshot{ActiveCount: 2}
	for index, progress := range []int{62, 28} {
		track := tracks[index+3]
		downloads.Jobs = append(downloads.Jobs, model.DownloadEntry{
			ID: fmt.Sprintf("demo-download-active-%d", index+1), VideoID: track.VideoID, Title: track.Title,
			Artists: track.Artists, Thumbnail: *track.Thumbnail, Status: model.DownloadStatusDownloading,
			Progress: progress, Source: "YouTube Music", Collection: &collection, CollectionKind: &collectionKind,
			CreatedAt: nowUnix - int64(90+index*45), Settings: downloadSettings,
		})
	}
	for index := range 6 {
		track := tracks[index]
		path := filepath.Join(downloadSettings.Path, fmt.Sprintf("%02d %s.opus", index+1, track.Title))
		file, createErr := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if createErr != nil {
			return fixtures{}, createErr
		}
		size := int64(4+index) * 1024 * 1024
		if truncateErr := file.Truncate(size); truncateErr != nil {
			_ = file.Close()
			return fixtures{}, truncateErr
		}
		if closeErr := file.Close(); closeErr != nil {
			return fixtures{}, closeErr
		}
		finishedAt := nowUnix - int64(3600+index*900)
		downloads.Jobs = append(downloads.Jobs, model.DownloadEntry{
			ID: fmt.Sprintf("demo-download-saved-%d", index+1), VideoID: track.VideoID, Title: track.Title,
			Artists: track.Artists, Thumbnail: *track.Thumbnail, Status: model.DownloadStatusCompleted,
			Progress: 100, Source: "YouTube Music", FilePath: &path, CreatedAt: finishedAt - 120,
			FinishedAt: &finishedAt, Settings: downloadSettings,
		})
	}
	failure := "The source stopped responding. Retry when the connection is stable."
	failedTrack := tracks[8]
	downloads.Jobs = append(downloads.Jobs, model.DownloadEntry{
		ID: "demo-download-failed", VideoID: failedTrack.VideoID, Title: failedTrack.Title,
		Artists: failedTrack.Artists, Thumbnail: *failedTrack.Thumbnail, Status: model.DownloadStatusFailed,
		Progress: 41, Error: &failure, Source: "YouTube Music", CreatedAt: nowUnix - 500, Settings: downloadSettings,
	})

	description, privacy := "A patient record made from room tone, wire and low light.", "PRIVATE"
	selectedSort := model.PlaylistSortNewest
	playlistTitle, playlistSubtitle := "Night signals", "12 songs · 46 min"
	playlist := model.PlaylistPage{
		Title: &playlistTitle, Subtitle: &playlistSubtitle, Thumbnail: &artwork[1], Description: &description,
		Privacy: &privacy, Cover: &artwork[1], Items: append([]model.Track(nil), tracks...), Owned: true,
		SortMenu: &model.PlaylistSortMenu{Selected: &selectedSort, Editable: true},
	}
	albumTitle, albumSubtitle := "Mineral lines", "Kite Assembly · 2026 · 12 songs · 46 min"
	album := model.AlbumPage{
		Title: &albumTitle, Subtitle: &albumSubtitle, Thumbnail: &artwork[0], Description: &description,
		Cover: &artwork[0], Items: append([]model.Track(nil), tracks...),
	}
	artistName, subscribers, listeners, topID, radioID := "Kite Assembly", "128K subscribers", "482K monthly listeners", "demo-top-songs", "demo-artist-radio"
	sectionTitles := []string{"Albums", "Singles and EPs", "Compilations", "Videos", "Appears on", "Featured on", "Fans also like"}
	sectionKinds := []string{"album", "album", "album", "song", "album", "playlist", "artist"}
	artistSections := make([]model.ArtistSection, len(sectionTitles))
	for index := range artistSections {
		items := cardsOfKind(cards, sectionKinds[index])
		more := fmt.Sprintf("demo-artist-section-%d", index+1)
		artistSections[index] = model.ArtistSection{Title: sectionTitles[index], Items: append([]model.BrowseItem(nil), items...), MoreBrowseID: &more}
	}
	artist := model.ArtistPage{
		Name: &artistName, Thumbnail: &artwork[2], Description: &description, Subscribers: &subscribers,
		MonthlyListeners: &listeners, ChannelID: ArtistID, Subscribed: false, RadioPlaylistID: &radioID,
		TopSongs: append([]model.Track(nil), tracks[:5]...), TopSongsID: &topID, Sections: artistSections,
	}

	lyrics := model.Lyrics{Source: "YouTube Music", Synced: true}
	lyricText := []string{
		"Stone in the water", "A line beneath the blue", "夜汽車 carries the quiet home",
		"Every quiet signal finds another room", "Hold the borrowed light",
		"Let the night train through every open window until the shoreline answers in copper",
		"Nothing has to hurry when the copper sky turns", "Nothing has to prove",
		"Turn toward the shoreline", "Hear the copper ring", "Carry what is quiet", "Leave the current singing",
	}
	for index, line := range lyricText {
		start := uint64(50_000 + index*9_000)
		end := start + 8_000
		entry := model.LyricsLine{
			TimeMS: new(start), EndTimeMS: new(end), Text: line,
			Romanized: new(fmt.Sprintf("Reading %02d", index+1)),
		}
		if index%3 == 0 {
			fields := strings.Fields(line)
			span := end - start - 500
			for wordIndex, word := range fields {
				wordStart := start + span*uint64(wordIndex)/uint64(len(fields))
				wordEnd := start + span*uint64(wordIndex+1)/uint64(len(fields))
				entry.Words = append(entry.Words, model.LyricsWord{Text: word, StartMS: wordStart, EndMS: wordEnd})
			}
		}
		if index == 4 {
			entry.Translation = new("Keep the light we were lent")
		}
		lyrics.Lines = append(lyrics.Lines, entry)
	}

	radio := make([]model.RadioStation, 12)
	countries := []string{"Japan", "Iceland", "Canada", "Germany"}
	codecs := []string{"AAC", "MP3", "OGG"}
	tags := []string{"ambient", "jazz", "electronic", "classical"}
	for index := range radio {
		radio[index] = model.RadioStation{
			StationUUID: fmt.Sprintf("demo-radio-%d", index+1), Name: fmt.Sprintf("Signal %02d", index+1),
			StreamURL: "https://radio.invalid/stream", URL: "https://radio.invalid/stream",
			Homepage: "https://radio.invalid", Country: countries[index%len(countries)], CountryCode: []string{"JP", "IS", "CA", "DE"}[index%4],
			Tags: tags[index%len(tags)], Codec: codecs[index%len(codecs)], Bitrate: int64(96 + index%4*32),
			Votes: int64(90 + index*13), ClickCount: int64(500 + index*71), Favicon: artwork[index%len(artwork)],
		}
	}
	logEntries := []model.LogEntry{
		{Timestamp: time.Now().Add(-3 * time.Minute).Format(time.RFC3339), Level: "info", Source: "daemon", Target: "player", Message: "Playback restored"},
		{Timestamp: time.Now().Add(-2 * time.Minute).Format(time.RFC3339), Level: "warn", Source: "daemon", Target: "provider:youtube", Message: "Stream fallback selected"},
		{Timestamp: time.Now().Add(-time.Minute).Format(time.RFC3339), Level: "error", Source: "client", Target: "art", Message: "One cover was unavailable"},
	}
	logs := model.LogsResult{
		Entries: logEntries, Total: len(logEntries), Errors: 1, Warnings: 1, Path: filepath.Join(directory, "demo.log"),
		FileBytes: 18432, EngineVersion: "mpv 0.40.0", MPRIS: true,
	}
	stats := model.ListeningStats{
		Period: model.ListeningWeek, Plays: 42, KnownDurationSeconds: 9820,
		TopArtists: []model.ArtistPlayCount{{Name: "Kite Assembly", Plays: 14}},
		TopTracks:  []model.TrackPlayCount{{Title: tracks[0].Title, Artists: tracks[0].Artists, Plays: 6}},
	}
	days := demoListeningDays(time.Now(), false)
	recap := demoWeekRecap(time.Now(), tracks)

	manual := true
	personalState := state.EmptyPersonal()
	for index := 0; index < 4; index++ {
		personalState.Picks = append(personalState.Picks, state.Pick{
			BrowseItem: cards[index*4+2], LastUsedAt: time.Now().Add(-time.Duration(index+1) * time.Hour).UnixMilli(), Manual: &manual,
		})
	}
	personalState.Saved = append(personalState.Saved, library...)
	personalState.Pins = []string{library[3].ID, library[4].ID, library[5].ID}
	for index := 0; index < 4; index++ {
		track := tracks[index]
		item := model.BrowseItem{Kind: "song", ID: track.VideoID, Title: track.Title, Subtitle: &track.Artists, Thumbnail: track.Thumbnail}
		personalState.Recent[track.VideoID] = state.RecentItem{BrowseItem: item, ArtistID: track.ArtistID, At: time.Now().Add(-time.Duration(index+1) * 20 * time.Minute).UnixMilli()}
	}
	for index, artistName := range artists {
		artistID := fmt.Sprintf("artist-%d", index+1)
		personalState.Artists[artistID] = state.ArtistStat{Name: artistName, Count: 7 - index, LastPlayedAt: time.Now().Add(-time.Duration(index+1) * time.Hour).UnixMilli()}
	}
	personalState.Home.Order = []string{"shortcuts", "continue-listening", "picked-for-you"}
	personal, err := state.MarshalPersonal(personalState)
	if err != nil {
		return fixtures{}, err
	}
	premium := true
	spotifyName, soundcloudName, tidalName, tidalQuality := "Nero on Spotify", "nero", "Nero", "LOSSLESS"
	spotifyStatus := model.SpotifyStatus{SignedIn: true, Stored: true, Name: &spotifyName, Premium: &premium}
	// Demo variants of the Settings account row: a Free plan and an offline restore.
	switch os.Getenv("RYOTUNES_DEMO_SPOTIFY") {
	case "free":
		free := false
		spotifyStatus.Premium = &free
	case "offline":
		message := "Spotify could not be reached; Ryotunes will keep trying"
		spotifyStatus = model.SpotifyStatus{Stored: true, Error: &message}
	}
	equalizer := model.Equalizer{
		Enabled: true, Preamp: -2.5, Preset: "Mineral lift",
		Bands: []model.EQBand{
			{Type: model.EQHighPass, Frequency: 32, Q: .71, Enabled: true},
			{Type: model.EQLowShelf, Frequency: 90, Gain: 3.5, Q: .8, Enabled: true},
			{Type: model.EQPeak, Frequency: 280, Gain: -2, Q: 1.2, Enabled: true},
			{Type: model.EQPeak, Frequency: 1200, Gain: 2.8, Q: 1.4, Enabled: true},
			{Type: model.EQPeak, Frequency: 4200, Gain: 3.2, Q: 1.1, Enabled: true},
			{Type: model.EQHighShelf, Frequency: 10500, Gain: -1.5, Q: .7, Enabled: true},
		},
	}
	equalizerPresets := eq.Builtins()
	equalizerPresets = append(equalizerPresets, model.EQPreset{
		Name: "Mineral lift", Preamp: equalizer.Preamp, Bands: append([]model.EQBand(nil), equalizer.Bands...),
	})
	spatialStage := model.Spatial{
		Enabled: true, X: -.35, Depth: -.3, Preset: "Mineral stage", Split: true,
		Low:  model.SpatialPoint{X: -.35, Depth: -.3},
		Mid:  model.SpatialPoint{X: .15, Depth: .1},
		High: model.SpatialPoint{X: .4, Depth: .45},
	}
	spatialPresets := spatial.Builtins()
	spatialPresets = append(spatialPresets, spatial.PresetFromStage("Mineral stage", spatialStage))
	playback := model.PlaybackSnapshot{Now: &now, Paused: !playing, Position: 105, Duration: 198, Volume: 68}
	if empty {
		equalizer = eq.Default()
		spatialStage = spatial.Default()
		spatialPresets = spatial.Builtins()
		playback = model.PlaybackSnapshot{Paused: true, Volume: 68}
		queue = model.QueueSnapshot{CurrentIndex: -1, Repeat: model.RepeatOff}
		downloads = model.DownloadSnapshot{}
		playlist.Items = nil
		album.Items = nil
		artist.TopSongs = nil
		artist.Sections = nil
		tracks = nil
		cards = nil
		library = nil
		feed = model.Feed{}
		focusFeed = model.Feed{}
		radio = nil
		logs.Entries = nil
		logs.Total, logs.Errors, logs.Warnings = 0, 0, 0
		stats = model.ListeningStats{Period: model.ListeningWeek}
		days = demoListeningDays(time.Now(), true)
		recap = model.WeekRecap{}
		personal, err = state.MarshalPersonal(state.EmptyPersonal())
		if err != nil {
			return fixtures{}, err
		}
	}
	provider := model.ProviderYouTube
	search := searchAll(cards)
	if !empty && os.Getenv("RYOTUNES_DEMO_PROVIDER") == "spotify" {
		provider = model.ProviderSpotify
		feed, cards, search = spotifyDemo(artwork, tracks)
		// The personal picks are YouTube-shaped; let the Spotify shelves speak.
		personal, err = state.MarshalPersonal(state.EmptyPersonal())
		if err != nil {
			return fixtures{}, err
		}
	}
	snapshot := protocol.Snapshot{
		Playback: playback,
		Queue:    queue, Settings: settings, Auth: account, AudioFx: model.DefaultAudioFx(),
		Equalizer: equalizer, Spatial: spatialStage, Provider: provider, Downloads: downloads, Personal: personal,
		Spotify:    spotifyStatus,
		SoundCloud: model.SoundCloudStatus{SignedIn: true, Name: &soundcloudName},
		Tidal:      model.TidalStatus{SignedIn: true, Name: &tidalName, Quality: &tidalQuality, HasCredentials: true},
		LT:         model.LTState{Status: "idle", ServerURL: "wss://sync.ryotunes.invalid", Users: []model.LTUser{}, Queue: []model.LTTrack{}},
	}
	f := fixtures{
		snapshot: snapshot, tracks: tracks, cards: cards, library: library, feed: feed, focusFeed: focusFeed, search: search,
		playlist: playlist, album: album, artist: artist, lyrics: lyrics, radio: radio, logs: logs, stats: stats, days: days, recap: recap,
		equalizerPresets: equalizerPresets, spatialPresets: spatialPresets, downloadSettings: downloadSettings,
	}
	if demoProvider() == model.ProviderSpotify {
		f = spotifyFixtures(f, artwork)
	}
	return f, nil
}

// demoProvider is the source the demo client shows: YouTube Music by default,
// or RYOTUNES_DEMO_PROVIDER=spotify to review the Spotify surfaces offline.
func demoProvider() model.Provider {
	if model.Provider(os.Getenv("RYOTUNES_DEMO_PROVIDER")) == model.ProviderSpotify {
		return model.ProviderSpotify
	}
	return model.ProviderYouTube
}

// demoFolders files a few of the playlists as a Spotify account with folders
// would: one folder with another inside, and an empty one.
func demoFolders(playlists []model.BrowseItem) []model.BrowseItem {
	out := append([]model.BrowseItem(nil), playlists...)
	focus := model.FolderRef{ID: "spotify:folder:focus", Title: "Focus"}
	deep := model.FolderRef{ID: "spotify:folder:deep", Title: "Deep work"}
	for i := range out {
		switch i {
		case 1:
			out[i].Folders = []model.FolderRef{focus}
		case 2, 3:
			out[i].Folders = []model.FolderRef{focus, deep}
		}
	}
	return append(out, model.BrowseItem{Kind: model.FolderKind, ID: "spotify:folder:archive", Title: "Archive"})
}

// spotifyFixtures turns the demo catalogue into a signed-in Spotify account:
// liked songs carry hearts, playlists the account owns are editable and the
// followed ones are not, and Liked Songs is the playlist page.
func spotifyFixtures(f fixtures, artwork []string) fixtures {
	f.snapshot.Provider = model.ProviderSpotify
	for i := range f.tracks {
		t := &f.tracks[i]
		t.VideoID = fmt.Sprintf("spotify:track:demo%02d", i+1)
		artistID := fmt.Sprintf("spotify:artist:demo%d", i%4+1)
		albumID := fmt.Sprintf("spotify:album:demo%d", i%3+1)
		t.ArtistID = &artistID
		t.AlbumID = &albumID
		t.ArtistRuns = []model.Artist{{Text: t.Artists, ID: &artistID}}
		rating := model.RatingIndifferent
		if i < 4 {
			rating = model.RatingLike
		}
		t.Rating = &rating
	}
	for i := range f.cards {
		c := &f.cards[i]
		if !strings.HasPrefix(c.ID, "spotify:") {
			c.ID = fmt.Sprintf("spotify:%s:demo%02d", c.Kind, i+1)
		}
		if c.Kind == "playlist" {
			// every other playlist is followed, not owned: not editable
			c.Editable = (i/4)%2 == 0
		}
	}
	likedSubtitle := "128 songs"
	library := []model.BrowseItem{{Kind: "playlist", ID: "spotify:playlist:liked", Title: "Liked Songs", Subtitle: &likedSubtitle, Thumbnail: &artwork[7]}}
	playlists := cardsOfKind(f.cards, "playlist")
	library = append(library, demoFolders(playlists[:min(8, len(playlists))])...)
	f.library = library

	playlistTitle, playlistSubtitle := "Liked Songs", "12 songs · 46 min"
	selectedSort := model.PlaylistSortNewest
	f.playlist = model.PlaylistPage{
		Title: &playlistTitle, Subtitle: &playlistSubtitle, Thumbnail: &artwork[1], Cover: &artwork[1],
		Items: append([]model.Track(nil), f.tracks...), Owned: true,
		SortMenu: &model.PlaylistSortMenu{Selected: &selectedSort, Editable: true},
	}
	f.album.Items = append([]model.Track(nil), f.tracks...)

	f.snapshot.Queue.Items = append([]model.Track(nil), f.tracks[:11]...)
	f.snapshot.Queue.CurrentIndex = 0
	if now := f.snapshot.Playback.Now; now != nil {
		now.VideoID = f.tracks[0].VideoID
		now.ArtistID = f.tracks[0].ArtistID
		now.ArtistRuns = f.tracks[0].ArtistRuns
		now.Rating = f.tracks[0].Rating
	}
	return f
}

// spotifyDemo builds Spotify home shelves and search results for the demo when
// RYOTUNES_DEMO_PROVIDER=spotify. IDs are spotify: so routing and covers resolve.
func spotifyDemo(artwork []string, tracks []model.Track) (model.Feed, []model.BrowseItem, model.SearchAll) {
	names := []string{"Kite Assembly", "Mira North", "Glass Harbour", "Low Weather"}
	artists := make([]model.BrowseItem, len(names))
	for i, name := range names {
		thumb := artwork[i%len(artwork)]
		artists[i] = model.BrowseItem{Kind: "artist", ID: fmt.Sprintf("spotify:artist:demo%d", i+1), Title: name, Thumbnail: &thumb}
	}
	albumTitles := []string{"Mineral lines", "Distance studies", "Quiet machines"}
	albums := make([]model.BrowseItem, len(albumTitles))
	for i, title := range albumTitles {
		thumb := artwork[(i+1)%len(artwork)]
		sub := names[i%len(names)]
		albums[i] = model.BrowseItem{Kind: "album", ID: fmt.Sprintf("spotify:album:demo%d", i+1), Title: title, Subtitle: &sub, Thumbnail: &thumb}
	}
	mixTitles := []string{"Daily Mix 1", "Discover Weekly", "Release Radar", "Daily Mix 2"}
	playlists := make([]model.BrowseItem, len(mixTitles))
	for i, title := range mixTitles {
		thumb := artwork[(i+3)%len(artwork)]
		sub := "Spotify"
		playlists[i] = model.BrowseItem{Kind: "playlist", ID: fmt.Sprintf("spotify:playlist:demo%d", i+1), Title: title, Subtitle: &sub, Thumbnail: &thumb}
	}
	songs := make([]model.BrowseItem, 0, len(tracks))
	for i, t := range tracks {
		thumb := artwork[i%len(artwork)]
		songs = append(songs, model.BrowseItem{Kind: "track", ID: fmt.Sprintf("spotify:track:demo%02d", i+1), Title: t.Title, Subtitle: &t.Artists, Thumbnail: &thumb, Duration: t.Duration})
	}
	feed := model.Feed{Sections: []model.Shelf{
		{Title: "Recently played", Items: append(append([]model.BrowseItem{}, albums...), playlists[0])},
		{Title: "Jump back in", Items: []model.BrowseItem{albums[1], playlists[1], artists[0]}},
		{Title: "Made for you", Items: append([]model.BrowseItem{}, playlists...)},
	}}
	cards := append(append(append([]model.BrowseItem{}, artists...), albums...), playlists...)
	search := model.SearchAll{Top: []model.BrowseItem{artists[0]}, Songs: songs, Albums: albums, Artists: artists, Playlists: playlists}
	return feed, cards, search
}

func writeArtwork(directory string) ([]string, error) {
	grounds := []color.NRGBA{
		{R: 90, G: 95, B: 120, A: 255}, {R: 105, G: 120, B: 95, A: 255},
		{R: 120, G: 120, B: 90, A: 255}, {R: 105, G: 95, B: 120, A: 255},
		{R: 120, G: 95, B: 115, A: 255}, {R: 75, G: 95, B: 75, A: 255},
		{R: 105, G: 85, B: 105, A: 255}, {R: 100, G: 80, B: 100, A: 255},
	}
	vibrants := []color.NRGBA{
		{R: 239, G: 93, B: 72, A: 255}, {R: 76, G: 184, B: 218, A: 255},
		{R: 238, G: 167, B: 58, A: 255}, {R: 93, G: 206, B: 161, A: 255},
		{R: 92, G: 174, B: 232, A: 255}, {R: 235, G: 104, B: 176, A: 255},
		{R: 129, G: 91, B: 224, A: 255}, {R: 222, G: 118, B: 62, A: 255},
	}
	urls := make([]string, len(grounds))
	for index, ground := range grounds {
		path := filepath.Join(directory, fmt.Sprintf("art-%02d.png", index+1))
		file, err := os.Create(path)
		if err != nil {
			return nil, err
		}
		cover := image.NewNRGBA(image.Rect(0, 0, 192, 192))
		for y := range 192 {
			for x := range 192 {
				fill := ground
				if x >= 80 && x < 176 && y >= 32 && y < 152 && (x-80)+(y-32) >= 20 {
					fill = vibrants[index]
				}
				cover.SetNRGBA(x, y, fill)
			}
		}
		if err := png.Encode(file, cover); err != nil {
			_ = file.Close()
			return nil, err
		}
		if err := file.Close(); err != nil {
			return nil, err
		}
		urls[index] = "file://" + path
	}
	return urls, nil
}

// demoListeningDays is the demo's 30-day listening series, ending today. Its last seven days
// add up to the demo's weekly stats (42 plays, 9820 s); empty is every day at zero.
func demoListeningDays(now time.Time, empty bool) model.ListeningDays {
	// the last seven, 4 7 3 9 6 8 5, are the week of the demo's stats
	plays := [30]int{2, 0, 3, 5, 1, 4, 6, 2, 0, 3, 7, 5, 2, 4, 3, 6, 8, 1, 0, 5, 4, 3, 4, 4, 7, 3, 9, 6, 8, 5}
	out := model.ListeningDays{Days: make([]model.DailyListening, len(plays))}
	for index := range plays {
		day := &out.Days[index]
		day.Date = time.Date(now.Year(), now.Month(), now.Day()-(len(plays)-1-index), 0, 0, 0, 0, now.Location()).Format(time.DateOnly)
		if empty {
			continue
		}
		day.Plays = plays[index]
		day.KnownDurationSeconds = int64(plays[index]) * 234
	}
	if !empty {
		out.Days[len(plays)-1].KnownDurationSeconds -= 8
	}
	return out
}

// derivedPlaylists are the library's daemon-made cards: On Repeat wearing the four-cover
// mosaic of its own songs (as the daemon derives it), and a device playlist with no songs
// yet, which has no cover at all and shows the empty plate.
func derivedPlaylists(artwork []string) []model.BrowseItem {
	mosaic, _ := json.Marshal([]string{artwork[0], artwork[1], artwork[2], artwork[3]})
	cover := model.CollageThumbnailPrefix + string(mosaic)
	repeatSubtitle := "24 songs you've played most this month"
	emptySubtitle := "0 tracks · Stored on this device"
	return []model.BrowseItem{
		{Kind: "playlist", ID: model.OnRepeatPlaylistID, Title: "On Repeat", Subtitle: &repeatSubtitle, Thumbnail: &cover},
		{Kind: "playlist", ID: model.LocalPlaylistPrefix + "demo-empty", Title: "Road trip", Subtitle: &emptySubtitle},
	}
}

// demoWeekRecap is the week the demo was heard: the same 42 plays and 9820
// seconds the stats carry, told as the recap page reads them.
func demoWeekRecap(now time.Time, tracks []model.Track) model.WeekRecap {
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	weekStart := midnight.AddDate(0, 0, -6)
	recap := model.WeekRecap{
		Have: true, FirstDate: weekStart.Format(time.DateOnly), LastDate: midnight.Format(time.DateOnly),
		Days:    []int64{1_200_000, 900_000, 2_100_000, 640_000, 1_500_000, 2_680_000, 800_000},
		TotalMs: 9_820_000, Plays: 42, PreviousMs: 7_400_000,
		SongCount: 12, ArtistCount: 4, NewSongs: 2, BusiestDay: 5, PeakHour: 21,
	}
	hours := make([]int64, 24)
	hours[9], hours[13], hours[18], hours[21], hours[23] = 600_000, 1_200_000, 2_300_000, 3_400_000, 500_000
	recap.Hours = hours
	shapes := []int64{2_400_000, 1_800_000, 1_300_000, 900_000, 600_000}
	plays := []int{8, 6, 5, 3, 2}
	seen := make(map[string]bool)
	for index := range min(len(shapes), len(tracks)) {
		track := tracks[index]
		recap.Songs = append(recap.Songs, model.RecapTrack{Track: track, Ms: shapes[index], Plays: plays[index], New: index >= 3})
		if !seen[track.Artists] {
			seen[track.Artists] = true
			var artistID string
			if track.ArtistID != nil {
				artistID = *track.ArtistID
			}
			recap.Artists = append(recap.Artists, model.RecapArtist{Name: track.Artists, ArtistID: artistID, Ms: 2_000_000, Plays: 9, Songs: 3})
		}
	}
	sort.Slice(recap.Artists, func(i, j int) bool { return recap.Artists[i].Name < recap.Artists[j].Name })
	return recap
}
