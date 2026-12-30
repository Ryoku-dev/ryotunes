package act

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/ryoku-dev/ryotunes/internal/client/conn"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// The songs of a saved queue reach the daemon one at a time, in order.
func TestAddAllToPlaylistKeepsTheOrder(t *testing.T) {
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	var got []string
	go func() {
		socket, err := listener.Accept()
		if err != nil {
			return
		}
		defer socket.Close()
		reader, encoder := bufio.NewReader(socket), protocol.NewEncoder(socket)
		for {
			line, err := protocol.ReadLine(reader)
			if err != nil {
				return
			}
			var request struct {
				ID     uint64                       `json:"id"`
				Method string                       `json:"method"`
				Params protocol.PlaylistTrackParams `json:"params"`
			}
			if json.Unmarshal(line, &request) != nil {
				return
			}
			if request.Method == protocol.MethodAddToPlaylist {
				got = append(got, request.Params.VideoID)
			}
			_ = encoder.Encode(protocol.Response{ID: request.ID, Result: json.RawMessage("null")})
		}
	}()
	client := conn.NewPath(listener.Addr().String())
	defer client.Close()
	for deadline := time.Now().Add(5 * time.Second); !client.Connected(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never connected")
		}
	}
	e := &env.Env{Conn: client, Go: func(run func(context.Context)) { run(context.Background()) }}
	var tracks []model.Track
	var want []string
	for i := range 30 {
		tracks = append(tracks, model.Track{VideoID: strconv.Itoa(i)})
		want = append(want, strconv.Itoa(i))
	}
	AddAllToPlaylist(e, "PLx", tracks)
	// every add was answered before the next was sent, so got is complete
	if !slices.Equal(got, want) {
		t.Fatalf("added %v", got)
	}
}
