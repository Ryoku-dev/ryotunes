package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/provider/radio"
	"github.com/ryoku-dev/ryotunes/internal/store"
)

func init() {
	register(protocol.MethodGetLibrary, typed(getLibrary))
	register(protocol.MethodGetLibraryAlbums, typed(getLibraryAlbums))
	register(protocol.MethodGetLibraryArtists, typed(getLibraryArtists))
	register(protocol.MethodGetLocalLibrary, typed(getLocalLibrary))
	register(protocol.MethodAddLocalFolder, typed(addLocalFolder))
	register(protocol.MethodRemoveLocalFolder, typed(removeLocalFolder))
	register(protocol.MethodExcludeLocalFolder, typed(excludeLocalFolder))
	register(protocol.MethodPlaylistIndex, typed(playlistIndex))
	register(protocol.MethodSyncPlaylistIndex, typed(syncPlaylistIndex))
	register(protocol.MethodPlayCounts, typed(playCounts))
	register(protocol.MethodListeningStats, typed(listeningStats))
	register(protocol.MethodListeningDays, typed(listeningDays))
	register(protocol.MethodWeekRecap, typed(weekRecap))
	register(protocol.MethodCreatePlaylist, typed(createPlaylist))
	register(protocol.MethodEditPlaylistDetails, typed(editPlaylistDetails))
	register(protocol.MethodDeletePlaylist, typed(deletePlaylist))
	register(protocol.MethodAddToPlaylist, typed(addToPlaylist))
	register(protocol.MethodAddToLocalPlaylist, typed(addToLocalPlaylist))
	register(protocol.MethodRemoveFromPlaylist, typed(removeFromPlaylist))
	register(protocol.MethodSetPlaylistCover, typed(setPlaylistCover))
	register(protocol.MethodSetPlaylistSort, typed(setPlaylistSort))
	register(protocol.MethodSetAlbumSaved, typed(setAlbumSaved))
	register(protocol.MethodExportPlaylistFile, typed(exportPlaylistFile))
	register(protocol.MethodImportPlaylistFile, typed(importPlaylistFile))
}

func now() time.Time { return time.Now() }

func isSmartPlaylist(id string) bool {
	return id == model.OnRepeatPlaylistID || id == model.RecentlyPlayedPlaylistID || id == model.RediscoverPlaylistID
}

// playlistLister gives a library's playlists without reading the rest of it.
type playlistLister interface {
	PlaylistCards(ctx context.Context) ([]model.BrowseItem, error)
}

func getLibrary(ctx context.Context, a *App, _ protocol.Null) ([]model.BrowseItem, error) {
	pr := selectedProvider(a)
	var library model.Library
	var onlineErr error
	if lister, ok := pr.(playlistLister); ok {
		library.Playlists, onlineErr = lister.PlaylistCards(ctx)
	} else if pr.ID() != model.ProviderSoundCloud {
		library, onlineErr = pr.Library(ctx)
	}
	if pr.ID() == model.ProviderLocal {
		return library.Playlists, providerError(pr.ID(), onlineErr)
	}
	device, err := a.Store.LocalPlaylists()
	if err != nil {
		return nil, err
	}
	// Device playlists remain available when the selected account is offline.
	if onlineErr != nil && len(device) == 0 {
		return nil, providerError(pr.ID(), onlineErr)
	}
	items := make([]model.BrowseItem, 0, len(device)+len(library.Playlists)+3)
	if pr.ID() == model.ProviderYouTube && onlineErr == nil {
		smart, err := smartPlaylistCards(ctx, a)
		if err != nil {
			return nil, err
		}
		items = append(items, smart...)
	}
	for _, row := range device {
		subtitle := fmt.Sprintf("%d tracks", row.TrackCount)
		item := model.BrowseItem{Kind: "playlist", ID: row.ID, Title: row.Title, Subtitle: &subtitle}
		if cover, coverErr := a.Store.PlaylistArtwork(row.ID); coverErr == nil && cover != "" {
			item.Thumbnail = &cover
		}
		items = append(items, item)
	}
	if pr.ID() != model.ProviderYouTube {
		playlists := library.Playlists
		if pr.ID() == model.ProviderSpotify || pr.ID() == model.ProviderSubsonic {
			// A cover set here overrides the service's own; copy the cached cards
			// before stamping so the provider's library is not changed.
			playlists = append([]model.BrowseItem(nil), library.Playlists...)
			for i := range playlists {
				if cover, coverErr := a.Store.PlaylistArtwork(playlists[i].ID); coverErr == nil && cover != "" {
					playlists[i].Thumbnail = &cover
				}
			}
		}
		return append(items, playlists...), nil
	}
	for i := range library.Playlists {
		if cover, coverErr := a.Store.PlaylistArtwork(library.Playlists[i].ID); coverErr == nil && cover != "" {
			library.Playlists[i].Thumbnail = &cover
		}
	}
	items = append(items, library.Playlists...)
	return items, nil
}

