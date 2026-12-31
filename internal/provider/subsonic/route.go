package subsonic

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// routeFresh is how long a choice of address is kept, so that a return
	// home is noticed without asking before every request.
	routeFresh = time.Minute
	routeWait  = 2 * time.Second
	// aliveWait is longer than routeWait: with one address there is nothing to
	// move to, so a sleepy server gets the time to wake.
	aliveWait = 10 * time.Second
)

type route struct {
	primary, alternate string // what the choice was made between
	address            string
	at                 time.Time
}

// address is where to reach the signed-in server: its own address, or the
// alternative one while its own does not answer. The question carries no
// sign-in, and no request is ever sent twice.
func (p *Provider) address(ctx context.Context, s session) string {
	settings := p.settings()
	typed := settings.SubsonicAltURL
	if typed == "" {
		return s.Server
	}
	other, err := serverURL(typed, settings.SubsonicAllowHTTP)
	if err != nil {
		p.log.Warn("subsonic: the alternative address is not used", "error", err)
		return s.Server
	}
	p.routeMu.Lock()
	defer p.routeMu.Unlock()
	if p.route.primary == s.Server && p.route.alternate == other && time.Since(p.route.at) < routeFresh {
		return p.route.address
	}
	next := route{primary: s.Server, alternate: other, address: s.Server, at: time.Now()}
	if !p.answers(context.WithoutCancel(ctx), s.Server, nil, routeWait) {
		next.address = other
	}
	p.route = next
	return next.address
}

// forgetRoute makes the next request choose again.
func (p *Provider) forgetRoute() {
	p.routeMu.Lock()
	p.route = route{}
	p.routeMu.Unlock()
}

// onAlternate reports that the last choice was the alternative address.
func (p *Provider) onAlternate() bool {
	p.routeMu.Lock()
	defer p.routeMu.Unlock()
	return p.route.address != "" && p.route.address != p.route.primary && p.settings().SubsonicAltURL != ""
}

// answers reports whether a server is there to talk to: a ping gets a reply
// that is not a server error, in time. A connection alone proves too little, as
// a hung server or a proxy without one behind it accepts those too. signIn is
// nil while choosing between two addresses. With one it is sent, as servers log
// a ping without it as a failed request.
func (p *Provider) answers(ctx context.Context, address string, signIn url.Values, wait time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	verb := http.MethodGet
	if signIn != nil {
		verb = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, verb, address+"/rest/ping.view", strings.NewReader(signIn.Encode()))
	if err != nil {
		return false
	}
	if signIn != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		// not sent: it lets net/http repeat the POST when an idle connection has died
		req.Header["X-Idempotency-Key"] = nil
	}
	req.Header.Set("User-Agent", p.userAgent)
	resp, err := p.http.Do(req)
	if err != nil {
		return false
	}
	// read to the end, or the connection is thrown away and the next request opens one
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return resp.StatusCode < 500
}

// transcoding is what to ask of the server for the address in use: a format,
// "raw" for the file as it is, and a ceiling in kbit/s, 0 for none. low is the
// app's Low audio quality, which never goes above 128.
func (p *Provider) transcoding(low bool) (string, int) {
	settings := p.settings()
	format, limit := settings.SubsonicFormat, settings.SubsonicBitrate
	if p.onAlternate() {
		format, limit = settings.SubsonicAltFormat, settings.SubsonicAltBitrate
	}
	if format == "" {
		format = "raw"
	}
	if format == "raw" && !low {
		return format, 0
	}
	if low && (limit == 0 || limit > 128) {
		limit = 128
	}
	return format, limit
}
