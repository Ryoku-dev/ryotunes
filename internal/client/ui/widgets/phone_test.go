package widgets

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

func TestContinueOnPhoneTargetsChosenDevice(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("HOME", dir)
	script := `#!/bin/sh
if [ "$*" = "mobile status" ]; then
	echo '{"devices":[{"id":"first","name":"Pixel"},{"id":"second","name":"Tablet"}]}'
else
	echo "$@" > "$HOME/request"
fi
`
	if err := os.WriteFile(filepath.Join(dir, "ryoku-hub"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	track := model.Track{VideoID: "abc123_DEF-", Title: "Playing"}
	snapshot := protocol.Snapshot{Playback: model.PlaybackSnapshot{Now: &model.PlaybackTrack{VideoID: track.VideoID}}}
	e := &env.Env{Store: state.New(snapshot), Go: func(run func(context.Context)) { run(context.Background()) }}
	if !canHandoff(e, track) || canHandoff(e, model.Track{VideoID: "another-vid"}) || canHandoff(e, model.Track{VideoID: track.VideoID, IsUpload: true}) {
		t.Fatal("wrong eligibility")
	}
	menu := &ItemMenu{phones: readPhones(e)}
	entries := menu.handoffEntries(e, track)
	if len(entries) != 2 || entries[1].item.Label != "Continue on Tablet" {
		t.Fatalf("wrong devices: %+v", entries)
	}
	entries[1].run()
	request, err := os.ReadFile(filepath.Join(dir, "request"))
	if err != nil || strings.TrimSpace(string(request)) != "mobile tune second" {
		t.Fatalf("unexpected handoff %q: %v", request, err)
	}
	snapshot.Playback.Paused = true
	e.Store.ApplySnapshot(snapshot)
	if canHandoff(e, track) {
		t.Fatal("paused song offered")
	}
}
