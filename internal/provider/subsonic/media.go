package subsonic

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Audio and covers are handed out as addresses on this computer and fetched
// from the server here. A Subsonic media address carries the session token,
// and track metadata is saved and shared (queue, history, Discord, Listen
// Together), so the server's own addresses never leave this package.
//
// The port and the secret are kept, so covers saved with a track still load
// after a restart.
const (
	portKey   = "subsonic_port"
	secretKey = "subsonic_media_key"
	// coverMax is the largest cover asked for, in pixels a side, and in bytes.
	coverMax   = 600
	coverBytes = 12 << 20
	// coverSlots bounds how many covers are fetched from the server at once,
	// so scrolling a large library does not flood it.
	coverSlots = 4
)

// serverKey tells one server's covers from another's: ids are only unique
// within a server, and covers are cached by address.
// Every row of a list asks for its server's key, so it is worked out once.
var serverKey = memo(func(server string) string {
	sum := sha256.Sum256([]byte(server))
	return hex.EncodeToString(sum[:6])
})

// memo remembers f's answers. shortcut: nothing is dropped, which suits the
// few server addresses one run sees.
func memo[V any](f func(string) V) func(string) V {
	var seen sync.Map
	return func(key string) V {
		if v, ok := seen.Load(key); ok {
			return v.(V)
		}
		v := f(key)
		seen.Store(key, v)
		return v
	}
}

func (p *Provider) serve(moved func(from, to string) error) error {
	secret, ok := p.kv.Get(secretKey)
	if !ok || secret == "" {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return err
		}
		secret = hex.EncodeToString(raw)
		if err := p.kv.Set(secretKey, secret); err != nil {
			return err
		}
	}
	var listener net.Listener
	var err error
	saved, _ := p.kv.Get(portKey)
	if n, convErr := strconv.Atoi(saved); convErr == nil && n > 0 && n < 65536 {
		listener, err = net.Listen("tcp", "127.0.0.1:"+saved)
	}
	if listener == nil || err != nil {
		if listener, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return fmt.Errorf("listen for Subsonic media: %w", err)
		}
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	if saved != "" && saved != port && moved != nil {
		if err := moved("http://127.0.0.1:"+saved+"/"+secret+"/", "http://127.0.0.1:"+port+"/"+secret+"/"); err != nil {
			p.log.Warn("subsonic: saved covers still use the old port", "error", err)
		}
	}
	if err := p.kv.Set(portKey, port); err != nil {
		listener.Close()
		return err
	}
	p.secret = secret
	p.covers = make(chan struct{}, coverSlots)
	p.base = "http://127.0.0.1:" + port + "/" + secret
	p.server = &http.Server{Handler: http.HandlerFunc(p.serveMedia), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := p.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			p.log.Warn("subsonic: media server stopped", "error", err)
		}
	}()
	return nil
}

// defaultStallWait is how long the server may send nothing before it is asked
// whether it is still there.
const defaultStallWait = 10 * time.Second

// stallReader runs the timer only while waiting on the server, so a player that
// has paused, and so stopped taking bytes, is not mistaken for a stall.
type stallReader struct {
	from  io.Reader
	timer *time.Timer
	wait  time.Duration
}

func (s stallReader) Read(p []byte) (int, error) {
	s.timer.Reset(s.wait)
	defer s.timer.Stop()
	return s.from.Read(p)
}

// noteFailure records that the server answered about a song but would not
// send its audio.
func (p *Provider) noteFailure(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failedID, p.failedAt = id, time.Now()
}

// takeFailure reports, once, a recent audio failure of this song.
func (p *Provider) takeFailure(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failedID != id || time.Since(p.failedAt) > time.Minute {
		return false
	}
	p.failedID = ""
	return true
}

// Rebase points a saved cover address at the port in use now.
func (p *Provider) Rebase(address string) string {
	if _, rest, ok := strings.Cut(address, "/"+p.secret+"/"); ok && strings.HasPrefix(address, "http://127.0.0.1:") {
		return p.base + "/" + rest
	}
	return address
}

// PublicCover rewrites a cover address for places other programs can read,
// such as the desktop media controls: it opens that one cover and nothing else.
// An address this computer does not serve a cover at gives "".
func (p *Provider) PublicCover(address string) string {
	path, ok := strings.CutPrefix(p.Rebase(address), p.base+"/")
	if !ok || !strings.HasPrefix(path, "subsonic-cover/") {
		return ""
	}
	return strings.TrimSuffix(p.base, p.secret) + p.sign(path) + "/" + path
}

func (p *Provider) sign(path string) string {
	mac := hmac.New(sha256.New, []byte(p.secret))
	mac.Write([]byte(path))
	return hex.EncodeToString(mac.Sum(nil))
}

// Close stops serving audio and covers.
func (p *Provider) Close() error { return p.server.Close() }

func (p *Provider) streamURL(id string, low bool) string {
	// The format travels with the address: a reconnect part way through, maybe
	// to the other server address, must get bytes of the same file.
	format, limit := p.transcoding(low)
	return p.base + "/stream/" + serverKey(p.currentServer()) + "/" + url.PathEscape(id) +
		"?format=" + format + "&rate=" + strconv.Itoa(limit)
}

