package subsonic

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

const authKey = "subsonic_auth"

const httpRefused = "Use an https:// address, or turn on Allow HTTP for Subsonic in Settings, under More options."

// session is what is kept between runs. The password is not: the protocol
// lets one salt and its token be reused, so only those are stored. Together
// they still sign in to this server, so treat them as a credential.
type session struct {
	Server string `json:"server"`
	User   string `json:"user"`
	Salt   string `json:"salt"`
	Token  string `json:"token"`
}

func (s session) values() url.Values {
	return url.Values{"u": {s.User}, "t": {s.Token}, "s": {s.Salt}, "v": {apiVersion}, "c": {clientName}, "f": {"json"}}
}

// newSession derives the Subsonic token. MD5 is what the protocol specifies;
// it is not used for anything Ryotunes chooses, and the server address must be
// HTTPS (or this computer) for the token to travel.
func newSession(server, user, password string) (session, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return session{}, err
	}
	salt := hex.EncodeToString(raw)
	sum := md5.Sum([]byte(password + salt))
	return session{Server: server, User: user, Salt: salt, Token: hex.EncodeToString(sum[:])}, nil
}

// loopback reports whether host is this computer.
func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

// insecure reports a server address whose traffic others can read.
var insecure = memo(func(server string) bool {
	u, err := url.Parse(server)
	return err != nil || u.Scheme != "https" && !loopback(u.Hostname())
})

// serverURL reads the address a user typed. An address without a scheme is
// HTTPS. Plain HTTP to another computer needs allowHTTP.
func serverURL(typed string, allowHTTP bool) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return "", errors.New("Enter the server address.")
	}
	if !strings.Contains(typed, "://") {
		typed = "https://" + typed
	}
	u, err := url.Parse(typed)
	if err != nil || u.Host == "" {
		return "", errors.New("That server address is not valid.")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("The server address must not hold a name, a query or a #.")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowHTTP && !loopback(u.Hostname()) {
			return "", errors.New(httpRefused)
		}
	default:
		return "", errors.New("The server address must start with https://.")
	}
	// One server, one spelling: ids are made from the address.
	u.Host = strings.ToLower(u.Host)
	if port := map[string]string{"https": ":443", "http": ":80"}[u.Scheme]; strings.HasSuffix(u.Host, port) {
		u.Host = strings.TrimSuffix(u.Host, port)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// SignIn checks the account with the server and keeps the session.
func (p *Provider) SignIn(ctx context.Context, params protocol.SubsonicSignInParams) error {
	server, err := serverURL(params.URL, p.settings().SubsonicAllowHTTP)
	if err != nil {
		return err
	}
	user := strings.TrimSpace(params.Username)
	if user == "" || params.Password == "" {
		return errors.New("Enter the username and password.")
	}
	next, err := newSession(server, user, params.Password)
	if err != nil {
		return err
	}
	if _, err := p.call(ctx, next, "ping", nil); err != nil {
		return err
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	p.Forget() // another account's songs
	if before := p.Status().Server; before != nil && *before != server {
		p.forgetAlternative() // before anything can be asked of the new one
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.kv.Set(authKey, string(raw)); err != nil {
		return fmt.Errorf("save the Subsonic session: %w", err)
	}
	p.auth = &next
	p.extServer = ""
	p.emit("signed_in", &next)
	return nil
}

// SignOut forgets the session.
func (p *Provider) SignOut() error {
	defer p.Forget()
	p.forgetAlternative()
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.kv.Delete(authKey); err != nil {
		return err
	}
	p.auth, p.extServer = nil, ""
	p.emit("signed_out", nil)
	return nil
}

// Status returns the signed-in account and its server.
func (p *Provider) Status() model.SubsonicStatus {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.auth == nil {
		return model.SubsonicStatus{}
	}
	name, server := p.auth.User, p.auth.Server
	return model.SubsonicStatus{SignedIn: true, Name: &name, Server: &server}
}

func (p *Provider) emit(state string, s *session) {
	event := model.SubsonicAuthEvent{State: state}
	if s != nil {
		name, server := s.User, s.Server
		event.Name, event.Server = &name, &server
	}
	p.bus.Emit(protocol.EventSubsonicAuth, event)
}
