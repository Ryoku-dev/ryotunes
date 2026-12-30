package model

import "strings"

// Quality selects stream quality.
type Quality string

const (
	// QualityLow favors lower bitrate streams.
	QualityLow Quality = "LOW"
	// QualityAuto lets the resolver balance quality and availability.
	QualityAuto Quality = "AUTO"
	// QualityHigh favors the best available audio stream.
	QualityHigh Quality = "HIGH"
)

// Stream is a provider-resolved playable resource.
type Stream struct {
	URL        string            `json:"url"`
	Headers    map[string]string `json:"headers,omitempty"`
	UserAgent  string            `json:"userAgent,omitempty"`
	ExpiresAt  *int64            `json:"expiresAt,omitempty"`
	Codec      string            `json:"codec,omitempty"`
	Bitrate    int               `json:"bitrate,omitempty"`
	LoudnessDB *float64          `json:"loudnessDb,omitempty"`
	IsLive     bool              `json:"isLive"`
	// ForceSeekable lets the player seek a stream that declares no length or
	// ranges, as a transcode in progress does.
	ForceSeekable bool `json:"forceSeekable,omitempty"`
	// CacheWhenHeard buffers only a little until the song has been listened
	// to for a while, then all of it, so a dropped connection is not heard.
	CacheWhenHeard bool `json:"cacheWhenHeard,omitempty"`
	// AudioOnly marks a stream from a server that is not trusted to choose
	// what else the player opens.
	AudioOnly bool `json:"audioOnly,omitempty"`
}

// SpotifyWebScheme starts the URL of a stream that Spotify's own player plays.
const SpotifyWebScheme = "spotify-web:"

// InSpotifyPlayer reports a stream that is a request to Spotify's own player:
// there is no audio behind its URL that Ryotunes could read.
func (s Stream) InSpotifyPlayer() bool { return strings.HasPrefix(s.URL, SpotifyWebScheme) }

// QueueItem is a track carrying queue-only metadata.
type QueueItem = Track

// QueueContext is the optional display label for tracks manually added from a collection.
type QueueContext string

// RepeatMode controls queue tail behavior.
type RepeatMode string

const (
	// RepeatOff stops at the queue tail unless autoplay extends it.
	RepeatOff RepeatMode = "off"
	// RepeatAll wraps from the queue tail to its beginning.
	RepeatAll RepeatMode = "all"
	// RepeatOne loops the current track.
	RepeatOne RepeatMode = "one"
)

// QueueSnapshot is the complete queue wire shape.
type QueueSnapshot struct {
	Items        []QueueItem `json:"items"`
	CurrentIndex int         `json:"currentIndex"`
	PlayedFrom   int         `json:"playedFrom"`
	Shuffle      bool        `json:"shuffle"`
	Repeat       RepeatMode  `json:"repeat"`
	SourceName   *string     `json:"sourceName"`
	StopAtEnd    bool        `json:"stopAtEnd,omitempty"`
	RefillPaused bool        `json:"refillPaused,omitempty"`
}

// QueueIndex is the compact queue pointer update emitted when rows are unchanged.
type QueueIndex struct {
	CurrentIndex int        `json:"currentIndex"`
	PlayedFrom   int        `json:"playedFrom"`
	Shuffle      bool       `json:"shuffle"`
	Repeat       RepeatMode `json:"repeat"`
	SourceName   *string    `json:"sourceName"`
	Current      *Track     `json:"current,omitempty"`
}

// PlaybackTrack is the camelCase now-playing projection.
type PlaybackTrack struct {
	IsUpload     bool     `json:"isUpload,omitempty"`
	VideoID      string   `json:"videoId"`
	Title        string   `json:"title"`
	Artists      string   `json:"artists"`
	ArtistID     *string  `json:"artistId"`
	ArtistRuns   []Artist `json:"artistRuns"`
	Thumbnail    *string  `json:"thumbnail"`
	Duration     *string  `json:"duration"`
	StreamClient string   `json:"streamClient"`
	Rating       *Rating  `json:"rating"`
	Plays        *string  `json:"plays,omitempty"`
	Likes        *string  `json:"likes,omitempty"`
	Genre        *string  `json:"genre,omitempty"`

	IsCommunityVideo bool `json:"isCommunityVideo,omitempty"`
}

// PlaybackSnapshot is the complete player wire snapshot.
type PlaybackSnapshot struct {
	Now              *PlaybackTrack `json:"now"`
	Paused           bool           `json:"paused"`
	Position         float64        `json:"position"`
	Duration         float64        `json:"duration"`
	Volume           int            `json:"volume"`
	StopAfterCurrent bool           `json:"stopAfterCurrent"`
	// Loading is set while a song that should play has no sound yet.
	Loading bool `json:"loading,omitempty"`
}

// Advancing reports that audio is moving: neither paused nor still loading.
func (p PlaybackSnapshot) Advancing() bool { return !p.Paused && !p.Loading }

// AudioFx is the five-field playback-effects state used by the daemon and client.
type AudioFx struct {
	Speed     float64 `json:"speed"`
	Semitones int     `json:"semitones"`
	Reverb    float64 `json:"reverb"`
	Bass      float64 `json:"bass"`
	Width     float64 `json:"width"`
}

// DefaultAudioFx returns the neutral effects preset.
func DefaultAudioFx() AudioFx {
	return AudioFx{Speed: 1}
}

// PresetName returns the named sound preset matching these values.
func (fx AudioFx) PresetName() string {
	switch fx {
	case AudioFx{Speed: 1}:
		return "Flat"
	case AudioFx{Speed: .85, Semitones: -2, Reverb: .35}:
		return "Slowed and reverb"
	case AudioFx{Speed: 1.25, Semitones: 3}:
		return "Nightcore"
	case AudioFx{Speed: 1, Bass: 6}:
		return "Bass boost"
	case AudioFx{Speed: 1, Width: 1}:
		return "Wide"
	default:
		return "Custom"
	}
}

// PlaybackParams changes tempo and pitch without altering the other effects bands.
type PlaybackParams struct {
	Speed     float64 `json:"speed"`
	Semitones int     `json:"semitones"`
}

// Waveform is a normalized 0–100 SoundCloud waveform.
type Waveform struct {
	Samples []int `json:"samples"`
}
