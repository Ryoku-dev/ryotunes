package look

import (
	"image"
	"testing"

	"gioui.org/op"
	"gioui.org/op/clip"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/spatial"
)

func TestAShapeIsBuiltOncePerKeyAndTheStoreIsBounded(t *testing.T) {
	built := 0
	keep := func(width int) clip.PathSpec {
		rect := clip.RRect{Rect: image.Rect(0, 0, width, 10), NW: 2}
		return Keep(rect, func(o *op.Ops) clip.PathSpec { built++; return rect.Path(o) })
	}
	clear(kept)
	first := keep(10)
	if keep(10) != first || built != 1 {
		t.Fatalf("built %d times for one key", built)
	}
	if keep(11) == first || built != 2 {
		t.Fatal("another size got the same shape")
	}
	for width := range 2 * keptLimit {
		keep(width)
	}
	if len(kept) > keptLimit {
		t.Fatalf("%d shapes kept, limit %d", len(kept), keptLimit)
	}
}

func TestACornersKeyFollowsItsTurnsAndIsCheap(t *testing.T) {
	corner := func(y float64) Corner {
		turn := []spatial.Segment{{Op: spatial.OpQuad, Points: [3]spatial.Point{{X: 1, Y: y}}}}
		return Corner{Square: image.Rect(0, 0, 8, 8), width: 1, outer: turn, inner: turn}
	}
	if corner(1).key(false) != corner(1).key(false) {
		t.Fatal("the same corner got two keys")
	}
	if corner(1).key(false) == corner(2).key(false) || corner(1).key(false) == corner(1).key(true) {
		t.Fatal("different shapes share a key")
	}
	kept := corner(3)
	kept.Line()
	if allocs := testing.AllocsPerRun(100, func() { kept.Line() }); allocs > 2 {
		t.Fatalf("a kept corner costs %v allocations", allocs)
	}
}
