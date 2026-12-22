package local

import "testing"

func TestM4AAudio(t *testing.T) {
	if !acceptedAudio("track.m4a") || !acceptedAudio("track.M4A") || acceptedAudio("list.m3u8") || acceptedAudio("list.m3u") {
		t.Fatal("wrong media class")
	}
}
