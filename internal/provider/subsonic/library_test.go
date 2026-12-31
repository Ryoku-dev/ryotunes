package subsonic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	baseprovider "github.com/ryoku-dev/ryotunes/internal/provider"
)

func TestLibraryListsEveryAlbum(t *testing.T) {
	for name, c := range map[string]struct {
		total        int
		ignoreOffset bool
		want         int
	}{
		"past the old limit":               {total: 6200, want: 6200},
		"a server that ignores the offset": {total: 6200, ignoreOffset: true, want: libraryPage},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body := ""
			if strings.HasSuffix(r.URL.Path, "getAlbumList2.view") {
				offset, _ := strconv.Atoi(r.FormValue("offset"))
				if c.ignoreOffset {
					offset = 0
				}
				var albums []string
				for i := offset; i < min(offset+libraryPage, c.total); i++ {
					albums = append(albums, `{"id":"`+strconv.Itoa(i)+`","name":"a"}`)
				}
				body = `,"albumList2":{"album":[` + strings.Join(albums, ",") + `]}`
			}
			io.WriteString(w, `{"subsonic-response":{"status":"ok"`+body+`}}`)
		}))
		p := newProvider(t, server, baseprovider.MapKV{})
		if err := signIn(t, p, server.URL, testPassword); err != nil {
			t.Fatal(err)
		}
		library, err := p.Library(context.Background())
		if err != nil || len(library.Albums) != c.want {
			t.Errorf("%s: %d albums, %v; want %d", name, len(library.Albums), err, c.want)
		}
		server.Close()
	}
}
