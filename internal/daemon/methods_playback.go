package daemon

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	"github.com/ryoku-dev/ryotunes/internal/provider"
	"github.com/ryoku-dev/ryotunes/internal/provider/radio"
)

func init() {
	register(protocol.MethodPlay, typed(play))
	register(protocol.MethodPlayAt, typed(playAt))
	register(protocol.MethodPlayPlaylist, typed(playPlaylist))
	register(protocol.MethodPlayIndex, typed(playIndex))
	register(protocol.MethodNextTrack, typed(nextTrack))
	register(protocol.MethodPrevTrack, typed(prevTrack))
	register(protocol.MethodTogglePause, typed(togglePause))
	register(protocol.MethodSeek, typed(seek))
	register(protocol.MethodSetVolume, typed(setVolume))
	register(protocol.MethodToggleShuffle, typed(toggleShuffle))
	register(protocol.MethodSetRepeat, typed(setRepeat))
	register(protocol.MethodSetStopAfterCurrent, typed(setStopAfterCurrent))
	register(protocol.MethodAddToQueue, typed(addToQueue))
	register(protocol.MethodPlayNext, typed(playNext))
	register(protocol.MethodMoveInQueue, typed(moveInQueue))
	register(protocol.MethodRemoveFromQueue, typed(removeFromQueue))
	register(protocol.MethodStopQueueHere, typed(stopQueueHere))
	register(protocol.MethodClearQueueFromHere, typed(clearQueueFromHere))
	register(protocol.MethodResumeQueue, typed(resumeQueue))
	register(protocol.MethodClearQueued, typed(clearQueued))
	register(protocol.MethodPrefetchStream, typed(prefetchStream))
	register(protocol.MethodGetStream, typed(getStream))
	register(protocol.MethodGetPlayback, typed(getPlayback))
	register(protocol.MethodGetQueue, typed(getQueue))
	register(protocol.MethodExtendQueue, typed(extendQueue))
	register(protocol.MethodSetPlaybackParams, typed(setPlaybackParams))
	register(protocol.MethodSetAudioFx, typed(setAudioFx))
	register(protocol.MethodGetAudioFx, typed(getAudioFx))
	register(protocol.MethodStartRadio, typed(startRadio))
	register(protocol.MethodRadioStations, typed(radioStations))
	register(protocol.MethodPlayRadioStation, typed(playRadioStation))
	register(protocol.MethodGetWaveform, typed(getWaveform))
	register(protocol.MethodRate, typed(rate))
}

func play(ctx context.Context, a *App, p protocol.PlayParams) (protocol.Null, error) {
	item, err := spotifyPlayItem(ctx, p.Item, a.spotifyTrackByURI)
	if err != nil {
		return protocol.Null{}, err
	}
	return protocol.Null{}, a.Queue.Play(ctx, item)
}
func playAt(ctx context.Context, a *App, p protocol.PlayAtParams) (protocol.Null, error) {
	item, err := spotifyPlayItem(ctx, p.Item, a.spotifyTrackByURI)
	if err != nil {
		return protocol.Null{}, err
	}
	return protocol.Null{}, a.Queue.PlayAt(ctx, item, p.Position)
}

// spotifyPlayItem fills a bare Spotify track before it is queued: a pasted
// link carries only the id, and a blank row would reach Now Playing, MPRIS,
// history and the radio seed. A failed lookup is an error, not a blank play.
func spotifyPlayItem(ctx context.Context, item model.Track, lookup func(context.Context, string) (model.Track, error)) (model.Track, error) {
	if model.ProviderOf(item.VideoID) != model.ProviderSpotify || item.Title != "" {
		return item, nil
	}
	return lookup(ctx, item.VideoID)
}

