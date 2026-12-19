package artist

import (
	"image"
	"slices"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

// The Spotify shelves must survive the page's rank filter, keep their order
// and keep their names; the YouTube shelves keep theirs too.
func TestSectionRankKeepsTheArtistShelves(t *testing.T) {
	titles := []string{"Albums", "Singles and EPs", "Compilations", "Appears on", "Featured on", "Fans also like"}
	for i, title := range titles {
		rank := sectionRank(title)
		if rank >= 7 {
			t.Fatalf("%q is filtered out of the page (rank %d)", title, rank)
		}
		if i > 0 && rank <= sectionRank(titles[i-1]) {
			t.Fatalf("%q does not sort after %q", title, titles[i-1])
		}
		if got := sectionTitle(title); got != title {
			t.Fatalf("sectionTitle(%q) = %q", title, got)
		}
	}
	if sectionRank("Videos") <= sectionRank("Singles") || sectionRank("Videos") >= sectionRank("Featured on") {
		t.Fatal("Videos lost its place between Singles and Featured on")
	}
	if sectionRank("Latest mixes") < 7 {
		t.Fatal("an unknown shelf should stay filtered out")
	}
}

// SoundCloud and local artists have no public web page, so the overflow
// must not offer Copy artist link for them; the other providers keep it.
func TestMoreMenuOffersCopyOnlyWithALink(t *testing.T) {
	theme := look.NewTheme(palette.Signature(true), libtheme.Comfortable)
	theme.Class = look.Expanded
	e := &env.Env{Th: theme}
	for _, test := range []struct {
		id   string
		want bool
	}{
		{"UCabc123", true},
		{"spotify:artist:abc", true},
		{"tidal:artist:123", true},
		{"sc:user:123", false},
		{"LOCALARTIST:Someone", false},
	} {
		p := &Page{route: env.Route{ID: test.id}, page: model.ArtistPage{ChannelID: test.id}}
		gtx := layout.Context{
			Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(600, 900)},
		}
		p.layoutMore(e)(gtx)
		if got := slices.Contains(p.moreCommands, artistMoreCopy); got != test.want {
			t.Fatalf("artist %s: copy row present = %v, want %v", test.id, got, test.want)
		}
	}
}
