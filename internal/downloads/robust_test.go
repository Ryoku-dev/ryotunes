package downloads

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestASongOfTheSameNameByAnotherArtistIsNotDownloaded(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Alpha", "Intro [a1].flac")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	settings := model.DownloadSettings{Path: root, OrganizeByArtist: true}
	index := buildFolderIndex(root)
	if got, ok := index.find(settings, model.DownloadCollectionEntry{VideoID: "b2", Title: "Intro", Artists: "Beta"}); ok {
		t.Fatalf("Beta's Intro matched %s", got)
	}
	if _, ok := index.find(settings, model.DownloadCollectionEntry{VideoID: "a9", Title: "Intro", Artists: "Alpha"}); !ok {
		t.Fatal("Alpha's Intro under another id was not found")
	}
	if _, ok := index.find(settings, model.DownloadCollectionEntry{VideoID: "a9", Title: "Intro", Artists: "Alpha & Beta"}); !ok {
		t.Fatal("the folder is named for the first artist, and was not matched")
	}
}

func TestOnlyAJobsOwnStagingIsRemoved(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"dl-1", "other"} {
		if err := os.MkdirAll(filepath.Join(root, stagingName, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	removeStaging(model.DownloadEntry{ID: "dl-1", Settings: model.DownloadSettings{Path: root}})
	if _, err := os.Stat(filepath.Join(root, stagingName, "dl-1")); !os.IsNotExist(err) {
		t.Fatal("the job's staging folder stayed")
	}
	if _, err := os.Stat(filepath.Join(root, stagingName, "other")); err != nil {
		t.Fatal("another folder was removed")
	}
}

func TestRetryingDoesNotStartASecondCopy(t *testing.T) {
	m := &Manager{jobs: []model.DownloadEntry{
		{ID: "old", VideoID: "v", Status: model.DownloadStatusCancelled},
		{ID: "new", VideoID: "v", Status: model.DownloadStatusQueued},
	}}
	got, err := m.Retry("old")
	if err != nil || got.ID != "new" || len(m.jobs) != 2 {
		t.Fatalf("Retry = %q, %v with %d jobs", got.ID, err, len(m.jobs))
	}
}