func (a *App) spotifyTrackByURI(ctx context.Context, uri string) (model.Track, error) {
	if a.Spotify == nil {
		return model.Track{}, fmt.Errorf("Spotify is not available")
	}
	return a.Spotify.TrackByURI(ctx, uri)
}
func playPlaylist(ctx context.Context, a *App, p protocol.PlayPlaylistParams) (protocol.Null, error) {
	shuffle := p.Shuffle != nil && *p.Shuffle
	return protocol.Null{}, a.Queue.PlayPlaylist(ctx, p.Items, p.Start, p.SourceID, p.SourceName, shuffle, p.Continuation)
}
func playIndex(ctx context.Context, a *App, p protocol.IndexParams) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.PlayIndex(ctx, p.Index)
}
func nextTrack(ctx context.Context, a *App, _ protocol.Null) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.Next(ctx)
}
func prevTrack(ctx context.Context, a *App, _ protocol.Null) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.Prev(ctx)
}
func togglePause(ctx context.Context, a *App, _ protocol.Null) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.TogglePause(ctx)
}
func seek(_ context.Context, a *App, p protocol.SeekParams) (protocol.Null, error) {
	if math.IsNaN(p.Position) || math.IsInf(p.Position, 0) || p.Position < 0 {
		return protocol.Null{}, fmt.Errorf("Seek position must be a non-negative finite number.")
	}
	return protocol.Null{}, a.Queue.Seek(p.Position)
}
func setVolume(_ context.Context, a *App, p protocol.SetVolumeParams) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.SetVolume(p.Volume)
}
func toggleShuffle(_ context.Context, a *App, _ protocol.Null) (protocol.Null, error) {
	a.Queue.ToggleShuffle()
	return protocol.Null{}, nil
}
func setRepeat(_ context.Context, a *App, p protocol.SetRepeatParams) (protocol.Null, error) {
	if p.Mode != model.RepeatOff && p.Mode != model.RepeatAll && p.Mode != model.RepeatOne {
		return protocol.Null{}, fmt.Errorf("unknown repeat mode: %s", p.Mode)
	}
	return protocol.Null{}, a.Queue.SetRepeat(p.Mode)
}
func setStopAfterCurrent(_ context.Context, a *App, p protocol.SetStopAfterCurrentParams) (protocol.Null, error) {
	a.Queue.SetStopAfterCurrent(p.Enabled)
	return protocol.Null{}, nil
}
func addToQueue(ctx context.Context, a *App, p protocol.AddToQueueParams) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.AddToQueue(ctx, p.Items, p.From, p.Continuation)
}
func playNext(_ context.Context, a *App, p protocol.PlayNextParams) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.PlayNext(p.Items, p.From)
}
func moveInQueue(_ context.Context, a *App, p protocol.MoveInQueueParams) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.MoveInQueue(p.From, p.To)
}
func removeFromQueue(_ context.Context, a *App, p protocol.IndexParams) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.RemoveFromQueue(p.Index)
}
func stopQueueHere(_ context.Context, a *App, p protocol.StopQueueParams) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.StopQueueHere(p.Index, p.VideoID)
}
func clearQueueFromHere(_ context.Context, a *App, p protocol.StopQueueParams) (protocol.Null, error) {
	return protocol.Null{}, a.Queue.ClearQueueFromHere(p.Index, p.VideoID)
}
func resumeQueue(ctx context.Context, a *App, _ protocol.Null) (int, error) {
	return a.Queue.ResumeQueue(ctx)
}
func clearQueued(_ context.Context, a *App, _ protocol.Null) (protocol.Null, error) {
	a.Queue.ClearQueued()
	return protocol.Null{}, nil
}
func prefetchStream(_ context.Context, a *App, p protocol.PrefetchStreamParams) (protocol.Null, error) {
	track := model.Track{VideoID: p.VideoID}
	if p.IsUpload != nil {
		track.IsUpload = *p.IsUpload
	}
	a.background.Add(1)
	go func() {
		defer a.background.Done()
		a.Queue.PrefetchStream(a.ctx, track)
	}()
	return protocol.Null{}, nil
}

