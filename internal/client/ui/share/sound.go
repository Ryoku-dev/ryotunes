package share

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Stream is where a song's sound comes from, as the daemon resolved it.
type Stream struct {
	URL       string
	Headers   map[string]string
	UserAgent string
}

// Sound is a whole song decoded to a file while its card is being made:
// what the waveform shows, the part you hear and the video's sound all come
// from it, so the song is fetched once. It fills from the start; Close
// removes it.
type Sound struct {
	path   string
	cancel context.CancelFunc
	ended  chan struct{}

	mu     sync.Mutex
	peaks  []float32
	loud   float32
	size   int64
	err    error
	closed bool
}

// PeakRate is how many waveform levels a second of the song has.
const PeakRate = 20

// soundDir holds the songs being shared.
func soundDir() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "ryotunes", "share")
	return dir, os.MkdirAll(dir, 0o700)
}

// soundLimit is the most of a recording that is read, in seconds.
// ponytail: past the first hour of a long mix a card is silent; read from
// the chosen part on if that is ever missed.
const soundLimit = "3600"

// OpenSound starts decoding the stream. changed is called from another
// goroutine whenever more of the song is in, and once at its end.
func OpenSound(stream Stream, changed func()) (*Sound, error) {
	dir, err := soundDir()
	if err != nil {
		return nil, err
	}
	// a window that was killed left its song behind; none is made for hours
	old, _ := filepath.Glob(filepath.Join(dir, "*.pcm"))
	for _, path := range old {
		if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) > 6*time.Hour {
			_ = os.Remove(path)
		}
	}
	file, err := os.CreateTemp(dir, "*.pcm")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Sound{path: file.Name(), cancel: cancel, ended: make(chan struct{})}
	input, body, err := stream.source(ctx)
	if err != nil {
		cancel()
		_ = file.Close()
		_ = os.Remove(s.path)
		return nil, fmt.Errorf("read the song: %w", err)
	}
	cmd := exec.CommandContext(ctx, "ffmpeg", append(input, "-t", soundLimit, "-vn", "-ac", "2", "-ar", strconv.Itoa(audioRate), "-f", audioFormat, "-")...)
	if body != nil {
		cmd.Stdin = body
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		_ = file.Close()
		_ = os.Remove(s.path)
		return nil, fmt.Errorf("read the song: %w", err)
	}
	go func() {
		err := s.fill(file, out, changed)
		if body != nil {
			defer body.Close()
		}
		if waitErr := cmd.Wait(); err == nil && waitErr != nil {
			err = fmt.Errorf("read the song: %s", strings.TrimSpace(stderr.String()+" "+waitErr.Error()))
		}
		_ = file.Close()
		s.mu.Lock()
		s.err = err
		if s.closed {
			_ = os.Remove(s.path)
		}
		s.mu.Unlock()
		close(s.ended)
		changed()
	}()
	return s, nil
}

func (stream Stream) input() []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if stream.UserAgent != "" {
		args = append(args, "-user_agent", stream.UserAgent)
	}
	if len(stream.Headers) > 0 {
		keys := make([]string, 0, len(stream.Headers))
		for key := range stream.Headers {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var headers strings.Builder
		for _, key := range keys {
			fmt.Fprintf(&headers, "%s: %s\r\n", key, stream.Headers[key])
		}
		args = append(args, "-headers", headers.String())
	}
	// a download comes as an escaped file:// URL; ffmpeg wants the path
	source := stream.URL
	if u, err := url.Parse(source); err == nil && u.Scheme == "file" {
		source = u.Path
	}
	return append(args, "-i", source)
}

// source is how ffmpeg gets the song. An address on this computer holds the
// relay's secret, and every user can read a command line, so that song is
// fetched here and piped in. The caller's context ends the fetch.
func (stream Stream) source(ctx context.Context) ([]string, io.ReadCloser, error) {
	u, err := url.Parse(stream.URL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" {
		return stream.input(), nil, nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, stream.URL, nil)
	if err != nil {
		return nil, nil, err
	}
	// no proxy for this computer
	response, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(request)
	if err != nil {
		return nil, nil, errors.New("the song could not be fetched")
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, nil, errors.New("the song could not be fetched")
	}
	return []string{"-hide_banner", "-loglevel", "error", // an M4A keeps its index at the end, so ffmpeg has to be able to seek back
		"-protocol_whitelist", "cache,pipe", "-read_ahead_limit", "-1", "-i", "cache:pipe:0"}, response.Body, nil
}

