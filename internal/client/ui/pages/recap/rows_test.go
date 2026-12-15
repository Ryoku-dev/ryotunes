package recap

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"

	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

// Recap's artist and first-heard rows are Material's 56 list rows where the style groups its
// rows, as tall as the page's song rows, the slot adding the 2 between rows; the other styles
// keep their 44.
func TestShortRecapRowsAreListRowsInMaterial(t *testing.T) {
	th := look.NewTheme(palette.Signature(true), libtheme.Comfortable)
	for style, want := range map[design.Style]int{design.Material: 58, design.Lithic: 44} {
		th.Design = style
		e := &env.Env{Th: th}
		p := &Page{rows: map[string]*recapRow{}}
		gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(600, 400)}}
		if got := p.drawArtist(gtx, e, model.RecapArtist{Name: "Artist", Songs: 3}, true, true).Size.Y; got != want {
			t.Errorf("%s: an artist row = %d, want %d", style, got, want)
		}
		heard := model.RecapTrack{Track: model.Track{VideoID: "a", Title: "Song", Artists: "Artist"}, New: true}
		if got := p.drawHeard(gtx, e, heard, true, true).Size.Y; got != want {
			t.Errorf("%s: a first-heard row = %d, want %d", style, got, want)
		}
	}
}
