package spotify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/devgianlu/go-librespot/ap"
	collectionpb "github.com/devgianlu/go-librespot/proto/spotify/collection/v2"
	extmetadatapb "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	audiofilespb "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata/audiofiles"
	metadatapb "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	playlist4pb "github.com/devgianlu/go-librespot/proto/spotify/playlist4"
	"github.com/devgianlu/go-librespot/session"
	"github.com/devgianlu/go-librespot/spclient"
	"github.com/ryoku-dev/ryotunes/internal/bus"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
	providerapi "github.com/ryoku-dev/ryotunes/internal/provider"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// A dial or CDN failure must stay a net.Error through the provider mapping,
// so the queue holds the queue instead of skipping every Spotify row.
func TestMapProviderErrorKeepsTheNetworkCause(t *testing.T) {
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ENETUNREACH}
	wrapped := mapProviderError(&url.Error{Op: "Get", URL: "https://cdn.spotify.example", Err: dial})
	var netErr net.Error
	if !errors.As(wrapped, &netErr) {
		t.Fatalf("mapped error lost the network cause: %v", wrapped)
	}
	if !errors.Is(wrapped, providerapi.ErrUnavailable) {
		t.Fatalf("mapped error is not unavailable: %v", wrapped)
	}
	closed := mapProviderError(fmt.Errorf("audio key: %w", ap.ErrAccesspointClosed))
	if !errors.Is(closed, providerapi.ErrOffline) {
		t.Fatalf("a closed accesspoint is not offline: %v", closed)
	}
}

// A Free account keeps its session for browsing; only playback needs Premium.
func TestFreeAccountKeepsBrowsingSession(t *testing.T) {
	provider := newTestProvider(t, Options{DataDir: t.TempDir()})
	provider.installSession(new(session.Session), accountProfile{DisplayName: "Free listener", Product: "free"})
	sess, err := provider.session(context.Background())
	if err != nil || sess == nil {
		t.Fatalf("a Free account cannot browse: %v", err)
	}
	status := provider.Status()
	if !status.SignedIn || status.Premium == nil || *status.Premium {
		t.Fatalf("status = %#v, want signed in without Premium", status)
	}
	if status.Name == nil || *status.Name != "Free listener" {
		t.Fatalf("name = %#v, want the account name", status.Name)
	}
}

// A profile re-check can learn the account is Free after the session was
// installed; Resolve must refuse before any audio key request.
func TestResolveRefusesFreeAfterProfileRecheck(t *testing.T) {
	client, _ := profileServer(t, func(response http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(response, `{"display_name":"Fixture","product":"free"}`)
	})
	provider := newTestProvider(t, Options{DataDir: t.TempDir(), HTTPClient: client})
	sess := new(session.Session)
	provider.installSession(sess, accountProfile{DisplayName: "Fixture", recheckAt: time.Now()})
	if provider.recheckProfile(context.Background(), sess, fixtureToken) {
		t.Fatal("the re-check still reports Premium for a Free account")
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Resolve touched a Free session instead of refusing: %v", r)
		}
	}()
	_, err := provider.Resolve(context.Background(), model.Track{VideoID: "spotify:track:2FY7b99s15jUprqC0M5NCT"}, model.QualityAuto)
	if !errors.Is(err, providerapi.ErrNotPremium) {
		t.Fatalf("Resolve for a Free account = %v, want ErrNotPremium", err)
	}
}

func TestTrackIDConversions(t *testing.T) {
	const bare = "2FY7b99s15jUprqC0M5NCT"
	for _, input := range []string{bare, "spotify:track:" + bare} {
		id, got, err := trackID(input)
		if err != nil {
			t.Fatalf("trackID(%q): %v", input, err)
		}
		if got != bare || id.Base62() != bare {
			t.Fatalf("trackID(%q) = %q, %q", input, got, id.Base62())
		}
	}
	if _, _, err := trackID("spotify:album:" + bare); err == nil {
		t.Fatal("accepted an album as a track")
	}
}

