package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/devgianlu/go-librespot/session"
	"github.com/ryoku-dev/ryotunes/internal/version"
)

// A variable so tests can point the query at a local Pathfinder.
var pathfinderEndpoint = "https://api-partner.spotify.com/pathfinder/v2/query"

// A variable so tests can point the fetch at a local registry.
var hashRegistryURL = "https://billowing-resonance-da83.johnwatson.workers.dev/hashes"

var defaultPathfinderHashes = map[string]string{
	"getAlbum":                  "0b6ce3511e1b02e4a40fa95440f992acbe85080eb308af9194322d708fc1914f",
	"queryArtistOverview":       "eafb1620d783ece118e72fbfede2b0064483e029d3c1aafafa1c2de0e25a89e7",
	"queryArtistDiscographyAll": "5e07d323febb57b4a56a42abbf781490e58764aa45feb6e3dc0591564fc56599",
	"getTrack":                  "e7b1bf4e95cb3d733d48b442f93006e9712fd504e8b88d7a82e6e3bac9306a6b",
	"browseAll":                 "dbd8b55e09a58afc52eab438bc228ba28fd72ac2f2148c6c26354980e4579001",
	"searchDesktop":             "eef7cc54888d91bdd6802623477873caa3948ae173a0c34fd86827b267e94c03",
	"searchAlbums":              "202cb3305e31e5a0767ba7925f28bd728cf8f8b0217e6da43909056071cd70e9",
	"searchPlaylists":           "d520014e748f9ea44f7707d8df1819867ac1205e8b7f3e28f22fe5fc858921b1",
	"browsePage":                "f5c4e6d668f5716464a231c1cc8b22c1cbf6ad68b09929fd7de813a30581298b",
	"home":                      "5fb7da7a03ee2776c0670856609cb85a189a3cecc36cc160b91cde79063b9cf1",
}

type hashRegistry struct {
	Fetched    int64             `json:"fetched"`
	Failed     int64             `json:"failed,omitempty"`
	Operations map[string]string `json:"operations"`
}

type pathfinderEnvelope struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// errPathfinderRejected marks a GraphQL-level refusal, the only failure a
// different query hash can fix. Transport, HTTP and no-data errors are not
// stale hashes.
var errPathfinderRejected = errors.New("pathfinder query rejected")

func (p *Spotify) pathfinderQuery(ctx context.Context, sess *session.Session, operation string, variables any, target any) error {
	hash, fresh, err := p.pathfinderHash(ctx, operation, "")
	if err != nil {
		return err
	}
	err = p.sendPathfinder(ctx, sess, operation, hash, variables, target)
	if err == nil {
		return nil
	}
	if !errors.Is(err, errPathfinderRejected) {
		// A transport, HTTP or no-data failure is not a stale hash; keep
		// the cached hash and the original error.
		return err
	}
	if fresh {
		// A freshly fetched registry hash can itself be rejected; the
		// built-in default is the one candidate not tried yet.
		if fallback := defaultPathfinderHashes[operation]; saneHash(fallback) && fallback != hash {
			return p.sendPathfinder(ctx, sess, operation, fallback, variables, target)
		}
		return err
	}
	latest, _, refreshErr := p.pathfinderHash(ctx, operation, hash)
	if refreshErr != nil || latest == hash {
		return err
	}
	return p.sendPathfinder(ctx, sess, operation, latest, variables, target)
}

// TrackDurationMS returns Spotify's length of a track in milliseconds.
// Download matching uses it to tell the same song from a different cut.
func (p *Spotify) TrackDurationMS(ctx context.Context, id string) (int64, error) {
	bare, err := bareID(id, "track")
	if err != nil {
		return 0, err
	}
	sess, err := p.session(ctx)
	if err != nil {
		return 0, err
	}
	var data struct {
		Track *struct {
			Duration struct {
				Milliseconds      int64 `json:"milliseconds"`
				TotalMilliseconds int64 `json:"totalMilliseconds"`
			} `json:"duration"`
		} `json:"trackUnion"`
	}
	if err := p.pathfinderQuery(ctx, sess, "getTrack", map[string]any{"uri": "spotify:track:" + bare}, &data); err != nil {
		return 0, mapProviderError(err)
	}
	if data.Track == nil {
		return 0, fmt.Errorf("track response has no track")
	}
	if ms := max(data.Track.Duration.Milliseconds, data.Track.Duration.TotalMilliseconds); ms > 0 {
		return ms, nil
	}
	return 0, fmt.Errorf("track response has no duration")
}

// webHeaders signs a request to the web player's API. Spotify answers 403 to a
// request with a library's default name, so every one says who is asking.
func (p *Spotify) webHeaders(req *http.Request, token string) {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Ryotunes/"+version.Version+")")
	req.Header.Set("app-platform", "WebPlayer")
	req.Header.Set("Authorization", "Bearer "+token)
	p.mu.RLock()
	clientToken := p.clientToken
	p.mu.RUnlock()
	if clientToken != "" {
		req.Header.Set("Client-Token", clientToken)
	}
}

