package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"

	"github.com/devgianlu/go-librespot/audio"
	"github.com/ryoku-dev/ryotunes/internal/model"
	providerapi "github.com/ryoku-dev/ryotunes/internal/provider"
)

// refusalsUntilWeb is how many songs in a row Spotify must refuse a key for
// before the rest go straight to its web player. One refusal can be one song.
const refusalsUntilWeb = 2

// webOnly reports that asking for an audio key first is a waste of time.
func (p *Spotify) webOnly() bool {
	return p.web != nil && (p.forceWeb || p.refusals.Load() >= refusalsUntilWeb)
}

// refusedKey plays a song in Spotify's web player when err is Spotify refusing
// its audio key. Spotify is withdrawing those keys account by account.
func (p *Spotify) refusedKey(track string, err error) (stream model.Stream, webErr error, ok bool) {
	if err == nil {
		p.refusals.Store(0)
		if p.refusedBefore.Swap(false) {
			_ = os.Remove(p.refusedPath)
		}
		return model.Stream{}, nil, false
	}
	refused, isRefusal := errors.AsType[*audio.KeyProviderError](err)
	if !isRefusal || p.web == nil {
		return model.Stream{}, nil, false
	}
	inARow := p.refusals.Add(1)
	p.log.Info("Spotify refused an audio key, using its web player", "track", track, "code", refused.Code, "in_a_row", inARow)
	if inARow >= refusalsUntilWeb && !p.refusedBefore.Swap(true) {
		_ = os.WriteFile(p.refusedPath, nil, 0o600)
	}
	stream, webErr = p.web.Stream("spotify:track:" + track)
	return stream, webErr, true
}

// Warm implements provider.Warmer. An account that lost its keys in an earlier
// run is asked for one again, but its player opens ahead of that answer.
func (p *Spotify) Warm() {
	if p.webOnly() || p.web != nil && p.refusedBefore.Load() {
		p.web.Warm()
	}
}

// Username is the account name Spotify knows the signed-in user by, or "".
func (p *Spotify) Username() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.sess == nil {
		return ""
	}
	return p.sess.Username()
}

// WebHandover returns an address, good for one use within minutes, that opens
// page signed in to this account. Spotify's own desktop app opens a browser the
// same way. The address is a credential: it must never be logged.
func (p *Spotify) WebHandover(ctx context.Context, page string) (string, error) {
	sess, err := p.session(ctx)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]string{"url": page})
	if err != nil {
		return "", err
	}
	resp, err := sess.Spclient().Request(ctx, http.MethodPost, "/sessiontransfer/v1/token", nil,
		http.Header{"Content-Type": {"application/json"}}, body)
	if err != nil {
		return "", mapProviderError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: Spotify refused to sign its web player in: HTTP %d", providerapi.ErrUnavailable, resp.StatusCode)
	}
	var handover struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&handover); err != nil || handover.Token == "" {
		return "", fmt.Errorf("%w: Spotify sent no web player sign-in", providerapi.ErrUnavailable)
	}
	return "https://accounts.spotify.com/login/ott/v2#token=" + url.QueryEscape(handover.Token), nil
}
