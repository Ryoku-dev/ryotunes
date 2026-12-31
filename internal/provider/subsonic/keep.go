package subsonic

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// The player buffers only the start of the song it opens ahead, and opens it
// once. So the next song is held here whole: it plays even if the server is
// lost, and the player finds it whenever it asks, however the queue changed.
const (
	// keptSongs is the one playing from here, the one after it, and one that a
	// queue edit has just replaced.
	keptSongs = 3
	// keptMax stops an endless or huge file from filling the disk.
	keptMax = 1 << 30
	// keptReach is how far past what has arrived a seek still waits for it.
	// Further than that, the server answers sooner.
	keptReach = 1 << 20
	// keptRetry spaces the tries at a song that could not be fetched.
	keptRetry = 5 * time.Second
)

// kept is one song being fetched or already held. The file has no name on disk,
// so nothing is left behind however the daemon ends.
type kept struct {
	key    string
	cancel context.CancelFunc
	read   bool // the player has asked for it; guarded by Provider.keptMu

	mu      sync.Mutex
	changed *sync.Cond
	file    *os.File
	kind    string
	total   int64 // -1 while unknown
	size    int64 // written so far
	done    bool
	failed  bool
}

func (k *kept) update(change func()) {
	k.mu.Lock()
	change()
	k.changed.Broadcast()
	k.mu.Unlock()
}

// streamKey names a song and its format, from a stream address under p.base.
func streamKey(path, rawQuery string) string { return path + "?" + rawQuery }

// Fetch holds the whole of stream, without waiting for it. An address that is
// not one of this provider's songs is ignored.
func (p *Provider) Fetch(stream model.Stream) {
	rest, ok := strings.CutPrefix(stream.URL, p.base+"/stream/")
	if !ok {
		return
	}
	path, query, _ := strings.Cut(rest, "?")
	server, escaped, ok := strings.Cut(path, "/")
	if !ok {
		return
	}
	id, err := url.PathUnescape(escaped)
	s, authErr := p.current()
	if err != nil || authErr != nil || server != serverKey(s.Server) {
		return
	}
	values, err := url.ParseQuery(query)
	if err != nil {
		return
	}
	key := streamKey(rest[:len(path)], query)

	p.keptMu.Lock()
	defer p.keptMu.Unlock()
	for _, k := range p.kept {
		if k.key == key {
			return
		}
	}
	if key == p.lapsed && time.Since(p.lapsedAt) < keptRetry {
		return
	}
	file, err := os.CreateTemp(p.cacheDir, "ryotunes-subsonic-*")
	if err != nil {
		p.log.Warn("subsonic: the next song cannot be held", "error", err)
		return
	}
	_ = os.Remove(file.Name())
	ctx, cancel := context.WithCancel(context.Background())
	k := &kept{key: key, cancel: cancel, file: file, total: -1}
	k.changed = sync.NewCond(&k.mu)
	for len(p.kept) >= keptSongs {
		// one the player never asked for goes before the one it is playing
		i := max(slices.IndexFunc(p.kept, func(k *kept) bool { return !k.read }), 0)
		p.kept[i].cancel()
		p.kept = slices.Delete(p.kept, i, i+1) // an open reader keeps the file until it is done
	}
	p.kept = append(p.kept, k)
	go p.fill(ctx, k, s, id, values.Get("format"), values.Get("rate"))
}

func (p *Provider) fill(ctx context.Context, k *kept, s session, id, format, rate string) {
	defer k.cancel()
	err := p.download(ctx, k, s, id, format, rate)
	if err != nil {
		p.log.Info("subsonic: the next song was not fetched ahead", "error", err)
		p.drop(k)
	}
	k.update(func() { k.done, k.failed = err == nil, err != nil })
}