// fill copies the decoded song to the file, taking its level as it goes.
func (s *Sound) fill(file *os.File, from io.Reader, changed func()) error {
	const bucket = audioRate / PeakRate * audioFrame
	reader := bufio.NewReaderSize(from, 1<<18)
	block := make([]byte, bucket)
	told := time.Now()
	for {
		n, readErr := io.ReadFull(reader, block)
		n -= n % audioFrame
		if n > 0 {
			if _, err := file.Write(block[:n]); err != nil {
				return err
			}
			sum := 0.0
			for i := 0; i < n; i += audioFrame {
				v := float64(int16(binary.LittleEndian.Uint16(block[i:]))) + float64(int16(binary.LittleEndian.Uint16(block[i+2:])))
				sum += v * v
			}
			level := float32(math.Sqrt(sum/float64(n/audioFrame)) / 65536)
			s.mu.Lock()
			s.peaks = append(s.peaks, level)
			s.loud = max(s.loud, level)
			s.size += int64(n)
			s.mu.Unlock()
		}
		if readErr != nil {
			if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
				return nil
			}
			return readErr
		}
		if time.Since(told) > 100*time.Millisecond {
			told = time.Now()
			changed()
		}
	}
}

// Level is how loud the song is at second at, 0 to 1 against its loudest
// moment; false while that part is not in yet.
func (s *Sound) Level(at float64) (float32, bool) {
	if s == nil {
		return 0, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := int(at * PeakRate)
	if i < 0 || i >= len(s.peaks) || s.loud == 0 {
		return 0, false
	}
	return s.peaks[i] / s.loud, true
}

// Seconds is how much of the song is in.
func (s *Sound) Seconds() float64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return float64(s.size) / (audioRate * audioFrame)
}

// Ended reports whether the song is all in, or has failed, and why.
func (s *Sound) Ended() (bool, error) {
	select {
	case <-s.ended:
		s.mu.Lock()
		defer s.mu.Unlock()
		return true, s.err
	default:
		return false, nil
	}
}

// Has reports whether the part from start on, seconds long, can be heard:
// it is in, or as much of it as the song has.
func (s *Sound) Has(start, seconds float64) bool {
	if s == nil {
		return false
	}
	in := s.Seconds()
	if in >= start+seconds {
		return true
	}
	ended, _ := s.Ended()
	return ended && in > start+.5
}

// Wait waits until the part from start on is in.
func (s *Sound) Wait(ctx context.Context, start, seconds float64) error {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for !s.Has(start, seconds) {
		if ended, err := s.Ended(); ended {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
	return nil
}

// Audio is the song's sound from start, for a card.
func (s *Sound) Audio(start float64) *Audio { return &Audio{Path: s.path, Start: start} }

// Spectrum works out the levels a card's bars follow, for length from
// start; nil when that part is not in.
func (s *Sound) Spectrum(start float64, length time.Duration) func(time.Duration) []float32 {
	if !s.Has(start, length.Seconds()) {
		return nil
	}
	levels, err := s.Audio(start).spectrum(videoFPS, len(moments(length, videoFPS)))
	if err != nil {
		return nil
	}
	return spectrumAt(levels, videoFPS)
}

// Close stops the decoding and removes the song.
func (s *Sound) Close() {
	if s == nil {
		return
	}
	s.cancel()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	_ = os.Remove(s.path)
}

// Player plays one part of a Sound round and round, and says where it is.
type Player struct {
	cancel context.CancelFunc

	mu      sync.Mutex
	at      float64
	seen    time.Time
	stopped bool
}

// Play plays seconds of the sound from start, over and over, at volume
// percent. heard is called once, from another goroutine, when it is first
// heard.
func (s *Sound) Play(start, seconds float64, volume int, heard func()) (*Player, error) {
	ctx, cancel := context.WithCancel(context.Background())
	number := func(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }
	cmd := exec.CommandContext(ctx, "mpv", "--no-config", "--load-scripts=no", "--ytdl=no", "--no-video", "--no-input-terminal", "--input-default-bindings=no",
		"--demuxer=rawaudio", "--demuxer-rawaudio-rate="+strconv.Itoa(audioRate), "--demuxer-rawaudio-channels=2", "--demuxer-rawaudio-format="+audioFormat,
		"--audio-client-name=Ryotunes", "--volume="+strconv.Itoa(volume), "--start="+number(start),
		"--ab-loop-a="+number(start), "--ab-loop-b="+number(start+seconds),
		"--msg-level=all=no,statusline=status", "--term-status-msg=${=time-pos}", s.path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	p := &Player{cancel: cancel}
	go func() {
		lines := bufio.NewScanner(out)
		for lines.Scan() {
			at, err := strconv.ParseFloat(strings.TrimSpace(lines.Text()), 64)
			if err != nil {
				continue
			}
			p.mu.Lock()
			first := p.seen.IsZero()
			p.at, p.seen = at, time.Now()
			p.mu.Unlock()
			if first && heard != nil {
				heard()
			}
		}
		_ = cmd.Wait()
		p.mu.Lock()
		p.stopped = true
		p.mu.Unlock()
	}()
	return p, nil
}

// At is the second of the song heard now; false before it is heard and
// after it stopped.
func (p *Player) At(now time.Time) (float64, bool) {
	if p == nil {
		return 0, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen.IsZero() || p.stopped {
		return 0, false
	}
	return p.at + min(max(now.Sub(p.seen).Seconds(), 0), .3), true
}

// Stop ends the playing.
func (p *Player) Stop() {
	if p != nil {
		p.cancel()
	}
}