func TestChooseVorbisByQuality(t *testing.T) {
	files := []*audiofilespb.ExtendedAudioFile{
		{File: &metadatapb.AudioFile{Format: new(metadatapb.AudioFile_OGG_VORBIS_96), FileId: []byte{96}}},
		{File: &metadatapb.AudioFile{Format: new(metadatapb.AudioFile_OGG_VORBIS_160), FileId: []byte{160}}},
		{File: &metadatapb.AudioFile{Format: new(metadatapb.AudioFile_OGG_VORBIS_320), FileId: []byte{32}}},
	}
	for _, test := range []struct {
		quality model.Quality
		want    int
	}{{model.QualityLow, 96}, {model.QualityAuto, 160}, {model.QualityHigh, 320}} {
		_, bitrate := chooseVorbis(files, test.quality)
		if bitrate != test.want {
			t.Errorf("chooseVorbis(%s) bitrate = %d, want %d", test.quality, bitrate, test.want)
		}
	}
}

func TestOggReaderSkipsSpotifyHeader(t *testing.T) {
	header := bytes.Repeat([]byte{0xff}, int(spotifyOggHeaderOffset))
	payload := []byte("OggS payload")
	reader := newOggReader(bytes.NewReader(append(header, payload...)), int64(len(payload)))
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("got %q, want %q", got, payload)
	}
}

func TestServeSeekableRange(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "http://loopback/track.ogg", nil)
	request.Header.Set("Range", "bytes=3-6")
	response := httptest.NewRecorder()
	body := []byte("0123456789")
	serveSeekable(response, request, "track.ogg", bytes.NewReader(body), int64(len(body)))
	if response.Code != http.StatusPartialContent {
		t.Fatalf("status = %d", response.Code)
	}
	if got := response.Body.String(); got != "3456" {
		t.Fatalf("body = %q", got)
	}
	if got := response.Header().Get("Content-Range"); got != "bytes 3-6/10" {
		t.Fatalf("Content-Range = %q", got)
	}
}

type countedCloser struct{ calls atomic.Int32 }

func (c *countedCloser) Close() error { c.calls.Add(1); return nil }

func testActiveStream(token string, closer io.Closer) *activeStream {
	payload := []byte("payload-" + token)
	raw := append(bytes.Repeat([]byte{0}, int(spotifyOggHeaderOffset)), payload...)
	return &activeStream{token: token, track: "track", reader: bytes.NewReader(raw), size: int64(len(payload)), closer: closer}
}

func TestConcurrentInstallsCloseEveryReplacedStreamOnce(t *testing.T) {
	p := &Spotify{}
	const count = 8
	closers := make([]*countedCloser, count)
	streams := make([]*activeStream, count)
	var wg sync.WaitGroup
	for i := range count {
		closers[i] = &countedCloser{}
		streams[i] = testActiveStream(fmt.Sprintf("t%d", i), closers[i])
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.installStream(streams[i])
		}()
	}
	wg.Wait()
	survivors := map[string]bool{p.stream.token: true, p.prev.token: true}
	for i, closer := range closers {
		want := int32(1)
		if survivors[streams[i].token] {
			want = 0
		}
		if got := closer.calls.Load(); got != want {
			t.Errorf("stream %d closed %d times, want %d", i, got, want)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(p.serveStream))
	defer server.Close()
	for _, active := range []*activeStream{p.stream, p.prev} {
		response, err := server.Client().Get(server.URL + "/stream/" + active.token + "/track.ogg")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode != http.StatusOK || string(body) != "payload-"+active.token {
			t.Fatalf("token %s: status %d body %q", active.token, response.StatusCode, body)
		}
	}
	response, err := server.Client().Get(server.URL + "/stream/missing/track.ogg")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown token status = %d", response.StatusCode)
	}
}