func (p *Provider) download(ctx context.Context, k *kept, s session, id, format, rate string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	server := p.address(ctx, s)
	values := s.values()
	values.Set("id", id)
	transcode(values, format, rate)
	stall := time.NewTimer(p.stallWait)
	defer stall.Stop()
	go p.watch(ctx, stall, cancel, server, true)
	resp, err := p.ask(ctx, http.MethodGet, server, "stream", values, nil)
	stall.Stop()
	if err != nil {
		p.forgetRoute()
		return offline(context.Background(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || refused(resp) || resp.ContentLength > keptMax {
		return errors.New("the server did not send the song")
	}
	// with no length and no chunks, a cut reply looks like a whole one
	if resp.ProtoMajor == 1 && !resp.Uncompressed && resp.ContentLength < 0 && len(resp.TransferEncoding) == 0 {
		return errors.New("the server did not say how long the song is")
	}
	source := bufio.NewReader(stallReader{resp.Body, stall, p.stallWait})
	if notAudio(source) {
		return errors.New("the server did not send a song")
	}
	k.update(func() { k.kind, k.total = audioKind(resp.Header.Get("Content-Type")), resp.ContentLength })
	buf := make([]byte, 64<<10)
	for {
		n, err := source.Read(buf)
		if n > 0 {
			if _, werr := k.file.Write(buf[:n]); werr != nil {
				return werr
			}
			k.update(func() { k.size += int64(n) })
			if k.size > keptMax {
				return errors.New("the song is too large to hold")
			}
		}
		if err == io.EOF {
			if resp.ContentLength >= 0 && k.size != resp.ContentLength {
				return io.ErrUnexpectedEOF
			}
			k.update(func() { k.total = k.size })
			return nil
		}
		if err != nil {
			p.forgetRoute()
			return offline(context.Background(), err)
		}
	}
}

func (p *Provider) drop(gone *kept) {
	p.keptMu.Lock()
	defer p.keptMu.Unlock()
	for i, k := range p.kept {
		if k == gone {
			p.lapsed, p.lapsedAt = gone.key, time.Now()
			p.kept = append(p.kept[:i:i], p.kept[i+1:]...)
			return
		}
	}
}

// serveKept answers from a held song, following it while it is still being
// fetched. It reports false when the request has to go to the server.
func (p *Provider) serveKept(w http.ResponseWriter, r *http.Request, key string) bool {
	p.keptMu.Lock()
	var k *kept
	for _, held := range p.kept {
		if held.key == key {
			k = held
			k.read = true
		}
	}
	p.keptMu.Unlock()
	if k == nil {
		return false
	}
	stop := context.AfterFunc(r.Context(), func() { k.update(func() {}) })
	defer stop()
	k.mu.Lock()
	for k.kind == "" && !k.done && !k.failed && r.Context().Err() == nil {
		k.changed.Wait()
	}
	kind, total, size, done, failed := k.kind, k.total, k.size, k.done, k.failed
	k.mu.Unlock()
	if failed || r.Context().Err() != nil {
		return false
	}
	w.Header().Set("Content-Type", kind)
	if done {
		http.ServeContent(w, r, "", time.Time{}, io.NewSectionReader(k.file, 0, total))
		return true
	}
	// Still arriving: the whole of it, or from one point to the end.
	var from int64
	if asked := r.Header.Get("Range"); asked != "" {
		at, ok := strings.CutPrefix(asked, "bytes=")
		at, open := strings.CutSuffix(at, "-")
		n, err := strconv.ParseInt(at, 10, 64)
		// from the start is possible whether or not the length is known
		if !ok || !open || err != nil || n < 0 || n > 0 && (n >= total || n > size+keptReach) {
			return false
		}
		from = n
	}
	if total >= 0 {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.FormatInt(total-from, 10))
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Range", "bytes "+strconv.FormatInt(from, 10)+"-"+strconv.FormatInt(total-1, 10)+"/"+strconv.FormatInt(total, 10))
			w.WriteHeader(http.StatusPartialContent)
		}
	}
	if r.Method == http.MethodHead {
		return true
	}
	buf := make([]byte, 64<<10)
	for {
		k.mu.Lock()
		for k.size <= from && !k.done && !k.failed && r.Context().Err() == nil {
			k.changed.Wait()
		}
		size, done := k.size, k.done
		k.mu.Unlock()
		if size <= from {
			if done {
				return true
			}
			// a part must never pass for the whole song
			panic(http.ErrAbortHandler)
		}
		n, err := k.file.ReadAt(buf[:min(int64(len(buf)), size-from)], from)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return true
			}
			from += int64(n)
			// what has arrived goes out now, not when a buffer fills
			_ = http.NewResponseController(w).Flush()
		}
		if err != nil {
			panic(http.ErrAbortHandler)
		}
	}
}

// Forget drops every held song, as on stopping or changing account.
func (p *Provider) Forget() {
	p.keptMu.Lock()
	defer p.keptMu.Unlock()
	for _, k := range p.kept {
		k.cancel()
	}
	p.kept = nil
}
