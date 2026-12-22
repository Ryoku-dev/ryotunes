package daemon

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/provider/local"
)

func m3uNames(b []byte) ([]string, error) {
	bad := fmt.Errorf("Use a UTF-8 music playlist with relative file names.")
	if len(b) > maxTransferBytes || !utf8.Valid(b) {
		return nil, bad
	}
	var names []string
	for line := range strings.SplitSeq(strings.TrimPrefix(string(b), "\ufeff"), "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "#") {
			if len(s) >= 7 && strings.EqualFold(s[:7], "#EXT-X-") {
				return nil, bad
			}
			continue
		}
		if s == "" {
			continue
		}
		s = strings.TrimPrefix(strings.ReplaceAll(s, `\`, "/"), "./")
		if !fs.ValidPath(s) || s == "." || strings.Contains(s, ":") || strings.ContainsFunc(s, unicode.IsControl) || len(names) >= maxTransferItems {
			return nil, bad
		}
		names = append(names, s)
	}
	if len(names) == 0 {
		return nil, bad
	}
	return names, nil
}

// matchFile finds the indexed track a playlist in dir names: the file at that
// relative path, else the only track whose path ends in it. Playlist entries
// are never opened.
func matchFile(dir string, paths []string, name string) int {
	if i := slices.Index(paths, filepath.Join(dir, filepath.FromSlash(name))); i >= 0 {
		return i
	}
	found := -1
	suffix := "/" + name
	for i, p := range paths {
		if strings.HasSuffix(filepath.ToSlash(p), suffix) {
			if found != -1 {
				return -1
			}
			found = i
		}
	}
	return found
}

func encodeM3U(path string, items []model.Track) ([]byte, error) {
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	out.WriteString("#EXTM3U\n")
	var paths []string
	seen := make(map[string]string)
	for _, item := range items {
		file, ok := local.PathFromID(item.VideoID)
		if !ok || !filepath.IsAbs(file) || filepath.Clean(file) != file {
			return nil, fmt.Errorf("M3U needs local files only.")
		}
		name, err := filepath.Rel(dir, file)
		if err != nil || !filepath.IsLocal(name) {
			name = filepath.Base(file)
		}
		name = filepath.ToSlash(name)
		checked, err := m3uNames([]byte(name))
		if err != nil || len(checked) != 1 || checked[0] != name {
			return nil, fmt.Errorf("Unsupported file name.")
		}
		if old, exists := seen[name]; exists {
			if old != file {
				return nil, fmt.Errorf("Ambiguous file name: %s", name)
			}
			continue
		}
		seen[name] = file
		paths = append(paths, file)
		out.WriteString(name)
		out.WriteByte('\n')
		if out.Len() > maxTransferBytes {
			return nil, fmt.Errorf("That playlist file is too large.")
		}
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("That playlist has no tracks.")
	}
	for name := range seen {
		if matchFile(dir, paths, name) < 0 {
			return nil, fmt.Errorf("Ambiguous file name: %s", name)
		}
	}
	return []byte(out.String()), nil
}