func TestFailedResolveKeepsThePlayingStream(t *testing.T) {
	p := &Spotify{}
	closer := &countedCloser{}
	p.installStream(testActiveStream("playing", closer))
	server := httptest.NewServer(http.HandlerFunc(p.serveStream))
	defer server.Close()
	_, err := p.Resolve(context.Background(), model.Track{VideoID: "spotify:track:2FY7b99s15jUprqC0M5NCT"}, model.QualityAuto)
	if !errors.Is(err, providerapi.ErrSignInRequired) {
		t.Fatalf("Resolve error = %v, want sign-in required", err)
	}
	if closer.calls.Load() != 0 {
		t.Fatal("failed resolve closed the playing stream")
	}
	response, err := server.Client().Get(server.URL + "/stream/playing/track.ogg")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("playing token status = %d, want 200", response.StatusCode)
	}
}

func TestCloseActiveStreamClosesBothSlots(t *testing.T) {
	p := &Spotify{}
	first, second := &countedCloser{}, &countedCloser{}
	p.installStream(testActiveStream("first", first))
	p.installStream(testActiveStream("second", second))
	p.closeActiveStream()
	if first.calls.Load() != 1 || second.calls.Load() != 1 || p.stream != nil || p.prev != nil {
		t.Fatalf("first=%d second=%d stream=%v prev=%v", first.calls.Load(), second.calls.Load(), p.stream, p.prev)
	}
}

func TestRepeatedSignInReemitsPendingURL(t *testing.T) {
	const authURL = "https://accounts.spotify.com/authorize?state=stable"
	events := make(chan model.SpotifyAuthEvent, 2)
	client := &Spotify{
		events: bus.SinkFunc(func(event string, data any) {
			if event == protocol.EventSpotifyAuth {
				events <- data.(model.SpotifyAuthEvent)
			}
		}),
		signing: true,
		authURL: authURL,
	}
	for range 2 {
		started, err := client.SignIn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !started {
			t.Fatal("pending flow was not reported as started")
		}
	}
	for range 2 {
		event := <-events
		if event.State != "url" || event.URL == nil || *event.URL != authURL {
			t.Fatalf("event = %#v", event)
		}
	}
}

// fakeSpotify answers the spclient collection, metadata and rootlist calls
// and the Web API library calls a library read makes, and counts them.
type fakeSpotify struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	calls  map[string]int
	// busy, when set, answers every request for a key with that status and
	// Retry-After until it returns 0.
	busy func(key string, call int) (int, string)
	// pause holds the first collection page so parallel callers pile up.
	pause time.Duration
}

func newFakeSpotify(t *testing.T) *fakeSpotify {
	f := &fakeSpotify{t: t, calls: map[string]int{}}
	f.server = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeSpotify) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[key]
}

