package downloads

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

// Two takes of one song are two downloads.
func TestASubsonicSongIsNotFoundByNameAlone(t *testing.T) {
	index := folderIndex{stems: map[string]string{}, keys: map[string][]string{normalizeFileKey("Band - Song"): {"Band - Song.flac"}}}
	entry := model.DownloadCollectionEntry{VideoID: "subsonic:track:0123456789ab:2", Title: "Song", Artists: "Band"}
	if got, ok := index.find(model.DownloadSettings{}, entry); ok {
		t.Fatalf("taken for %q", got)
	}
	entry.VideoID = "abc123"
	if _, ok := index.find(model.DownloadSettings{}, entry); !ok {
		t.Fatal("another source no longer matches by name")
	}
}