// smartPlaylistCards are the library cards of the derived playlists that have songs, each
// wearing its own songs' covers (smartPlaylist's Cover).
func smartPlaylistCards(ctx context.Context, a *App) ([]model.BrowseItem, error) {
	var cards []model.BrowseItem
	for _, smartID := range []string{model.OnRepeatPlaylistID, model.RecentlyPlayedPlaylistID, model.RediscoverPlaylistID} {
		page, err := smartPlaylist(ctx, a, smartID)
		if err != nil {
			return nil, err
		}
		if len(page.Items) == 0 || page.Title == nil {
			continue
		}
		cards = append(cards, model.BrowseItem{Kind: "playlist", ID: smartID, Title: *page.Title, Subtitle: page.Subtitle, Thumbnail: page.Cover})
	}
	return cards, nil
}

func getLibraryAlbums(ctx context.Context, a *App, _ protocol.Null) ([]model.BrowseItem, error) {
	pr := selectedProvider(a)
	if pr.ID() == model.ProviderSoundCloud {
		return []model.BrowseItem{}, nil
	}
	library, err := pr.Library(ctx)
	return library.Albums, providerError(pr.ID(), err)
}
func getLibraryArtists(ctx context.Context, a *App, _ protocol.Null) ([]model.BrowseItem, error) {
	pr := selectedProvider(a)
	if pr.ID() == model.ProviderSoundCloud {
		return []model.BrowseItem{}, nil
	}
	library, err := pr.Library(ctx)
	return library.Artists, providerError(pr.ID(), err)
}
func getLocalLibrary(ctx context.Context, a *App, _ protocol.Null) (model.LocalLibrary, error) {
	return a.ScanLocal(ctx)
}
func addLocalFolder(ctx context.Context, a *App, p protocol.PathParams) (model.LocalLibrary, error) {
	return a.AddLocalFolder(ctx, p.Path)
}
func removeLocalFolder(ctx context.Context, a *App, p protocol.PathParams) (model.LocalLibrary, error) {
	return a.RemoveLocalFolder(ctx, p.Path)
}
func excludeLocalFolder(ctx context.Context, a *App, p protocol.PathParams) (model.LocalLibrary, error) {
	return a.scanLocal(ctx, func() (model.LocalLibrary, error) {
		return a.Local.ExcludeFolder(ctx, p.Path)
	})
}
func playlistIndex(_ context.Context, a *App, _ protocol.Null) (model.PlaylistIndex, error) {
	return a.Store.PlaylistIndex()
}
func syncPlaylistIndex(ctx context.Context, a *App, _ protocol.Null) (model.PlaylistIndex, error) {
	account, accountErr := a.YouTube.Account(ctx)
	if accountErr == nil && !account.SignedIn {
		if err := a.Store.ClearPlaylistTracks(); err != nil {
			return nil, err
		}
		return a.Store.PlaylistIndex()
	}
	if at, ok := a.Store.PlaylistIndexSyncedAt(); ok && now().Before(at.Add(6*time.Hour)) {
		return a.Store.PlaylistIndex()
	}
	library, err := a.YouTube.Library(ctx)
	if err != nil {
		return nil, err
	}
	observed := make([]string, 0, len(library.Playlists))
	for _, card := range library.Playlists {
		if model.IsRyotunesOwn(card.ID) || card.ID == "VLLM" {
			continue
		}
		page, err := a.YouTube.Playlist(ctx, card.ID, model.PlaylistSortDefault, false)
		if err != nil {
			observed = append(observed, card.ID)
			continue
		}
		if !page.Owned && !page.Collaborative {
			continue
		}
		ids := make([]string, 0, len(page.Items))
		for _, item := range page.Items {
			ids = append(ids, item.VideoID)
		}
		token := page.Continuation
		for count := 0; token != nil && count < 50; count++ {
			more, moreErr := a.YouTube.PlaylistMore(ctx, *token)
			if moreErr != nil {
				break
			}
			for _, item := range more.Items {
				ids = append(ids, item.VideoID)
			}
			token = more.Continuation
		}
		if err := a.Store.SetPlaylistTracks(card.ID, ids); err != nil {
			return nil, err
		}
		observed = append(observed, card.ID)
	}
	if err := a.Store.PrunePlaylistIndex(observed); err != nil {
		return nil, err
	}
	if err := a.Store.SetPlaylistIndexSyncedAt(now()); err != nil {
		return nil, err
	}
	return a.Store.PlaylistIndex()
}
func playCounts(_ context.Context, a *App, _ protocol.Null) (model.PlayCounts, error) {
	return a.Store.PlayCounts(now().AddDate(0, 0, -30))
}
func listeningStats(_ context.Context, a *App, p protocol.ListeningStatsParams) (model.ListeningStats, error) {
	return a.Store.ListeningStats(p.Period)
}
func listeningDays(_ context.Context, a *App, p protocol.ListeningDaysParams) (model.ListeningDays, error) {
	return a.Store.ListeningDays(p.Days)
}

