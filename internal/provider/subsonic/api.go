package subsonic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

const (
	// 1.15.0 has all that is used here, and Airsonic-Advanced refuses anything newer.
	apiVersion  = "1.15.0"
	clientName  = "Ryotunes"
	maxResponse = 32 << 20
)

// current returns the session calls are made with.
func (p *Provider) current() (session, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.auth == nil {
		return session{}, fmt.Errorf("%w: Subsonic", baseprovider.ErrSignInRequired)
	}
	// Turning Allow HTTP off again stops a plain session from being used.
	if insecure(p.auth.Server) && !p.settings().SubsonicAllowHTTP {
		return session{}, &baseprovider.HoldError{Message: httpRefused}
	}
	return *p.auth, nil
}

// api makes one call. With list, the reply's songs are read into it.
func (p *Provider) api(ctx context.Context, method string, params url.Values, list ...*songList) (response, error) {
	s, err := p.current()
	if err != nil {
		return response{}, err
	}
	s.Server = p.address(ctx, s)
	out, err := p.call(ctx, s, method, params, list...)
	// A change already made is not reported as failed, nor sent twice.
	reads := strings.HasPrefix(method, "get") || strings.HasPrefix(method, "search")
	if errors.Is(err, baseprovider.ErrOffline) {
		p.forgetRoute()
		if current, currentErr := p.current(); reads && currentErr == nil && ctx.Err() == nil && p.settings().SubsonicAltURL != "" {
			if next := p.address(ctx, current); next != s.Server {
				s.Server = next
				out, err = p.call(ctx, s, method, params, list...)
			}
		}
	}
	// Ids are made from the session in force, so an answer that arrives after
	// a switch of server or account is dropped.
	if now, nowErr := p.current(); reads && err == nil && (nowErr != nil || now.Salt != s.Salt) {
		return response{}, errors.New("The Subsonic account changed. Try again.")
	}
	return out, err
}

// call posts the parameters as a form, so the token stays out of the address
// and the server's access log.
func (p *Provider) call(ctx context.Context, s session, method string, params url.Values, list ...*songList) (response, error) {
	// A long list takes longer than one call is given, so only silence ends it.
	client, stall := p.http, (*time.Timer)(nil)
	if len(list) != 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		client, stall = p.media, time.AfterFunc(p.http.Timeout, cancel)
		defer stall.Stop()
	}
	form := s.values()
	for key, values := range params {
		form[key] = values
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Server+"/rest/"+method+".view", strings.NewReader(form.Encode()))
	if err != nil {
		return response{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", p.userAgent)
	resp, err := client.Do(req)
	if err != nil {
		if stall != nil && !stall.Stop() {
			return response{}, fmt.Errorf("%w: the Subsonic server is not answering", baseprovider.ErrOffline)
		}
		return response{}, offline(ctx, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return response{}, &baseprovider.HoldError{Message: fmt.Sprintf("The Subsonic server refused the request (%d). Check the server, or sign in again.", resp.StatusCode)}
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return response{}, fmt.Errorf("%w: the Subsonic server answered %d", baseprovider.ErrOffline, resp.StatusCode)
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return response{}, errors.New("The server redirected. Enter the address it redirects to.")
	case resp.StatusCode != http.StatusOK:
		return response{}, fmt.Errorf("the Subsonic server answered %d", resp.StatusCode)
	}
	var envelope struct {
		Response *response `json:"subsonic-response"`
	}
	if len(list) == 0 {
		err = json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(&envelope)
	} else {
		envelope.Response, err = list[0].decode(stallReader{resp.Body, stall, p.http.Timeout})
	}
	if err != nil || envelope.Response == nil {
		return response{}, errors.New("That address did not answer like a Subsonic server.")
	}
	out := *envelope.Response
	if out.Status == "ok" {
		return out, nil
	}
	if out.Error == nil {
		return response{}, errors.New("the Subsonic server refused the request")
	}
	switch out.Error.Code {
	case 41:
		// an account kept only as a hash, as LDAP can be. Airsonic-Advanced
		// says this for a mistyped password too.
		return response{}, fmt.Errorf("%w: Subsonic refused the sign-in. Check the password. If it is right, add a password for apps in the server's settings", baseprovider.ErrSignInRequired)
	case 40:
		return response{}, fmt.Errorf("%w: Subsonic refused the username or password", baseprovider.ErrSignInRequired)
	case 70:
		return response{}, fmt.Errorf("%w: Subsonic item", baseprovider.ErrNotFound)
	default:
		return response{}, fmt.Errorf("Subsonic: %s", out.Error.Message)
	}
}

// offline drops the request address from a transport failure.
func offline(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var requestError *url.Error
	if errors.As(err, &requestError) {
		err = requestError.Err
	}
	return fmt.Errorf("%w: couldn't reach the Subsonic server: %w", baseprovider.ErrOffline, err)
}
