package tidal

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ryoku-dev/ryotunes/internal/model"
	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

// Rate adds the track to the account's Loved tracks, or takes it out of them.
// TIDAL has no dislike, so any other rating clears the like.
func (p *Provider) Rate(ctx context.Context, trackID string, rating model.Rating) error {
	id, err := parseNumericID(trackID, trackPrefix)
	if err != nil {
		return err
	}
	auth, err := p.ensureFresh(ctx)
	if err != nil {
		return err
	}
	if rating == model.RatingLike {
		return p.write(ctx, http.MethodPost, fmt.Sprintf("/users/%d/favorites/tracks", auth.UserID), url.Values{"trackId": {strconv.FormatUint(id, 10)}})
	}
	return p.write(ctx, http.MethodDelete, fmt.Sprintf("/users/%d/favorites/tracks/%d", auth.UserID, id), nil)
}

// LikedIDs lists the account's Loved track ids for the daemon's rating book.
func (p *Provider) LikedIDs(ctx context.Context) ([]string, error) {
	auth, err := p.ensureFresh(ctx)
	if err != nil {
		return nil, err
	}
	tracks, err := p.likedTracks(ctx, auth.UserID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(tracks))
	for _, track := range tracks {
		ids = append(ids, track.VideoID)
	}
	return ids, nil
}

// write sends a form POST or DELETE with the account's token, renewing it once
// when TIDAL refuses it, the way api does for reads.
func (p *Provider) write(ctx context.Context, method, path string, form url.Values) error {
	for attempt := 0; ; attempt++ {
		auth, err := p.ensureFresh(ctx)
		if err != nil {
			return err
		}
		u, err := url.Parse(p.apiBase + path)
		if err != nil {
			return err
		}
		q := u.Query()
		q.Set("countryCode", auth.CountryCode)
		u.RawQuery = q.Encode()
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+auth.AccessToken)
		req.Header.Set("User-Agent", p.userAgent)
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		resp, err := p.http.Do(req)
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusUnauthorized {
			renew, readErr := accessTokenRejected(resp.Body)
			resp.Body.Close()
			if readErr != nil {
				return readErr
			}
			if renew && attempt == 0 && !p.refusedAfterRefresh(auth.AccessToken) {
				p.markAccessExpired(auth.AccessToken)
				continue
			}
			if renew && attempt > 0 {
				p.mu.Lock()
				p.refusedFresh = auth.AccessToken
				p.mu.Unlock()
			}
			return fmt.Errorf("TIDAL answered %d for %s", resp.StatusCode, path)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return fmt.Errorf("%w: TIDAL resource", baseprovider.ErrNotFound)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("TIDAL answered %d for %s", resp.StatusCode, path)
		}
		return nil
	}
}
