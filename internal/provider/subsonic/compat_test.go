package subsonic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Airsonic-Advanced answers a new playlist with a bare "ok".
func TestANewPlaylistIsFoundWhenTheServerDoesNotReturnIt(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := ""
		if strings.HasSuffix(r.URL.Path, "getPlaylists.view") {
			body = `,"playlists":{"playlist":[{"id":"9","name":"Mix","created":"2026-01-02T00:00:00Z"},{"id":"3","name":"Mix","created":"2025-01-01T00:00:00Z"},{"id":"4","name":"Other"}]}`
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"subsonic-response":{"status":"ok"`+body+`}}`)
	}))
	t.Cleanup(server.Close)
	p := newProvider(t, server, nil)
	if err := signIn(t, p, server.URL, testPassword); err != nil {
		t.Fatal(err)
	}
	id, err := p.CreatePlaylist(context.Background(), "Mix")
	if err != nil || !strings.HasSuffix(id, ":9") {
		t.Fatalf("CreatePlaylist = %q, %v", id, err)
	}
}
