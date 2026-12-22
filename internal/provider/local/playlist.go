package local

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider"
)

const filePlaylistPrefix = "LOCALPLAYLIST:"

// Keep repeated entries cheap and publish their song index with the same scan.
type filePlaylists struct {
	songs   []model.Track
	entries map[string][]int
}

func playlistFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".m3u", ".m3u8", ".m3up":
		return true
	}
	return false
}

func (f *filePlaylists) read(path string, paths map[string]int) (model.BrowseItem, error) {
	data, err := readBounded(path, 8<<20)
	if err != nil {
		return model.BrowseItem{}, err
	}
	id := filePlaylistPrefix + path
	title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	var indices []int
	var cover *string
	missing := 0
	for line := range strings.SplitSeq(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		entry := strings.TrimSpace(line)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(entry), "file:") {
			u, err := url.Parse(entry)
			if err != nil || u.User != nil || u.Host != "" && !strings.EqualFold(u.Host, "localhost") || !filepath.IsAbs(u.Path) {
				missing++
				continue
			}
			entry = u.Path
		} else if strings.Contains(entry, "://") {
			missing++
			continue
		} else {
			entry = strings.ReplaceAll(entry, `\`, "/")
		}
		if !filepath.IsAbs(entry) {
			entry = filepath.Join(filepath.Dir(path), entry)
		}
		// Playlist text never grants access to a file outside the scanned index.
		i, ok := paths[filepath.Clean(entry)]
		if !ok {
			missing++
			continue
		}
		indices = append(indices, i)
		if cover == nil {
			cover = f.songs[i].Thumbnail
		}
	}
	f.entries[id] = indices
	subtitle := fmt.Sprintf("%s · %d track%s", strings.ToUpper(filepath.Ext(path)[1:]), len(indices), plural(len(indices)))
	if missing > 0 {
		subtitle += fmt.Sprintf(" · %d unavailable", missing)
	}
	return model.BrowseItem{Kind: "playlist", ID: id, Title: title, Subtitle: &subtitle, Thumbnail: cover}, nil
}

func (f *filePlaylists) page(id string) (model.PlaylistPage, error) {
	if f == nil {
		return model.PlaylistPage{}, provider.ErrNotFound
	}
	indices, ok := f.entries[id]
	if !ok {
		return model.PlaylistPage{}, provider.ErrNotFound
	}
	items := make([]model.Track, len(indices))
	for i, index := range indices {
		items[i] = f.songs[index]
	}
	path := strings.TrimPrefix(id, filePlaylistPrefix)
	title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	subtitle := filepath.Base(path)
	return model.PlaylistPage{Title: &title, Subtitle: &subtitle, Items: items, Thumbnail: playlistArtwork(items)}, nil
}