func (p *Spotify) sendPathfinder(ctx context.Context, sess *session.Session, operation, hash string, variables, target any) error {
	body, err := json.Marshal(map[string]any{
		"operationName": operation, "variables": variables,
		"extensions": map[string]any{"persistedQuery": map[string]any{"version": 1, "sha256Hash": hash}},
	})
	if err != nil {
		return fmt.Errorf("cannot encode %s Pathfinder request: %w", operation, err)
	}
	var token string
	if p.pathfinderToken != nil {
		token, err = p.pathfinderToken(ctx)
	} else {
		token, err = sess.Spclient().GetAccessToken(ctx, false)
	}
	if err != nil {
		return fmt.Errorf("cannot obtain Spotify access token: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pathfinderEndpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("spotify-app-version", "896000000")
	p.webHeaders(req, token)
	resp, err := p.http.Do(req)
	if err != nil {
		return fmt.Errorf("cannot request %s from Pathfinder: %w", operation, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Spotify rejected %s Pathfinder query: HTTP %d", operation, resp.StatusCode)
	}
	var answer pathfinderEnvelope
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&answer); err != nil {
		return fmt.Errorf("cannot decode %s Pathfinder response: %w", operation, err)
	}
	if len(answer.Errors) > 0 {
		message := ""
		for _, item := range answer.Errors {
			if message != "" {
				message += "; "
			}
			message += item.Message
		}
		return fmt.Errorf("Spotify rejected %s Pathfinder query: %s: %w", operation, message, errPathfinderRejected)
	}
	if len(answer.Data) == 0 || bytes.Equal(answer.Data, []byte("null")) {
		return fmt.Errorf("%s Pathfinder response has no data", operation)
	}
	if err := json.Unmarshal(answer.Data, target); err != nil {
		return fmt.Errorf("cannot decode %s Pathfinder response: %w", operation, err)
	}
	return nil
}

func (p *Spotify) pathfinderHash(ctx context.Context, operation, stale string) (string, bool, error) {
	p.hashMu.Lock()
	defer p.hashMu.Unlock()
	if p.hashes == nil {
		p.hashes = readHashRegistry(p.hashPath)
	}
	if stale == "" && p.hashes != nil && time.Since(time.Unix(p.hashes.Fetched, 0)) < 24*time.Hour {
		if hash := p.hashes.Operations[operation]; saneHash(hash) {
			return hash, false, nil
		}
		if hash := defaultPathfinderHashes[operation]; saneHash(hash) {
			return hash, false, nil
		}
	}
	// A failed fetch backs off for an hour: a dead registry must not be
	// asked again on every call while cached and built-in hashes still work.
	// RYOTUNES_SPOTIFY_HASH_REGISTRY=off never contacts it at all.
	var fetchErr error
	offline := strings.EqualFold(strings.TrimSpace(os.Getenv("RYOTUNES_SPOTIFY_HASH_REGISTRY")), "off")
	if !offline && (p.hashes == nil || time.Since(time.Unix(p.hashes.Failed, 0)) >= time.Hour) {
		var operations map[string]string
		operations, fetchErr = p.fetchHashes(ctx, stale)
		if fetchErr == nil {
			// Merge instead of replace: the registry may lack an operation
			// we already hold a working hash for, and that hash stays.
			merged := make(map[string]string, len(operations))
			if p.hashes != nil {
				for name, hash := range p.hashes.Operations {
					merged[name] = hash
				}
			}
			for name, hash := range operations {
				merged[name] = hash
			}
			// Spotify just rejected the stale hash. Drop it so the default
			// gets its turn and the rejected hash is not written back to
			// outrank a newer built-in default.
			if stale != "" && merged[operation] == stale {
				delete(merged, operation)
			}
			p.hashes = &hashRegistry{Fetched: time.Now().Unix(), Operations: merged}
			if body, marshalErr := json.MarshalIndent(p.hashes, "", "  "); marshalErr == nil {
				_ = atomicWrite(p.hashPath, append(body, '\n'), 0o600)
			}
			if hash := merged[operation]; saneHash(hash) {
				return hash, true, nil
			}
			if hash := defaultPathfinderHashes[operation]; saneHash(hash) && hash != stale {
				return hash, true, nil
			}
			return "", true, fmt.Errorf("the hash registry has no %s query", operation)
		}
		if p.hashes == nil {
			p.hashes = &hashRegistry{}
		}
		// A cancelled caller is not the registry's fault; backing off on
		// it would block stale-hash recovery for an hour.
		if ctx.Err() == nil {
			p.hashes.Failed = time.Now().Unix()
		}
	}
	// Never hand back the hash Spotify just rejected; the caller would
	// only fail on it again.
	if p.hashes != nil {
		if hash := p.hashes.Operations[operation]; saneHash(hash) && hash != stale {
			return hash, false, nil
		}
	}
	if hash := defaultPathfinderHashes[operation]; saneHash(hash) && hash != stale {
		return hash, false, nil
	}
	if fetchErr != nil {
		return "", true, fetchErr
	}
	return "", true, fmt.Errorf("the hash registry has no %s query", operation)
}

func (p *Spotify) fetchHashes(ctx context.Context, stale string) (map[string]string, error) {
	endpoint := hashRegistryURL
	if stale != "" {
		endpoint += "?stale=" + url.QueryEscape(stale)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hash registry HTTP %d", resp.StatusCode)
	}
	var answer struct {
		Operations map[string]string `json:"operations"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&answer); err != nil {
		return nil, err
	}
	// Drop malformed entries instead of rejecting the whole answer; the
	// operations we can read still help.
	operations := make(map[string]string, len(answer.Operations))
	for operation, hash := range answer.Operations {
		if saneHash(hash) {
			operations[operation] = hash
		}
	}
	if len(operations) == 0 {
		return nil, fmt.Errorf("the query hash registry has no valid hashes")
	}
	return operations, nil
}

func readHashRegistry(path string) *hashRegistry {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var registry hashRegistry
	if json.Unmarshal(body, &registry) != nil || len(registry.Operations) == 0 {
		return nil
	}
	return &registry
}

func saneHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for _, c := range hash {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
