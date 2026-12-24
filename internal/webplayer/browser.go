package webplayer

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

var errBrowserGone = errors.New("Spotify's player closed")

// spotifyHosts is everything the player may reach. Every other name fails to
// resolve inside this Chromium, so a hijacked page has nowhere to send a session.
var spotifyHosts = []string{
	"*.spotify.com", "*.scdn.co", "*.spotifycdn.com", "*.spotifycdn.net", "*.pscdn.co",
	"audio-ak-spotify-com.akamaized.net", "audio4-ak-spotify-com.akamaized.net",
}

// widevineHosts serve the copy protection module, reachable only by the
// one-time setup run, which never opens a page or holds a session.
var widevineHosts = []string{"update.googleapis.com", "*.gvt1.com", "dl.google.com", "www.google.com"}

// findBrowser returns the Chromium or Chrome to run, or "" when neither is installed.
func findBrowser() string {
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome-stable"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

func resolverRules(hosts []string) string {
	rules := []string{"MAP * ~NOTFOUND"}
	for _, host := range hosts {
		rules = append(rules, "EXCLUDE "+host)
	}
	return strings.Join(rules, ", ")
}

// browserArgs is the whole command line. The sandbox is never turned off, and
// there is no fallback that turns it off: a Chromium that cannot sandbox does not run.
func browserArgs(profile, userAgent string, setup bool) []string {
	args := []string{
		"--headless=new",
		"--remote-debugging-pipe",
		"--user-data-dir=" + profile,
		"--password-store=basic",
		"--no-first-run",
		"--no-default-browser-check",
		"--no-pings",
		"--disable-extensions",
		"--disable-sync",
		"--disable-default-apps",
		"--disable-breakpad",
		"--disable-crash-reporter",
		"--disable-notifications",
		"--disable-speech-api",
		"--disable-3d-apis",
		"--disable-gpu",
		"--disable-gpu-compositing",
		"--disable-software-rasterizer",
		"--disable-features=HardwareMediaKeyHandling,MediaSessionService,MediaRouter,Translate,SpareRendererForSitePerProcess,WebRtcHideLocalIpsWithMdns",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--renderer-process-limit=1",
		"--js-flags=--max-old-space-size=192",
		"--disk-cache-size=33554432",
		"--blink-settings=imagesEnabled=false",
		"--autoplay-policy=no-user-gesture-required",
		"--disable-background-timer-throttling",
		"--disable-renderer-backgrounding",
		"--disable-backgrounding-occluded-windows",
	}
	if userAgent != "" {
		args = append(args, "--user-agent="+userAgent)
	}
	if setup {
		args = append(args, "--component-updater=fast-update", "--host-resolver-rules="+resolverRules(widevineHosts))
	} else {
		args = append(args, "--disable-background-networking", "--disable-component-update", "--host-resolver-rules="+resolverRules(spotifyHosts))
	}
	return append(args, "about:blank")
}

// browser is one running Chromium and its command pipe.
type browser struct {
	cmd  *exec.Cmd
	in   *os.File
	done chan struct{}
	on   func(session, method string, params json.RawMessage)

	mu     sync.Mutex
	nextID int
	wait   map[int]chan reply
	once   sync.Once
}

type reply struct {
	result json.RawMessage
	err    error
}

type message struct {
	ID        int             `json:"id"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId"`
	Params    json.RawMessage `json:"params"`
	Result    json.RawMessage `json:"result"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// startBrowser runs Chromium on profile. Chromium quits when its command pipe
// closes, so it never outlives the daemon, however the daemon ends.
func startBrowser(path, profile, userAgent string, setup bool, on func(session, method string, params json.RawMessage)) (*browser, error) {
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, fmt.Errorf("create the Spotify player profile: %w", err)
	}
	// MkdirAll keeps the mode of a directory that is already there
	if err := os.Chmod(profile, 0o700); err != nil {
		return nil, fmt.Errorf("protect the Spotify player profile: %w", err)
	}
	childIn, in, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	out, childOut, err := os.Pipe()
	if err != nil {
		childIn.Close()
		in.Close()
		return nil, err
	}
	cmd := exec.Command(path, browserArgs(profile, userAgent, setup)...)
	cmd.ExtraFiles = []*os.File{childIn, childOut}
	cmd.Env = browserEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	childIn.Close()
	childOut.Close()
	if err != nil {
		in.Close()
		out.Close()
		return nil, fmt.Errorf("start Chromium: %w", err)
	}
	b := &browser{cmd: cmd, in: in, done: make(chan struct{}), on: on, wait: make(map[int]chan reply)}
	go b.read(out)
	return b, nil
}

// browserEnv drops LD_PRELOAD, which would load a stranger into Chromium.
func browserEnv(env []string) []string {
	return slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, "LD_PRELOAD=") })
}

func (b *browser) read(out *os.File) {
	defer out.Close()
	reader := bufio.NewReaderSize(out, 64<<10)
	for {
		raw, err := reader.ReadBytes(0)
		if err != nil {
			break
		}
		var m message
		if json.Unmarshal(raw[:len(raw)-1], &m) != nil {
			continue
		}
		if m.ID == 0 {
			b.on(m.SessionID, m.Method, m.Params)
			continue
		}
		b.mu.Lock()
		ch := b.wait[m.ID]
		delete(b.wait, m.ID)
		b.mu.Unlock()
		if ch == nil {
			continue
		}
		if m.Error != nil {
			ch <- reply{err: errors.New(m.Error.Message)}
		} else {
			ch <- reply{result: m.Result}
		}
	}
	// the pipe closed: Chromium quit, crashed or was killed
	b.kill()
	_ = b.cmd.Wait()
	b.mu.Lock()
	for id, ch := range b.wait {
		ch <- reply{err: errBrowserGone}
		delete(b.wait, id)
	}
	b.wait = nil
	b.mu.Unlock()
	close(b.done)
}

// call sends one command and waits for its answer.
func (b *browser) call(ctx context.Context, session, method string, params any) (json.RawMessage, error) {
	if params == nil {
		params = struct{}{}
	}
	ch := make(chan reply, 1)
	b.mu.Lock()
	if b.wait == nil {
		b.mu.Unlock()
		return nil, errBrowserGone
	}
	b.nextID++
	id := b.nextID
	raw, err := json.Marshal(struct {
		ID        int    `json:"id"`
		Method    string `json:"method"`
		SessionID string `json:"sessionId,omitempty"`
		Params    any    `json:"params"`
	}{id, method, session, params})
	if err != nil {
		b.mu.Unlock()
		return nil, err
	}
	b.wait[id] = ch
	_, err = b.in.Write(append(raw, 0))
	b.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errBrowserGone, err)
	}
	select {
	case r := <-ch:
		return r.result, r.err
	case <-ctx.Done():
		b.mu.Lock()
		delete(b.wait, id)
		b.mu.Unlock()
		return nil, ctx.Err()
	}
}

// close asks Chromium to quit so it writes its cookies, then makes sure of it.
func (b *browser) close() {
	b.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = b.call(ctx, "", "Browser.close", nil)
		cancel()
		select {
		case <-b.done:
		case <-time.After(3 * time.Second):
			b.kill()
			<-b.done
		}
		b.in.Close()
	})
}

func (b *browser) kill() { _ = syscall.Kill(-b.cmd.Process.Pid, syscall.SIGKILL) }

// chromeUserAgent is a plain Chrome of the installed version: the web player
// turns away a user agent that says HeadlessChrome.
func chromeUserAgent(ctx context.Context, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return ""
	}
	for _, field := range strings.Fields(string(out)) {
		if major, _, ok := strings.Cut(field, "."); ok && strings.Trim(major, "0123456789") == "" {
			return "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/" + major + ".0.0.0 Safari/537.36"
		}
	}
	return ""
}

// hasWidevine reports whether profile holds a copy protection module.
func hasWidevine(profile string) bool {
	found, _ := filepath.Glob(filepath.Join(profile, "WidevineCdm", "*", "_platform_specific", "*", "libwidevinecdm.so"))
	return len(found) > 0
}

// fetchWidevine lets Chromium download its own copy protection module into
// profile. It is a separate run, before any session exists there.
func fetchWidevine(ctx context.Context, path, profile string) error {
	b, err := startBrowser(path, profile, "", true, func(string, string, json.RawMessage) {})
	if err != nil {
		return err
	}
	defer b.close()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for !hasWidevine(profile) {
		select {
		case <-ctx.Done():
			return fmt.Errorf("Chromium did not download its copy protection module: %w", ctx.Err())
		case <-b.done:
			return errBrowserGone
		case <-tick.C:
		}
	}
	return nil
}