// subsonicChanged tells the client to read a server playlist again.
func (a *App) subsonicChanged(id string, err error) {
	// a song or list that is gone means the page shown is out of date too
	if (err == nil || errors.Is(err, provider.ErrNotFound)) && model.ProviderOf(id) == model.ProviderSubsonic {
		a.Bus.Emit(protocol.EventLibraryChanged, protocol.LibraryChangedEvent{ID: id})
	}
}

func createPlaylist(ctx context.Context, a *App, p protocol.CreatePlaylistParams) (protocol.PlaylistIDResult, error) {
	title := strings.TrimSpace(p.Title)
	if title == "" {
		return "", fmt.Errorf("Playlist name cannot be empty.")
	}
	title = truncateRunes(title, 150)
	if p.LocalOnly {
		id, err := a.Local.CreatePlaylist(ctx, title)
		return protocol.PlaylistIDResult(id), err
	}
	pr := selectedProvider(a)
	editor, ok := pr.(provider.PlaylistEditor)
	if pr.ID() == model.ProviderYouTube {
		account, accountErr := a.YouTube.Account(ctx)
		if accountErr != nil || !account.SignedIn {
			ok = false
		}
	}
	if pr.ID() == model.ProviderSpotify && !a.Spotify.Status().SignedIn {
		ok = false
	}
	if pr.ID() == model.ProviderSubsonic && !a.Subsonic.Status().SignedIn {
		ok = false
	}
	if !ok {
		editor = a.Local
	}
	id, err := editor.CreatePlaylist(ctx, title)
	a.subsonicChanged(id, err)
	return protocol.PlaylistIDResult(id), providerError(pr.ID(), err)
}
func editPlaylistDetails(ctx context.Context, a *App, p protocol.EditPlaylistDetailsParams) (protocol.Null, error) {
	pr := providerForID(a, p.PlaylistID)
	editor, ok := pr.(provider.PlaylistEditor)
	if !ok {
		return protocol.Null{}, provider.ErrUnsupported
	}
	err := editor.EditPlaylist(ctx, p.PlaylistID, p.Name, p.Description, p.Public)
	a.subsonicChanged(p.PlaylistID, err)
	return protocol.Null{}, providerError(pr.ID(), err)
}
func deletePlaylist(ctx context.Context, a *App, p protocol.PlaylistIDParams) (protocol.Null, error) {
	if isSmartPlaylist(p.PlaylistID) {
		return protocol.Null{}, fmt.Errorf("Smart playlists build themselves from your listening history.")
	}
	if p.PlaylistID == "spotify:playlist:liked" {
		return protocol.Null{}, coded(protocol.ErrorSpotify, "The liked songs playlist cannot be removed.")
	}
	pr := providerForID(a, p.PlaylistID)
	editor, ok := pr.(provider.PlaylistEditor)
	if !ok {
		return protocol.Null{}, provider.ErrUnsupported
	}
	err := editor.DeletePlaylist(ctx, p.PlaylistID)
	a.subsonicChanged(p.PlaylistID, err)
	return protocol.Null{}, providerError(pr.ID(), err)
}
func addToPlaylist(ctx context.Context, a *App, p protocol.PlaylistTrackParams) (*bool, error) {
	if _, ok := radio.UUIDFromID(p.VideoID); ok {
		return nil, fmt.Errorf("Live radio stations cannot be added to song playlists.")
	}
	if model.ProviderOf(p.PlaylistID) == model.ProviderSpotify && model.ProviderOf(p.VideoID) != model.ProviderSpotify {
		return nil, coded(protocol.ErrorSpotify, "Not a Spotify track.")
	}
	if model.ProviderOf(p.PlaylistID) == model.ProviderSubsonic && model.ProviderOf(p.VideoID) != model.ProviderSubsonic {
		return nil, coded(protocol.ErrorSubsonic, "Not a Subsonic track.")
	}
	pr := providerForID(a, p.PlaylistID)
	editor, ok := pr.(provider.PlaylistEditor)
	if !ok {
		return nil, provider.ErrUnsupported
	}
	err := editor.AddToPlaylist(ctx, p.PlaylistID, p.VideoID)
	a.subsonicChanged(p.PlaylistID, err)
	return nil, providerError(pr.ID(), err)
}
func addToLocalPlaylist(ctx context.Context, a *App, p protocol.AddToLocalPlaylistParams) (bool, error) {
	if !strings.HasPrefix(p.PlaylistID, model.LocalPlaylistPrefix) {
		return false, fmt.Errorf("not a device playlist")
	}
	if _, ok := radio.UUIDFromID(p.Item.VideoID); ok {
		return false, fmt.Errorf("Live radio stations cannot be added to song playlists.")
	}
	added, err := a.Local.AddTrackToPlaylist(ctx, p.PlaylistID, cleanTransferTrack(p.Item))
	if err == nil && added {
		a.Bus.Emit(protocol.EventLibraryChanged, protocol.LibraryChangedEvent{ID: p.PlaylistID})
	}
	if err == nil && p.PlaylistID == model.LocalLikedPlaylistID {
		a.rated(likesDevice, likesDevice, p.Item.VideoID, model.RatingLike)
	}
	return added, err
}
func removeFromPlaylist(ctx context.Context, a *App, p protocol.RemoveFromPlaylistParams) (protocol.Null, error) {
	if model.ProviderOf(p.PlaylistID) == model.ProviderSpotify && model.ProviderOf(p.VideoID) != model.ProviderSpotify {
		return protocol.Null{}, coded(protocol.ErrorSpotify, "Not a Spotify track.")
	}
	pr := providerForID(a, p.PlaylistID)
	editor, ok := pr.(provider.PlaylistEditor)
	if !ok {
		return protocol.Null{}, provider.ErrUnsupported
	}
	setID := ""
	if p.SetVideoID != nil {
		setID = *p.SetVideoID
	}
	err := editor.RemoveFromPlaylist(ctx, p.PlaylistID, p.VideoID, setID)
	a.subsonicChanged(p.PlaylistID, err)
	if err == nil && strings.HasPrefix(p.PlaylistID, model.LocalPlaylistPrefix) {
		a.Bus.Emit(protocol.EventLibraryChanged, protocol.LibraryChangedEvent{ID: p.PlaylistID})
	}
	if err == nil && p.PlaylistID == model.LocalLikedPlaylistID {
		a.rated(likesDevice, likesDevice, p.VideoID, model.RatingIndifferent)
	}
	return protocol.Null{}, providerError(pr.ID(), err)
}
func setPlaylistCover(ctx context.Context, a *App, p protocol.SetPlaylistCoverParams) (protocol.SetPlaylistCoverResult, error) {
	if !p.Pick {
		if err := a.Store.ClearPlaylistCover(p.PlaylistID); err != nil {
			return protocol.SetPlaylistCoverResult{}, err
		}
		var thumbnail *string
		if model.ProviderOf(p.PlaylistID) == model.ProviderYouTube {
			rebuilt, err := a.YouTube.ClearPlaylistCover(ctx, p.PlaylistID)
			if err != nil {
				a.Bus.Emit(protocol.EventCoverError, protocol.MessageEvent{Message: "Removed here, but YouTube Music kept its copy."})
			} else {
				thumbnail = rebuilt
			}
		}
		if thumbnail == nil {
			if derived, deriveErr := a.Store.PlaylistArtwork(p.PlaylistID); deriveErr == nil && derived != "" {
				thumbnail = &derived
			}
		}
		a.Bus.Emit(protocol.EventLibraryChanged, protocol.LibraryChangedEvent{ID: p.PlaylistID})
		return protocol.SetPlaylistCoverResult{Thumbnail: thumbnail}, nil
	}
	if p.Path == nil || strings.TrimSpace(*p.Path) == "" {
		return protocol.SetPlaylistCoverResult{}, fmt.Errorf("Pick a JPEG or PNG image.")
	}
	cover, err := a.Store.SetPlaylistCover(p.PlaylistID, *p.Path)
	if err != nil {
		return protocol.SetPlaylistCoverResult{}, err
	}
	if model.ProviderOf(p.PlaylistID) == model.ProviderYouTube {
		if bytes, readErr := os.ReadFile(cover); readErr == nil {
			a.background.Add(1)
			go func() {
				defer a.background.Done()
				if uploadErr := a.YouTube.SetPlaylistCover(a.ctx, p.PlaylistID, bytes); uploadErr != nil {
					a.Bus.Emit(protocol.EventCoverError, protocol.MessageEvent{Message: fmt.Sprintf("Artwork saved here, but the upload to YouTube Music failed: %v", uploadErr)})
				}
			}()
		}
	}
	if model.ProviderOf(p.PlaylistID) == model.ProviderSpotify {
		a.Bus.Emit(protocol.EventCoverError, protocol.MessageEvent{Message: "Cover saved here only. Spotify keeps its own."})
	}
	a.Bus.Emit(protocol.EventLibraryChanged, protocol.LibraryChangedEvent{ID: p.PlaylistID})
	return protocol.SetPlaylistCoverResult{Cover: &cover}, nil
}
func setPlaylistSort(ctx context.Context, a *App, p protocol.SetPlaylistSortParams) (protocol.Null, error) {
	if strings.HasPrefix(p.PlaylistID, model.LocalPlaylistPrefix) {
		return protocol.Null{}, a.Store.SetPlaylistSort(p.PlaylistID, p.Sort)
	}
	if model.ProviderOf(p.PlaylistID) == model.ProviderYouTube {
		return protocol.Null{}, a.YouTube.SetPlaylistSort(ctx, p.PlaylistID, p.Sort)
	}
	if model.ProviderOf(p.PlaylistID) == model.ProviderSpotify {
		// Spotify's order is applied when the page is read, not stored.
		return protocol.Null{}, nil
	}
	return protocol.Null{}, provider.ErrUnsupported
}

