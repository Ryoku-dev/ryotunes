package widgets

import (
	"image"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

// A hovered card lifts above its box; neither the click around it nor a shelf's
// scroller may cut that off.
func TestAHoveredCardsLiftIsNotCutOff(t *testing.T) {
	size := image.Pt(400, 400)
	window, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Skip(err)
	}
	defer window.Release()
	e := &env.Env{Th: look.NewTheme(palette.Signature(true), libtheme.Comfortable), Overlays: new(look.Overlays)}
	items := []model.BrowseItem{{ID: "album", Kind: "album", Title: "Album"}}
	var rise int
	// settled draws w until its springs rest, and returns the picture
	settled := func(w layout.Widget) (*image.RGBA, layout.Dimensions) {
		var ops op.Ops
		var dims layout.Dimensions
		for at := range 120 {
			ops.Reset()
			gtx := layout.Context{Ops: &ops, Now: time.Unix(100, 0).Add(time.Duration(at) * 16 * time.Millisecond),
				Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: size}}
			rise = cardRise(gtx, e.Th)
			dims = w(gtx)
		}
		picture := image.NewRGBA(image.Rectangle{Max: size})
		if err := window.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		if err := window.Screenshot(picture); err != nil {
			t.Fatal(err)
		}
		return picture, dims
	}
	// top is the first row where the two pictures differ
	top := func(a, b *image.RGBA) int {
		for i := range a.Pix {
			if a.Pix[i] != b.Pix[i] {
				return i / a.Stride
			}
		}
		return -1
	}

	var card Card
	at := func(gtx layout.Context) layout.Dimensions {
		defer op.Offset(image.Pt(0, 40)).Push(gtx.Ops).Pop()
		return card.Layout(gtx, e, items[0], 176)
	}
	rest, _ := settled(at)
	card.Preview = kit.StateHover
	hovered, _ := settled(at)
	if rise == 0 {
		t.Fatal("this theme lifts no card")
	}
	if got := top(rest, hovered); got != 40-rise {
		t.Errorf("a lone card's highlight starts at %d, want %d", got, 40-rise)
	}

	var shelf Shelf
	draw := func(gtx layout.Context) layout.Dimensions { return shelf.Layout(gtx, e, "Albums", items, nil) }
	rest, whole := settled(draw)
	shelf.card(items[0]).Preview = kit.StateHover
	hovered, _ = settled(draw)
	// a card of the shelf's own size, to find where the shelf's card rests
	_, small := settled(func(gtx layout.Context) layout.Dimensions { return new(Card).Layout(gtx, e, items[0], cardSize(e)) })
	cardTop := whole.Size.Y - small.Size.Y
	if got := top(rest, hovered); got != cardTop-rise {
		t.Errorf("a shelf card's highlight starts at %d, want %d", got, cardTop-rise)
	}
}