func (p *Provider) coverURL(id string) *string {
	server := p.Status().Server
	if id == "" || server == nil {
		return nil
	}
	// The client recognises this path and adds the size it needs.
	address := p.base + "/subsonic-cover/" + serverKey(*server) + "/" + url.PathEscape(id)
	return &address
}

func (p *Provider) serveMedia(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.EscapedPath(), "/"), "/")
	cover := len(parts) == 4 && parts[1] == "subsonic-cover"
	// a download address ends in a fixed word: yt-dlp would otherwise take a
	// file extension from a dot in the id
	stream := (len(parts) == 4 || len(parts) == 5 && (parts[4] == "audio" || strings.HasPrefix(parts[4], "audio."))) && parts[1] == "stream"
	key := p.secret
	if cover && len(parts[0]) != len(key) {
		key = p.sign(strings.Join(parts[1:], "/"))
	}
	if !cover && !stream || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(key)) != 1 {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	last := len(parts) - 1
	if stream {
		last = 3
	}
	id, err := url.PathUnescape(parts[last])
	s, authErr := p.current()
	if err != nil || authErr != nil || parts[2] != serverKey(s.Server) {
		http.NotFound(w, r)
		return
	}
	values := s.values()
	values.Set("id", id)
	method := "stream"
	if cover {
		method = "getCoverArt"
		size, err := strconv.Atoi(r.URL.Query().Get("size"))
		if err != nil || size <= 0 || size > coverMax {
			size = coverMax
		}
		values.Set("size", strconv.Itoa(size))
		select {
		case p.covers <- struct{}{}:
			defer func() { <-p.covers }()
		case <-r.Context().Done():
			return
		}
	}
	if stream && r.URL.Query().Get("original") == "" && p.serveKept(w, r, streamKey(parts[2]+"/"+parts[3], r.URL.RawQuery)) {
		return
	}
	server := p.address(r.Context(), s)
	if stream {
		if r.URL.Query().Get("original") != "" {
			transcode(values, "raw", "0")
		} else {
			transcode(values, r.URL.Query().Get("format"), r.URL.Query().Get("rate"))
		}
	}
	// A connection can go silent without closing, as on leaving a network.
	// Only worth acting on with another address to move to, and only once the
	// server answers nothing: a slow transcode or disk is not a lost network.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stall := time.NewTimer(p.stallWait)
	defer stall.Stop()
	go p.watch(ctx, stall, cancel, server, p.settings().SubsonicAltURL != "")
	req := http.Header{}
	for _, name := range []string{"Range", "If-Range"} {
		if value := r.Header.Get(name); value != "" {
			req.Set(name, value)
		}
	}
	// Playback's failures are remembered; a download reports its own.
	playback := stream && r.URL.Query().Get("original") == ""
	// A server gone silent would leave the player waiting on a track request, so
	// ask whether it is there first. With two addresses, address() has asked.
	var resp *http.Response
	if stream && p.settings().SubsonicAltURL == "" && !p.answers(r.Context(), server, s.values(), aliveWait) {
		err = errors.New("the server does not answer")
	} else {
		resp, err = p.ask(ctx, server, method, values, req)
	}
	stall.Stop()
	if err != nil {
		// With another address to turn to, not reaching this one says nothing
		// about the song.
		if playback && r.Context().Err() == nil && p.settings().SubsonicAltURL == "" {
			p.noteFailure(id)
		}
		p.forgetRoute()
		p.log.Info("subsonic: media request failed", "error", offline(r.Context(), err))
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	// A part nobody asked for must not be taken for the whole song.
	part := resp.StatusCode == http.StatusPartialContent && r.Header.Get("Range") != ""
	if (resp.StatusCode != http.StatusOK && !part) || refused(resp) {
		// A missing song (404) may be skipped; these would fail every song.
		if playback && (resp.StatusCode >= 500 || slices.Contains([]int{http.StatusOK, http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests}, resp.StatusCode)) {
			p.noteFailure(id)
		}
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	// A download over HTTP/1 with no length and no chunks ends wherever the
	// connection does, so a cut one would be kept as whole.
	if stream && !playback && r.Method == http.MethodGet && resp.ProtoMajor == 1 && !resp.Uncompressed && resp.ContentLength < 0 && len(resp.TransferEncoding) == 0 {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if cover && resp.ContentLength > coverBytes {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	body := bufio.NewReader(stallReader{resp.Body, stall, p.stallWait})
	// The player and the downloader both follow a playlist or a page to
	// whatever it names, so only the start of real audio is passed on.
	// The player asks for "bytes=0-", so the start mostly arrives as a part.
	starts := resp.StatusCode == http.StatusOK || strings.HasPrefix(req.Get("Range"), "bytes=0-") ||
		strings.HasPrefix(resp.Header.Get("Content-Range"), "bytes 0-")
	if stream && r.Method == http.MethodGet && starts && notAudio(body) {
		if playback {
			p.noteFailure(id)
		}
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	for _, name := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if value := resp.Header.Get(name); value != "" {
			w.Header().Set(name, value)
		}
	}
	if stream && !playback {
		// Servers name these two in ways the downloader refuses to save.
		switch parts[len(parts)-1] {
		case "audio.aif", "audio.aiff":
			w.Header().Set("Content-Type", "audio/aiff")
		case "audio.wma":
			w.Header().Set("Content-Type", "audio/wma")
		}
	}
	if stream {
		if kind := w.Header().Get("Content-Type"); kind != "" {
			w.Header().Set("Content-Type", audioKind(kind))
		}
	}
	if stream && !playback {
		// The downloader reads anything not called audio or video to see
		// whether it is a page, and follows what it finds there.
		kind := strings.ToLower(w.Header().Get("Content-Type"))
		if !strings.HasPrefix(kind, "audio/") && !strings.HasPrefix(kind, "video/") {
			_, suffix, ok := strings.Cut(parts[len(parts)-1], ".")
			if !ok {
				suffix = "mpeg"
			}
			w.Header().Set("Content-Type", "audio/"+suffix)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	var source io.Reader = body
	if cover {
		source = io.LimitReader(source, coverBytes+1)
	}
	if n, err := io.Copy(w, source); err != nil || cover && n > coverBytes {
		// Break the connection, so a part is never taken for the whole, and
		// choose the address again for the player's next try.
		if r.Context().Err() == nil {
			p.forgetRoute()
		}
		panic(http.ErrAbortHandler)
	}
}

// transcode asks for a song in format, at no more than rate kbit/s.
func transcode(values url.Values, format, rate string) {
	limit, _ := strconv.Atoi(rate)
	if !slices.Contains([]string{"raw", "mp3", "opus", "aac"}, format) {
		format = "raw"
	}
	// Low quality on original files leaves the format to the server.
	if format != "raw" || limit == 0 {
		values.Set("format", format)
	}
	if limit > 0 {
		values.Set("maxBitRate", strconv.Itoa(limit))
	}
}

// refused reports an error document where audio or a picture should be: a
// refusal arrives as a 200.
func refused(resp *http.Response) bool {
	kind := resp.Header.Get("Content-Type")
	return strings.Contains(kind, "json") || strings.Contains(kind, "/xml") || strings.HasPrefix(kind, "text/")
}

// ask sends one media request. It is always a form, which keeps the token out of
// the access logs, whether or not the server lists the formPost extension:
// Airsonic-Advanced does not, and takes one all the same.
func (p *Provider) ask(ctx context.Context, server, method string, values url.Values, header http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/rest/"+method+".view", strings.NewReader(values.Encode()))
	if err != nil {
		return nil, err
	}
	if header != nil {
		req.Header = header.Clone()
	}
	req.Header.Set("User-Agent", p.userAgent)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// not sent: it lets net/http repeat the POST when an idle connection has died
	req.Header["X-Idempotency-Key"] = nil
	return p.media.Do(req)
}

// watch gives up on a request that has gone silent, as on leaving a network,
// but only once the server answers nothing: a slow transcode or disk is not a
// lost network. act is false where giving up would gain nothing.
func (p *Provider) watch(ctx context.Context, stall *time.Timer, cancel context.CancelFunc, server string, act bool) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-stall.C:
		}
		if act && !p.answers(ctx, server, nil, routeWait) {
			cancel()
			return
		}
		stall.Reset(p.stallWait)
	}
}

// audioKind is kind, unless it names a playlist: the player and the downloader
// read those by their type, header or none, and go where they point.
func audioKind(kind string) string {
	if lower := strings.ToLower(kind); strings.Contains(lower, "mpegurl") || strings.Contains(lower, "dash") {
		return "audio/mpeg"
	}
	return kind
}

// notAudio reports a body that starts as a page or a playlist does. No audio
// file starts with "<", "[" or, AMR apart, "#". It waits for no more than the first byte
// that says, so a stream that stalls early is still caught as one.
func notAudio(body *bufio.Reader) bool {
	for n := 1; n <= 512; n++ {
		head, err := body.Peek(n)
		if len(head) < n {
			return n > 1 && err == io.EOF // only blanks, or nothing at all
		}
		if last := head[n-1]; bytes.IndexByte([]byte("\xef\xbb\xbf \t\r\n\f\v"), last) < 0 {
			// UTF-16 and UTF-32 text is decoded and followed too
			if last == 0xff || last == 0xfe || last == 0 {
				h, _ := body.Peek(4)
				return len(h) == 4 && (h[0] == 0xff && h[1] == 0xfe && h[3] == 0 || h[0] == 0xfe && h[1] == 0xff && h[2] == 0 || string(h) == "\x00\x00\xfe\xff")
			}
			if last == '#' {
				h, _ := body.Peek(n + 4)
				return string(h[n-1:]) != "#!AMR"
			}
			return bytes.IndexByte([]byte("<#["), last) >= 0
		}
	}
	return true
}