func (f *fakeSpotify) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	key := r.URL.Path
	set, token := "", ""
	if key == collectionPaging {
		if got := r.Header.Get("Content-Type"); got != collectionType {
			f.t.Errorf("paging Content-Type = %q", got)
		}
		for b := body; len(b) > 0; {
			num, typ, n := protowire.ConsumeTag(b)
			b = b[n:]
			if typ != protowire.BytesType {
				b = b[protowire.ConsumeFieldValue(num, typ, b):]
				continue
			}
			v, n := protowire.ConsumeBytes(b)
			b = b[n:]
			switch num {
			case 2:
				set = string(v)
			case 3:
				token = string(v)
			}
		}
		key += "?" + set + "&" + token
	}
	f.mu.Lock()
	f.calls[key]++
	call := f.calls[key]
	busy := f.busy
	f.mu.Unlock()
	if busy != nil {
		if status, after := busy(key, call); status != 0 {
			if after != "" {
				w.Header().Set("Retry-After", after)
			}
			w.WriteHeader(status)
			return
		}
	}
	item := func(uri string, added int64, removed bool) []byte {
		raw, _ := proto.Marshal(&collectionpb.CollectionItem{Uri: uri, AddedAt: added, IsRemoved: removed})
		return protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), raw)
	}
	switch {
	case key == collectionPaging+"?collection&":
		time.Sleep(f.pause)
		page := append(item("spotify:track:a", 100, false), item("spotify:album:x", 50, false)...)
		page = append(page, item("spotify:track:gone", 400, true)...)
		w.Write(protowire.AppendString(protowire.AppendTag(page, 2, protowire.BytesType), "p2"))
	case key == collectionPaging+"?collection&p2":
		w.Write(item("spotify:track:b", 300, false))
	case key == collectionPaging+"?artist&":
		w.Write(item("spotify:artist:z", 10, false))
	case key == "/extended-metadata/v0/extended-metadata":
		var req extmetadatapb.BatchedEntityRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			f.t.Errorf("metadata request: %v", err)
		}
		var resp extmetadatapb.BatchedExtensionResponse
		for _, entity := range req.GetEntityRequest() {
			uri := entity.GetEntityUri()
			kind := entity.GetQuery()[0].GetExtensionKind()
			var msg proto.Message
			switch kind {
			case extmetadatapb.ExtensionKind_TRACK_V4:
				msg = &metadatapb.Track{Name: proto.String("Track " + uri)}
			case extmetadatapb.ExtensionKind_ALBUM_V4:
				msg = &metadatapb.Album{Name: proto.String("Album " + uri), Artist: []*metadatapb.Artist{{Name: proto.String("Someone")}}}
			default:
				msg = &metadatapb.Artist{Name: proto.String("Artist " + uri)}
			}
			data, _ := anypb.New(msg)
			resp.ExtendedMetadata = append(resp.ExtendedMetadata, &extmetadatapb.EntityExtensionDataArray{ExtensionKind: kind, ExtensionData: []*extmetadatapb.EntityExtensionData{{EntityUri: uri, Header: &extmetadatapb.EntityExtensionDataHeader{StatusCode: 200}, ExtensionData: data}}})
		}
		raw, _ := proto.Marshal(&resp)
		w.Write(raw)
	case key == "/collection/v2/contains":
		var req collectionpb.ContainsRequest
		if err := proto.Unmarshal(body, &req); err != nil {
			f.t.Errorf("contains request: %v", err)
		}
		resp := &collectionpb.ContainsResponse{}
		for _, item := range req.GetItems() {
			resp.Found = append(resp.Found, req.GetSet() == artistSet && item.GetUri() == "spotify:artist:z")
		}
		raw, _ := proto.Marshal(resp)
		w.Write(raw)
	case strings.HasSuffix(key, "/rootlist"):
		raw, _ := proto.Marshal(&playlist4pb.SelectedListContent{Contents: &playlist4pb.ListItems{Pos: proto.Int32(0), Truncated: proto.Bool(false), Items: []*playlist4pb.Item{{Uri: proto.String("spotify:playlist:p")}}}})
		w.Write(raw)
	case key == "/v1/me/tracks":
		io.WriteString(w, `{"items":[{"track":{"id":"w","name":"Web track"}}]}`)
	case key == "/v1/me/albums":
		io.WriteString(w, `{"items":[{"album":{"id":"wa","name":"Web album"}}]}`)
	case key == "/v1/me/following":
		io.WriteString(w, `{"artists":{"items":[{"id":"wz","name":"Web artist"}]}}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeSpotify) provider(t *testing.T, path string) (*Spotify, *spclient.Spclient) {
	log := slog.New(slog.DiscardHandler)
	host := strings.TrimPrefix(f.server.URL, "https://")
	sp, err := spclient.NewSpclient(t.Context(), &librespotLogger{log: log}, f.server.Client(),
		func(context.Context) string { return host },
		func(context.Context, bool) (string, error) { return "token", nil }, "device", "")
	if err != nil {
		t.Fatal(err)
	}
	return &Spotify{log: log, http: f.server.Client(), webAPI: f.server.URL, libraryPath: path}, sp
}

func trackIDs(tracks []model.Track) []string {
	var ids []string
	for _, track := range tracks {
		ids = append(ids, track.VideoID)
	}
	return ids
}

// The collection page format, written out by hand: two items (the second
// removed), the next page token and a field the reader does not know.
func TestDecodeCollectionPage(t *testing.T) {
	page := "\x0a\x13" + "\x0a\x0fspotify:track:a\x10\x05" +
		"\x0a\x13" + "\x0a\x0fspotify:track:r\x18\x01" +
		"\x12\x04next" + "\x38\x01"
	items, next, err := decodeCollectionPage([]byte(page))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0] != (savedItem{uri: "spotify:track:a", addedAt: 5}) || next != "next" {
		t.Fatalf("items %+v next %q", items, next)
	}
}

func TestLibraryReadsTheCollectionThroughSpclient(t *testing.T) {
	fake := newFakeSpotify(t)
	path := filepath.Join(t.TempDir(), "library.json")
	p, sp := fake.provider(t, path)
	entry, err := p.cachedLibrary(t.Context(), sp, "user")
	if err != nil {
		t.Fatal(err)
	}
	lib := entry.Library
	if got := trackIDs(lib.Liked); !entry.Liked || !slices.Equal(got, []string{"spotify:track:b", "spotify:track:a"}) {
		t.Fatalf("liked = %v (%v), want newest first without the removed one", got, entry.Liked)
	}
	if len(lib.Albums) != 1 || lib.Albums[0].ID != "spotify:album:x" || lib.Albums[0].Subtitle == nil || *lib.Albums[0].Subtitle != "Someone" {
		t.Fatalf("albums = %+v", lib.Albums)
	}
	if len(lib.Artists) != 1 || lib.Artists[0].ID != "spotify:artist:z" || len(lib.Playlists) != 1 {
		t.Fatalf("artists = %+v playlists = %+v", lib.Artists, lib.Playlists)
	}
	for _, web := range []string{"/v1/me/tracks", "/v1/me/albums", "/v1/me/following"} {
		if n := fake.count(web); n != 0 {
			t.Fatalf("%s asked %d times, want only spclient", web, n)
		}
	}
	if saved := readLibraryFile(path); saved == nil || saved.User != "user" || len(saved.Library.Liked) != 2 {
		t.Fatalf("saved library = %+v", saved)
	}
}

func TestLibraryCallsShareOneRead(t *testing.T) {
	fake := newFakeSpotify(t)
	fake.pause = 100 * time.Millisecond
	p, sp := fake.provider(t, filepath.Join(t.TempDir(), "library.json"))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := p.cachedLibrary(t.Context(), sp, "user"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err := p.cachedLibrary(t.Context(), sp, "user"); err != nil {
		t.Fatal(err)
	}
	if n := fake.count(collectionPaging + "?collection&"); n != 1 {
		t.Fatalf("collection read %d times for 9 calls, want 1", n)
	}
}

// waitForLibraryWalk waits until a library walk is in flight.
func waitForLibraryWalk(t *testing.T, p *Spotify) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		p.libMu.Lock()
		started := p.libWalk != nil
		p.libMu.Unlock()
		if started {
			return
		}
	}
	t.Fatal("library walk never started")
}

// A walk still running when the account switches must not answer for the new
// account: its likes are the old account's.
func TestLibraryWalkIsNotSharedAcrossAccounts(t *testing.T) {
	fake := newFakeSpotify(t)
	fake.pause = 100 * time.Millisecond
	p, sp := fake.provider(t, filepath.Join(t.TempDir(), "library.json"))
	aliceDone := make(chan struct{})
	go func() {
		defer close(aliceDone)
		p.cachedLibrary(t.Context(), sp, "alice")
	}()
	waitForLibraryWalk(t, p)
	p.forgetLibrary(true) // sign-out bumps the generation
	entry, err := p.cachedLibrary(t.Context(), sp, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if entry.User != "bob" {
		t.Fatalf("library user = %q, want bob's own read, not alice's walk", entry.User)
	}
	<-aliceDone
}

// An edit during a walk (an unlike) bumps the generation; the next caller
// must read again instead of joining the pre-edit walk and restoring it.
func TestLibraryWalkIsNotSharedAfterAnEdit(t *testing.T) {
	fake := newFakeSpotify(t)
	fake.pause = 100 * time.Millisecond
	p, sp := fake.provider(t, filepath.Join(t.TempDir(), "library.json"))
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		p.cachedLibrary(t.Context(), sp, "user")
	}()
	waitForLibraryWalk(t, p)
	p.forgetLibrary(false)
	if _, err := p.cachedLibrary(t.Context(), sp, "user"); err != nil {
		t.Fatal(err)
	}
	<-firstDone
	if n := fake.count(collectionPaging + "?collection&"); n != 2 {
		t.Fatalf("collection read %d times, want a fresh read after the edit", n)
	}
}

func TestLibraryWaitsOutRetryAfter(t *testing.T) {
	fake := newFakeSpotify(t)
	fake.busy = func(key string, call int) (int, string) {
		switch {
		case key == collectionPaging+"?collection&" && call == 1:
			return http.StatusTooManyRequests, "1"
		case key == collectionPaging+"?artist&":
			return http.StatusForbidden, ""
		case key == "/v1/me/following" && call == 1:
			return http.StatusTooManyRequests, "1"
		}
		return 0, ""
	}
	p, sp := fake.provider(t, filepath.Join(t.TempDir(), "library.json"))
	start := time.Now()
	entry, err := p.cachedLibrary(t.Context(), sp, "user")
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 2*time.Second {
		t.Fatalf("returned after %s, before the two Retry-After waits", time.Since(start))
	}
	if len(entry.Library.Liked) != 2 || fake.count("/v1/me/tracks") != 0 {
		t.Fatalf("liked = %v, web reads %d", trackIDs(entry.Library.Liked), fake.count("/v1/me/tracks"))
	}
	if len(entry.Library.Artists) != 1 || entry.Library.Artists[0].ID != "spotify:artist:wz" || fake.count("/v1/me/following") != 2 {
		t.Fatalf("artists = %+v after %d Web API reads", entry.Library.Artists, fake.count("/v1/me/following"))
	}
}

func TestLibrarySurvivesABusySpotifyAndRestarts(t *testing.T) {
	fake := newFakeSpotify(t)
	path := filepath.Join(t.TempDir(), "library.json")
	first, sp := fake.provider(t, path)
	if _, err := first.cachedLibrary(t.Context(), sp, "user"); err != nil {
		t.Fatal(err)
	}
	fake.busy = func(string, int) (int, string) { return http.StatusTooManyRequests, "3600" }
	before := fake.count(collectionPaging + "?collection&")

	restarted, sp := fake.provider(t, path)
	entry, err := restarted.cachedLibrary(t.Context(), sp, "user")
	if err != nil || len(entry.Library.Liked) != 2 || fake.count(collectionPaging+"?collection&") != before {
		t.Fatalf("after a restart: liked %v, err %v, collection reads %d", trackIDs(entry.Library.Liked), err, fake.count(collectionPaging+"?collection&")-before)
	}

	restarted.forgetLibrary(false)
	start := time.Now()
	entry, err = restarted.cachedLibrary(t.Context(), sp, "user")
	if err != nil || !entry.Liked || len(entry.Library.Liked) != 2 || len(entry.Library.Playlists) != 1 {
		t.Fatalf("busy Spotify: liked %v, playlists %d, err %v", trackIDs(entry.Library.Liked), len(entry.Library.Playlists), err)
	}
	if time.Since(start) > busyWaitMax {
		t.Fatalf("waited %s for an hour-long Retry-After", time.Since(start))
	}

	restarted.forgetLibrary(true)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sign-out left the library on disk: %v", err)
	}
	if _, err := restarted.cachedLibrary(t.Context(), sp, "user"); !errors.Is(err, providerapi.ErrUnavailable) || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("no library and a busy Spotify: err = %v", err)
	}
}

func TestLikedSongsFailingKeepsThePlaylists(t *testing.T) {
	fake := newFakeSpotify(t)
	fake.busy = func(key string, _ int) (int, string) {
		if key == collectionPaging+"?collection&" || key == "/v1/me/tracks" {
			return http.StatusTooManyRequests, "3600"
		}
		return 0, ""
	}
	p, sp := fake.provider(t, filepath.Join(t.TempDir(), "library.json"))
	entry, err := p.cachedLibrary(t.Context(), sp, "user")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Liked || entry.likedErr == nil || len(entry.Library.Playlists) != 1 || len(entry.Library.Albums) != 1 {
		t.Fatalf("entry = %+v", entry)
	}
}

func TestArtistSubscribedReadsTheArtistSet(t *testing.T) {
	fake := newFakeSpotify(t)
	_, sp := fake.provider(t, filepath.Join(t.TempDir(), "library.json"))
	if !artistSubscribed(t.Context(), sp, "user", "spotify:artist:z") {
		t.Fatal("a followed artist was reported as not followed")
	}
	if artistSubscribed(t.Context(), sp, "user", "spotify:artist:other") {
		t.Fatal("an artist outside the set was reported as followed")
	}
}

// fakeStation answers one spclient station request and records where it went.
type fakeStation struct {
	path  string
	query url.Values
	body  string
}

func (f *fakeStation) Request(_ context.Context, _ string, path string, query url.Values, _ http.Header, _ []byte) (*http.Response, error) {
	f.path, f.query = path, query
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

func TestRadioStationSeeds(t *testing.T) {
	for _, test := range []struct {
		kind, id  string
		wantPath  string
		wantLabel string
		wantErr   bool
	}{
		{kind: "artist", id: "spotify:artist:0TnOYISbd1XYRBk9myaseg", wantPath: "/inspiredby-mix/v2/seed_to_playlist/spotify:artist:0TnOYISbd1XYRBk9myaseg", wantLabel: "Artist Radio"},
		{kind: "track", id: "spotify:track:0TnOYISbd1XYRBk9myaseg", wantPath: "/radio-apollo/v3/stations/spotify:track:0TnOYISbd1XYRBk9myaseg", wantLabel: "Track Radio"},
		{kind: "song", id: "0TnOYISbd1XYRBk9myaseg", wantPath: "/radio-apollo/v3/stations/spotify:track:0TnOYISbd1XYRBk9myaseg", wantLabel: "Track Radio"},
		{kind: "album", id: "spotify:album:0TnOYISbd1XYRBk9myaseg", wantErr: true},
	} {
		fake := &fakeStation{body: `{"mediaItems":[{"uri":"spotify:show:x"},{"uri":"spotify:playlist:station"}]}`}
		uri, label, err := radioStation(t.Context(), fake, test.kind, test.id)
		if test.wantErr {
			if err == nil {
				t.Fatalf("%s seed was accepted", test.kind)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s seed: %v", test.kind, err)
		}
		if fake.path != test.wantPath || uri != "spotify:playlist:station" || label != test.wantLabel {
			t.Fatalf("%s seed: path %q uri %q label %q", test.kind, fake.path, uri, label)
		}
		if test.kind == "artist" && fake.query.Get("response-format") != "json" {
			t.Fatalf("artist seed query = %v, want response-format=json", fake.query)
		}
	}
}

// go-librespot refuses search contexts, which left Spotify search without songs.
func TestSongSearchAsksForTheSearchContext(t *testing.T) {
	sp := &fakeStation{body: `{"pages":[{"tracks":[{"uri":"spotify:track:a"},{"uri":"spotify:episode:e"},{"uri":"spotify:track:b"}]}]}`}
	uris, err := searchTrackURIs(context.Background(), sp, "one & two")
	if err != nil || !slices.Equal(uris, []string{"spotify:track:a", "spotify:track:b"}) {
		t.Fatalf("songs %v, %v", uris, err)
	}
	if want := "/context-resolve/v1/spotify:search:one+%26+two"; sp.path != want {
		t.Fatalf("asked %q, want %q", sp.path, want)
	}
}
