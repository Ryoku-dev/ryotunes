package look

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/op"
	"gioui.org/op/clip"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
)

func TestTheKeptHatchDrawsAsTheKitsDoes(t *testing.T) {
	size := image.Pt(96, 64)
	window, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Skip(err)
	}
	defer window.Release()
	ink := color.NRGBA{R: 255, G: 255, B: 255, A: 120}
	draw := func(plate func(*op.Ops, clip.PathSpec)) *image.RGBA {
		var ops op.Ops
		plate(&ops, clip.Rect(image.Rectangle{Max: size}).Path())
		picture := image.NewRGBA(image.Rectangle{Max: size})
		if err := window.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		if err := window.Screenshot(picture); err != nil {
			t.Fatal(err)
		}
		return picture
	}
	want := draw(func(ops *op.Ops, area clip.PathSpec) {
		kit.Hatch(ops, area, image.Rectangle{Max: size}, 8, 1, ink)
	})
	got := draw(func(ops *op.Ops, area clip.PathSpec) { hatch(ops, area, size, 8, 1, ink) })
	worst, drawn := 0, 0
	for i := range want.Pix {
		worst = max(worst, int(want.Pix[i])-int(got.Pix[i]), int(got.Pix[i])-int(want.Pix[i]))
		if want.Pix[i] != 0 {
			drawn++
		}
	}
	if drawn == 0 || worst > 8 {
		t.Fatalf("kit drew %d values, worst difference %d", drawn, worst)
	}
}