// getStream hands a share card the track's stream.
func getStream(ctx context.Context, a *App, p protocol.PrefetchStreamParams) (model.Stream, error) {
	track := model.Track{VideoID: p.VideoID, Title: p.Title, Artists: p.Artists}
	if p.IsUpload != nil {
		track.IsUpload = *p.IsUpload
	}
	track, err := streamTrack(ctx, track, youtubeDownloadSearcher{youtube: a.YouTube, spotify: a.Spotify}.Match)
	if err != nil {
		return model.Stream{}, err
	}
	return a.Queue.Stream(ctx, track)
}

// streamTrack is the track whose stream holds the song's sound. Spotify and
// TIDAL play through their own players and give no stream to cut, so theirs
// is the same recording on YouTube, matched as a download is.
func streamTrack(ctx context.Context, track model.Track, match func(ctx context.Context, id, title, artists string) (string, error)) (model.Track, error) {
	switch model.ProviderOf(track.VideoID) {
	case model.ProviderSpotify, model.ProviderTidal:
	default:
		return track, nil
	}
	if track.Title == "" {
		return track, fmt.Errorf("%w: this source gives no stream to share", provider.ErrUnsupported)
	}
	id, err := match(ctx, track.VideoID, track.Title, track.Artists)
	if err != nil {
		return track, err
	}
	return model.Track{VideoID: id}, nil
}
func getPlayback(_ context.Context, a *App, _ protocol.Null) (model.PlaybackSnapshot, error) {
	return a.Queue.Playback(), nil
}
func getQueue(_ context.Context, a *App, _ protocol.Null) (model.QueueSnapshot, error) {
	return a.Queue.Snapshot(), nil
}
func extendQueue(ctx context.Context, a *App, _ protocol.Null) (int, error) {
	return a.Queue.ExtendQueue(ctx)
}
func setPlaybackParams(_ context.Context, a *App, p model.PlaybackParams) (protocol.Null, error) {
	fx := a.Player.Fx()
	fx.Speed, fx.Semitones = p.Speed, p.Semitones
	if err := a.Player.SetFx(fx); err != nil {
		return protocol.Null{}, err
	}
	a.Bus.Emit(protocol.EventAudioFx, fx)
	return protocol.Null{}, nil
}
func setAudioFx(_ context.Context, a *App, fx model.AudioFx) (protocol.Null, error) {
	if err := a.Player.SetFx(fx); err != nil {
		return protocol.Null{}, err
	}
	a.Bus.Emit(protocol.EventAudioFx, fx)
	return protocol.Null{}, nil
}
func getAudioFx(_ context.Context, a *App, _ protocol.Null) (model.AudioFx, error) {
	return a.Player.Fx(), nil
}
func startRadio(ctx context.Context, a *App, p protocol.StartRadioParams) (protocol.Null, error) {
	if _, ok := radio.UUIDFromID(p.ID); ok || model.ProviderOf(p.ID) == model.ProviderLocal || strings.HasPrefix(p.ID, model.LocalPlaylistPrefix) {
		return protocol.Null{}, fmt.Errorf("This item does not have a YouTube Music radio seed.")
	}
	pr := providerForID(a, p.ID)
	r, ok := pr.(provider.Radio)
	if !ok {
		return protocol.Null{}, provider.ErrUnsupported
	}
	items, continuation, err := r.StartRadio(ctx, p.Kind, p.ID)
	if err != nil {
		return protocol.Null{}, providerError(pr.ID(), err)
	}
	name := p.Name
	cont := &continuation
	if continuation == "" {
		cont = nil
	}
	return protocol.Null{}, a.Queue.PlayPlaylist(ctx, items, nil, &p.ID, name, false, cont)
}
func radioStations(ctx context.Context, a *App, p protocol.RadioStationsParams) ([]model.RadioStation, error) {
	query, offset, limit := "", 0, 36
	if p.Query != nil {
		query = *p.Query
	}
	if p.Offset != nil {
		offset = *p.Offset
	}
	if p.Limit != nil {
		limit = *p.Limit
	}
	return a.Radio.Stations(ctx, query, offset, limit)
}
func playRadioStation(ctx context.Context, a *App, p protocol.PlayRadioStationParams) (protocol.Null, error) {
	station, err := a.Radio.Station(ctx, p.StationUUID)
	if err != nil {
		return protocol.Null{}, err
	}
	return protocol.Null{}, a.Queue.Play(ctx, radio.Track(station))
}
func getWaveform(ctx context.Context, a *App, p protocol.IDParams) (model.Waveform, error) {
	if model.ProviderOf(p.ID) != model.ProviderSoundCloud {
		return model.Waveform{}, fmt.Errorf("get_waveform expects a SoundCloud track id")
	}
	waveform, err := a.SoundCloud.Waveform(ctx, p.ID)
	return waveform, providerError(model.ProviderSoundCloud, err)
}

