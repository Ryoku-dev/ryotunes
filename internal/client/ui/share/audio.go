package share

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Audio is where a video card's sound comes from: the song's stream as the
// daemon resolved it, and the second the clip starts at.
type Audio struct {
	URL       string
	Headers   map[string]string
	UserAgent string
	Start     float64
}

const (
	audioRate  = 48000
	audioBands = 24
	fftSize    = 2048
)

// cutAudio writes seconds of the song from a.Start to path as raw 16-bit
// stereo PCM, faded in and out so the clip does not click.
func cutAudio(ctx context.Context, a Audio, seconds float64, path string) error {
	args := []string{"-hide_banner", "-loglevel", "error", "-y"}
	if a.UserAgent != "" {
		args = append(args, "-user_agent", a.UserAgent)
	}
	if len(a.Headers) > 0 {
		keys := make([]string, 0, len(a.Headers))
		for key := range a.Headers {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var headers strings.Builder
		for _, key := range keys {
			fmt.Fprintf(&headers, "%s: %s\r\n", key, a.Headers[key])
		}
		args = append(args, "-headers", headers.String())
	}
	// A download comes as an escaped file:// URL; ffmpeg wants the path.
	source := a.URL
	if u, err := url.Parse(source); err == nil && u.Scheme == "file" {
		source = u.Path
	}
	fade := strconv.FormatFloat(seconds-.8, 'f', 2, 64)
	args = append(args,
		"-ss", strconv.FormatFloat(max(a.Start, 0), 'f', 2, 64),
		"-t", strconv.FormatFloat(seconds, 'f', 2, 64),
		"-i", source, "-vn", "-ac", "2", "-ar", strconv.Itoa(audioRate),
		"-af", "afade=t=in:d=0.3,afade=t=out:st="+fade+":d=0.8",
		"-f", "s16le", path)
	return ffmpeg(ctx, args, nil)
}

// spectrum reads the PCM at path and works out the music's band levels for
// every frame at fps: lows to highs on a log scale, each band against its
// own loudest moment, falling back slower than it rises as meters do.
func spectrum(path string, fps, frames int) ([][]float32, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	mono := make([]float64, len(raw)/4)
	for i := range mono {
		left := int16(binary.LittleEndian.Uint16(raw[i*4:]))
		right := int16(binary.LittleEndian.Uint16(raw[i*4+2:]))
		mono[i] = (float64(left) + float64(right)) / 65536
	}
	// band edges in FFT bins, 50 Hz to 14 kHz
	edges := make([]int, audioBands+1)
	for i := range edges {
		hz := 50 * math.Pow(14000.0/50, float64(i)/audioBands)
		edges[i] = max(int(hz*fftSize/audioRate), 1)
	}
	for i := 1; i < len(edges); i++ {
		edges[i] = max(edges[i], edges[i-1]+1)
	}
	window := make([]float64, fftSize)
	for i := range window {
		window[i] = .5 - .5*math.Cos(2*math.Pi*float64(i)/(fftSize-1))
	}
	db := make([][]float64, frames)
	re, im := make([]float64, fftSize), make([]float64, fftSize)
	loudest := math.Inf(-1)
	peak := make([]float64, audioBands)
	for i := range peak {
		peak[i] = math.Inf(-1)
	}
	for frame := range db {
		centre := frame * audioRate / fps
		for i := range re {
			at := centre - fftSize/2 + i
			re[i], im[i] = 0, 0
			if at >= 0 && at < len(mono) {
				re[i] = mono[at] * window[i]
			}
		}
		fft(re, im)
		db[frame] = make([]float64, audioBands)
		for band := range audioBands {
			power := 0.0
			for bin := edges[band]; bin < edges[band+1] && bin < fftSize/2; bin++ {
				power += re[bin]*re[bin] + im[bin]*im[bin]
			}
			power /= float64(edges[band+1] - edges[band])
			value := 10 * math.Log10(power+1e-12)
			db[frame][band] = value
			peak[band] = max(peak[band], value)
			loudest = max(loudest, value)
		}
	}
	out := make([][]float32, frames)
	previous := make([]float64, audioBands)
	for frame := range db {
		out[frame] = make([]float32, audioBands)
		for band := range audioBands {
			// a quiet band never rises above what is really there
			top := max(peak[band], loudest-24)
			level := min(max((db[frame][band]-(top-36))/36, 0), 1)
			level = max(level, previous[band]*.84)
			previous[band] = level
			out[frame][band] = float32(level)
		}
	}
	return out, nil
}

// fft transforms re and im in place; their length is a power of two.
func fft(re, im []float64) {
	n := len(re)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		angle := -2 * math.Pi / float64(size)
		for start := 0; start < n; start += size {
			for k := range size / 2 {
				wr, wi := math.Cos(angle*float64(k)), math.Sin(angle*float64(k))
				a, b := start+k, start+k+size/2
				tr := re[b]*wr - im[b]*wi
				ti := re[b]*wi + im[b]*wr
				re[b], im[b] = re[a]-tr, im[a]-ti
				re[a], im[a] = re[a]+tr, im[a]+ti
			}
		}
	}
}

// spectrumAt hands DrawCard the levels for a moment of a video.
func spectrumAt(levels [][]float32, fps int) func(time.Duration) []float32 {
	return func(at time.Duration) []float32 {
		frame := int(at.Seconds()*float64(fps) + .5)
		if frame < 0 || frame >= len(levels) {
			return nil
		}
		return levels[frame]
	}
}
