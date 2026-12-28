package tidal

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestDASHManifestDecoding(t *testing.T) {
	t.Parallel()
	manifest := base64.StdEncoding.EncodeToString([]byte(`<?xml version='1.0'?><MPD xmlns="urn:mpeg:dash:schema:mpd:2011"><Period><AdaptationSet contentType="audio"><Representation id="FLAC,44100,16" codecs="flac"/></AdaptationSet></Period></MPD>`))
	quality := "LOSSLESS"
	full := "FULL"
	stream, err := streamFromPlaybackInfo(playbackInfo{ManifestMimeType: "application/dash+xml", Manifest: manifest, AudioQuality: &quality, AssetPresentation: &full})
	if err != nil {
		t.Fatal(err)
	}
	// mpv opens a name without :// as a file path, so the manifest has to be a
	// URL. A data: URL with one slash fails to load with "Errors when loading
	// file"; data:// loads it through libavformat's data protocol.
	if !strings.HasPrefix(stream.URL, "data://application/dash+xml;base64,") {
		t.Fatalf("dash stream url = %q", stream.URL)
	}
	if stream.Codec != "flac" {
		t.Fatalf("stream = %#v", stream)
	}
}