// rate rates the song with its service (the YouTube Music account, Spotify,
// SoundCloud, the device for local files) or, when that service has no likes
// or YouTube Music is signed out, in the device's Liked songs. A confirmed
// rating is carried onto the queue and now playing and announced to every
// client, so each heart showing the song follows it.
func rate(ctx context.Context, a *App, p protocol.RateParams) (protocol.Null, error) {
	pr := providerForID(a, p.VideoID)
	key, account := string(pr.ID()), ""
	useProvider := pr.ID() == model.ProviderSpotify || pr.ID() == model.ProviderSoundCloud || pr.ID() == model.ProviderTidal || pr.ID() == model.ProviderSubsonic || pr.ID() == model.ProviderLocal
	if pr.ID() == model.ProviderYouTube {
		current, err := pr.Account(ctx)
		useProvider = err == nil && current.SignedIn
		if err == nil {
			account = youtubeAccount(current)
			if a.ratings.setYouTubeAccount(account) {
				a.ratingsChanged()
			}
		}
	}
	if pr.ID() == model.ProviderLocal || !useProvider {
		key, account = likesDevice, likesDevice
	}
	if r, ok := pr.(provider.Rater); ok && useProvider {
		if err := r.Rate(ctx, p.VideoID, p.Rating); err != nil {
			return protocol.Null{}, providerError(pr.ID(), err)
		}
	} else if err := rateOnDevice(ctx, a, p); err != nil {
		return protocol.Null{}, err
	}
	a.rated(key, account, p.VideoID, p.Rating)
	if pr.ID() == model.ProviderTidal && useProvider {
		// The account's Loved tracks are the Liked Songs page's playlist, so a
		// like or unlike there is a library change like any other.
		a.Bus.Emit(protocol.EventLibraryChanged, protocol.LibraryChangedEvent{ID: model.TidalLikedPlaylistID})
	}
	if pr.ID() == model.ProviderSubsonic && useProvider {
		a.Bus.Emit(protocol.EventLibraryChanged, protocol.LibraryChangedEvent{ID: model.SubsonicLikedPlaylistID})
	}
	return protocol.Null{}, nil
}

// rateOnDevice likes a song in the device's Liked songs playlist, or takes it out.
func rateOnDevice(ctx context.Context, a *App, p protocol.RateParams) error {
	if p.Rating == model.RatingLike {
		track := model.Track{VideoID: p.VideoID}
		for _, candidate := range a.Queue.Snapshot().Items {
			if candidate.VideoID == p.VideoID {
				track = candidate
				break
			}
		}
		_, err := a.Local.AddTrackToPlaylist(ctx, model.LocalLikedPlaylistID, track)
		return err
	}
	return a.Local.RemoveFromPlaylist(ctx, model.LocalLikedPlaylistID, p.VideoID, "")
}

func providerForID(a *App, id string) provider.Provider {
	if strings.HasPrefix(id, model.LocalPlaylistPrefix) && a.Local != nil {
		return a.Local
	}
	if p, ok := a.Providers.ForTrack(id); ok {
		return p
	}
	a.mu.Lock()
	selected := a.provider
	a.mu.Unlock()
	if p, ok := a.Providers.Get(model.Provider(selected)); ok {
		return p
	}
	p, _ := a.Providers.Get(model.ProviderYouTube)
	return p
}