// playlistFollower follows or unfollows a playlist on the account.
type playlistFollower interface {
	SetPlaylistFollowed(ctx context.Context, id string, followed bool) error
}

func setAlbumSaved(ctx context.Context, a *App, p protocol.SetAlbumSavedParams) (protocol.Null, error) {
	pr := providerForID(a, p.PlaylistID)
	// Spotify saves a playlist to the account by following it into the rootlist.
	if pr.ID() == model.ProviderSpotify && strings.HasPrefix(p.PlaylistID, "spotify:playlist:") {
		if p.PlaylistID == "spotify:playlist:liked" {
			return protocol.Null{}, coded(protocol.ErrorSpotify, "Liked Songs stays in your library.")
		}
		follower, ok := pr.(playlistFollower)
		if !ok {
			return protocol.Null{}, provider.ErrUnsupported
		}
		if err := follower.SetPlaylistFollowed(ctx, p.PlaylistID, p.Saved); err != nil {
			return protocol.Null{}, providerError(pr.ID(), err)
		}
		a.Bus.Emit(protocol.EventLibraryChanged, protocol.LibraryChangedEvent{ID: p.PlaylistID})
		return protocol.Null{}, nil
	}
	saver, ok := pr.(provider.AlbumSaver)
	if !ok {
		return protocol.Null{}, provider.ErrUnsupported
	}
	if err := saver.SetAlbumSaved(ctx, p.PlaylistID, p.Saved); err != nil {
		return protocol.Null{}, providerError(pr.ID(), err)
	}
	a.Bus.Emit(protocol.EventLibraryChanged, protocol.LibraryChangedEvent{ID: p.PlaylistID})
	return protocol.Null{}, nil
}

