package mpris

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

// echoController answers a change the way the daemon does: the queue announces
// it, and the announcement publishes the new state before the setter returns.
type echoController struct {
	Controller
	mu       sync.Mutex
	service  *Service
	playback model.PlaybackSnapshot
	queue    model.QueueSnapshot
}

func (c *echoController) change(apply func()) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	apply()
	c.service.Update(c.playback, c.queue)
	return nil
}

func (c *echoController) SetVolume(percent int) error {
	return c.change(func() { c.playback.Volume = percent })
}

func (c *echoController) SetShuffle(on bool) error {
	return c.change(func() { c.queue.Shuffle = on })
}

func (c *echoController) SetLoopStatus(mode model.RepeatMode) error {
	return c.change(func() { c.queue.Repeat = mode })
}

func privateBus(t *testing.T) {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon is not installed")
	}
	cmd := exec.Command(daemon, "--session", "--nofork", "--print-address")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
}

// A client that set the volume, shuffle or loop status once hung the daemon:
// every later call, and its shutdown, waited for a lock the setter still held.
func TestSetPropertyLeavesThePlayerAnswering(t *testing.T) {
	for _, test := range []struct {
		name         string
		set, refused any
		refusedWith  string
	}{
		{"Volume", 0.6, "loud", "org.freedesktop.DBus.Properties.Error.InvalidArg"},
		{"Volume", 0.4, -1.0, "org.freedesktop.DBus.Error.InvalidArgs"},
		{"Shuffle", true, "yes", "org.freedesktop.DBus.Properties.Error.InvalidArg"},
		{"LoopStatus", "Playlist", "Sometimes", "org.freedesktop.DBus.Error.InvalidArgs"},
	} {
		t.Run(test.name, func(t *testing.T) {
			privateBus(t)
			controller := &echoController{}
			service, err := New(context.Background(), controller, nil)
			if err != nil {
				t.Fatal(err)
			}
			controller.mu.Lock()
			controller.service = service
			controller.mu.Unlock()
			client, err := dbus.ConnectSessionBus()
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			player := client.Object(busName, objectPath)
			set := func(value any) error {
				return player.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Set", 0,
					playerInterface, test.name, dbus.MakeVariant(value)).Err
			}
			if err := set(test.set); err != nil {
				t.Fatalf("set: %v", err)
			}
			var got dbus.Variant
			if err := player.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, playerInterface, test.name).Store(&got); err != nil {
				t.Fatalf("get after set: %v", err)
			}
			if got.Value() != test.set {
				t.Errorf("%s = %v, want %v", test.name, got.Value(), test.set)
			}
			if err, ok := set(test.refused).(dbus.Error); !ok || err.Name != test.refusedWith {
				t.Errorf("a wrong value answered %v, want %s", err, test.refusedWith)
			}
			closed := make(chan struct{})
			go func() { service.Close(); close(closed) }()
			select {
			case <-closed:
			case <-ctx.Done():
				t.Error("the player did not close")
			}
		})
	}
}
