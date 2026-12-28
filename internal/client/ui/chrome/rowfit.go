package chrome

import (
	"image"
	"sort"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"github.com/go-text/typesetting/segmenter"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

// reportPart, when a test sets it, receives the box of every part a side bar line
// places, in the line's own pixels. The program leaves it nil.
var reportPart func(row *treeRow, kind, text string, box image.Rectangle)

func part(row *treeRow, kind, text string, box image.Rectangle) {
	if reportPart != nil {
		reportPart(row, kind, text, box)
	}
}

// partAt is part for something w by h at x with its middle on centre.
func partAt(row *treeRow, kind, text string, x, centre, w, h int) {
	part(row, kind, text, image.Rect(x, centre-h/2, x+w, centre-h/2+h))
}

func (r recorded) report(row *treeRow, kind, text string, x, centre int) {
	if r.size.X > 0 {
		partAt(row, kind, text, x, centre, r.size.X, r.size.Y)
	}
}

// wide is how wide w asks to be with room to spare.
func wide(gtx layout.Context, w layout.Widget) int {
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
	return record(gtx, w).size.X
}

// cutLine reports whether line has to elide value to hold it in width.
func cutLine(gtx layout.Context, th *look.Theme, style kitStyle, value string, width int) bool {
	return wide(gtx, func(gtx layout.Context) layout.Dimensions {
		return kit.Label{Style: style, MaxLines: 1}.Layout(gtx, th.Theme, value)
	}) > width
}

// cutCaps is the longest run of whole clusters of value that fits width as spaced
// capitals with "…" after it; the caps have no truncator of their own.
func cutCaps(gtx layout.Context, th *look.Theme, style kitStyle, tracking float32, value string, width int) string {
	var clusters segmenter.Segmenter
	if clusters.InitWithString(value) != nil {
		return "…"
	}
	cuts := []string{"…"}
	for it := clusters.GraphemeIterator(); it.Next(); {
		g := it.Grapheme()
		cuts = append(cuts, strings.TrimRight(value[:g.OffsetInBytes+g.LengthInBytes], " ")+"…")
	}
	n := sort.Search(len(cuts), func(i int) bool {
		return wide(gtx, look.CapsLabel(th, style, th.R.Fg, tracking, cuts[i])) > width
	})
	return cuts[max(n-1, 0)]
}

// show is at for words that may be cut: full, when given, is their hover text.
func (r recorded) show(gtx layout.Context, e *env.Env, row *treeRow, tip *look.Tip, full string, x, centre int) {
	if full == "" || r.size.X <= 0 {
		r.at(gtx, x, centre)
		return
	}
	part(row, "tip", full, image.Rectangle{})
	offset := op.Offset(image.Pt(x, centre-r.size.Y/2)).Push(gtx.Ops)
	tip.Layout(gtx, e.Th, e.Overlays, full, func(gtx layout.Context) layout.Dimensions {
		r.call.Add(gtx.Ops)
		return layout.Dimensions{Size: r.size}
	})
	offset.Pop()
}

// hover is full when the words are cut, else no hover text.
func hover(cut bool, full string) string {
	if cut {
		return full
	}
	return ""
}