const maxTransferBytes = 12 << 20
const maxTransferItems = 5000

func exportPlaylistFile(_ context.Context, _ *App, p protocol.ExportPlaylistFileParams) (bool, error) {
	if len(p.Items) > maxTransferItems {
		return false, fmt.Errorf("Export is limited to 5,000 tracks.")
	}
	path, err := transferPath(p.Path)
	if err != nil {
		return false, err
	}
	if protocol.IsM3U(path) {
		data, err := encodeM3U(path, p.Items)
		if err != nil {
			return false, err
		}
		if err := store.WriteFileAtomic(path, data, 0600); err != nil {
			return false, err
		}
		return true, nil
	}
	for _, item := range p.Items {
		if !portableTrack(item) {
			return false, fmt.Errorf("JSON export supports YouTube Music tracks only. Use M3U/M3U8 for local files.")
		}
	}
	items := make([]model.Track, len(p.Items))
	for i, item := range p.Items {
		items[i] = cleanTransferTrack(item)
	}
	transfer := model.PlaylistTransfer{Version: 1, Title: truncateRunes(strings.TrimSpace(p.Title), 150), Items: items}
	bytes, err := json.MarshalIndent(transfer, "", "  ")
	if err != nil {
		return false, err
	}
	if err := store.WriteFileAtomic(path, append(bytes, '\n'), 0600); err != nil {
		return false, err
	}
	return true, nil
}
func importPlaylistFile(ctx context.Context, a *App, p protocol.PathParams) (protocol.ImportPlaylistFileResult, error) {
	path, err := transferPath(p.Path)
	if err != nil {
		return protocol.ImportPlaylistFileResult{}, err
	}
	// Do not block if the supplied path is a FIFO.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return protocol.ImportPlaylistFileResult{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return protocol.ImportPlaylistFileResult{}, err
	}
	if !info.Mode().IsRegular() {
		return protocol.ImportPlaylistFileResult{}, fmt.Errorf("Choose a regular playlist file.")
	}
	if info.Size() > maxTransferBytes {
		return protocol.ImportPlaylistFileResult{}, fmt.Errorf("That playlist file is too large.")
	}
	bytes, err := io.ReadAll(io.LimitReader(f, maxTransferBytes+1))
	if err != nil {
		return protocol.ImportPlaylistFileResult{}, err
	}
	if len(bytes) > maxTransferBytes {
		return protocol.ImportPlaylistFileResult{}, fmt.Errorf("That playlist file is too large.")
	}
	if protocol.IsM3U(path) {
		var empty protocol.ImportPlaylistFileResult
		names, err := m3uNames(bytes)
		if err != nil {
			return empty, err
		}
		rows, err := a.Store.AllLocalTracks()
		if err != nil {
			return empty, err
		}
		paths := make([]string, len(rows))
		for i, row := range rows {
			paths[i] = row.Path
		}
		dir, err := filepath.Abs(filepath.Dir(path))
		if err != nil {
			return empty, err
		}
		seen := make(map[int]bool)
		var items []model.Track
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return empty, err
			}
			i := matchFile(dir, paths, name)
			if i < 0 {
				return empty, fmt.Errorf("Scan missing music or disambiguate duplicate file names first.")
			}
			if !seen[i] {
				items = append(items, rows[i].Model())
				seen[i] = true
			}
		}
		title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		return protocol.ImportPlaylistFileResult{Title: transferTitle(title), Items: items}, nil
	}
	var transfer model.PlaylistTransfer
	if err := json.Unmarshal(bytes, &transfer); err != nil {
		return protocol.ImportPlaylistFileResult{}, fmt.Errorf("That is not a Ryotunes playlist file.")
	}
	if transfer.Version != 1 || len(transfer.Items) > maxTransferItems {
		return protocol.ImportPlaylistFileResult{}, fmt.Errorf("That playlist file version or size is not supported.")
	}
	for _, item := range transfer.Items {
		if !portableTrack(item) {
			return protocol.ImportPlaylistFileResult{}, fmt.Errorf("That playlist contains unsupported or unsafe track metadata.")
		}
	}
	items := make([]model.Track, len(transfer.Items))
	for i, item := range transfer.Items {
		items[i] = cleanTransferTrack(item)
	}
	return protocol.ImportPlaylistFileResult{Title: transferTitle(transfer.Title), Items: items}, nil
}
func transferTitle(title string) string {
	return truncateRunes(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(title)), 150)
}
func transferPath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" || strings.HasSuffix(raw, string(filepath.Separator)) {
		return "", fmt.Errorf("Choose a playlist file path.")
	}
	path := filepath.Clean(raw)
	if path == "." || filepath.Base(path) == ".." {
		return "", fmt.Errorf("Choose a playlist file path.")
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == "" {
		return path + ".json", nil
	}
	if ext != ".json" && !protocol.IsM3U(path) {
		return "", fmt.Errorf("Playlist files must end in .json, .m3u or .m3u8")
	}
	return path, nil
}
func portableTrack(item model.Track) bool {
	textOK := func(value string, max int) bool {
		return value != "" && len(value) <= max && !strings.ContainsFunc(value, unicode.IsControl)
	}
	if model.ProviderOf(item.VideoID) != model.ProviderYouTube || !textOK(item.VideoID, 256) || !textOK(item.Title, 1024) || !textOK(item.Artists, 1024) {
		return false
	}
	if item.Thumbnail == nil {
		return true
	}
	if len(*item.Thumbnail) > 4096 {
		return false
	}
	u, err := url.Parse(*item.Thumbnail)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}
func cleanTransferTrack(item model.Track) model.Track {
	item.Queued, item.QueuedEnd, item.Autoplay = false, false, false
	item.QueuedFrom, item.QueuedBy, item.SetVideoID, item.AddedBy, item.AddedByAvatar = nil, nil, nil, nil, nil
	return item
}
func truncateRunes(value string, max int) string {
	r := []rune(value)
	if len(r) > max {
		r = r[:max]
	}
	return string(r)
}

func weekRecap(_ context.Context, a *App, p protocol.Null) (model.WeekRecap, error) {
	return a.Store.WeekRecap(time.Now())
}
