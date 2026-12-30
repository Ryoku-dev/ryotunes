package chrome

import (
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"image"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

// The sidebar outside Lithic, as the Hub's NavRow draws it: an icon and a
// name in the style's navigation row, a folder's chevron at the end, and no
// numerals, leaders, guides or glosses. A collection is a two-line row with
// its cover.

// plainCoverInset is a cover's distance from its row's edges, in dp.
const plainCoverInset unit.Dp = 8

// plainIndent is a step into a library folder.
const plainIndent unit.Dp = 16

// markRect is where the selection stands in a line top pixels down and height
// tall: the whole line, or Material's indicator round the rail's icon.
func (m treeMetrics) markRect(gtx layout.Context, th *look.Theme, top, height int) image.Rectangle {
	line := image.Rect(0, top, m.width, top+height)
	size := &th.Spec().Size
	if m.rail < .5 || size.RailMarkWidth <= 0 {
		return line
	}
	wide, tall := gtx.Dp(unit.Dp(size.RailMarkWidth)), gtx.Dp(unit.Dp(size.RailMarkHeight))
	left := (m.width - wide) / 2
	return image.Rect(left, top+gtx.Dp(4), left+wide, top+gtx.Dp(4)+tall)
}

// navBar draws the accent bar a style stands at its selected line's start.
func navBar(gtx layout.Context, th *look.Theme, line image.Rectangle, alpha float32) {
	wide := gtx.Dp(unit.Dp(th.Spec().Size.NavBar))
	if wide <= 0 || alpha <= 0 || line.Empty() {
		return
	}
	tall := min(line.Dy(), gtx.Dp(16))
	top := line.Min.Y + (line.Dy()-tall)/2
	fade := paint.PushOpacity(gtx.Ops, min(alpha, 1))
	look.FillPart(gtx, th, image.Rect(line.Min.X, top, line.Min.X+wide, top+tall), 0, float32(wide), th.R.Sel)
	fade.Pop()
}

// navLabel is a navigation row's type: the label, unless the style sets
// labels bold.
func navLabel(th *look.Theme) kitStyle {
	if th.T.Label.Face.Weight > th.T.Title.Face.Weight || th.T.Label.Face.Weight >= bold(th.T.Label).Face.Weight {
		return th.T.Row
	}
	return th.T.Label
}

// plainLine draws one navigation line into the row's clip, the selection
// already under it.
func (sidebar *Sidebar) plainLine(gtx layout.Context, e *env.Env, row *treeRow, m treeMetrics, entry treeNumbered) {
	th := e.Th
	size := gtx.Constraints.Max
	spec := th.Spec()
	body := func(gtx layout.Context) layout.Dimensions {
		return row.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			row.update(gtx, th, entry.selected)
			part(row, "row", "", image.Rectangle{Max: size})
			mark := m.markRect(gtx, th, 0, size.Y)
			look.FillPart(gtx, th, mark, 0, spec.Corner.Nav, row.wash.Ink(th))
			lit := max(row.sel, boolFloat(entry.holds))
			ink := mixInk(th.R.Paint(spec.Paint.NavInk), th.R.Paint(spec.Paint.NavInk), th.R.Paint(spec.Paint.NavOnInk), 0, row.sel)
			icon := entry.icon
			if lit > 0 {
				icon = look.Filled(icon)
			}
			iconSize := gtx.Dp(unit.Dp(spec.Size.NavIcon))
			centre := size.Y / 2
			if m.labels > 0 {
				opacity := paint.PushOpacity(gtx.Ops, m.labels)
				inset := gtx.Dp(unit.Dp(spec.Size.NavInset))
				glyph(gtx, th, icon, ink, iconSize, inset+iconSize/2, centre, 0, 1)
				partAt(row, "icon", "", inset, centre, iconSize, iconSize)
				right := size.X - inset
				if entry.folder {
					chevron := gtx.Dp(20)
					glyph(gtx, th, look.Icon.ChevronDown, ink, chevron, right-chevron/2, centre, row.chevron.Angle(gtx, th, entry.open)*2, 1)
					partAt(row, "chevron", "", right-chevron, centre, chevron, chevron)
					right -= chevron + gtx.Dp(4)
				}
				x := inset + iconSize + gtx.Dp(unit.Dp(spec.Size.NavGap))
				style := navLabel(th)
				if entry.holds {
					style = bold(style)
				}
				word := i18n.Word(entry.name)
				if entry.trailing != "" {
					count := line(gtx, th, th.T.Detail, ink, entry.trailing, right)
					// the count gives way before the name is cut
					if !cutLine(gtx, th, style, word, right-count.size.X-gtx.Dp(8)-x) {
						count.at(gtx, right-count.size.X, centre)
						count.report(row, "count", entry.trailing, right-count.size.X, centre)
						right -= count.size.X + gtx.Dp(8)
					}
				}
				words := line(gtx, th, style, ink, word, right-x)
				words.show(gtx, e, row, &row.tip, hover(cutLine(gtx, th, style, word, right-x), word), x, centre)
				words.report(row, "name", word, x, centre)
				opacity.Pop()
			}
			if m.tiles > 0 {
				opacity := paint.PushOpacity(gtx.Ops, m.tiles)
				glyph(gtx, th, icon, ink, iconSize, size.X/2, (mark.Min.Y+mark.Max.Y)/2, 0, 1)
				partAt(row, "icon", "", (size.X-iconSize)/2, (mark.Min.Y+mark.Max.Y)/2, iconSize, iconSize)
				if spec.Size.RailMarkWidth > 0 {
					railInk := mixInk(th.R.Paint(spec.Paint.NavInk), th.R.Fg, th.R.Paint(spec.Paint.RailOnLabel), row.hover, row.sel)
					name := i18n.Word(entry.name)
					// a rail is too narrow for "New playlist"; the tip has it in full
					if first, _, more := strings.Cut(name, " "); more && cutLine(gtx, th, th.T.Caption, name, size.X) {
						name = first + "…"
					}
					if reportPart != nil {
						w := record(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Max.X = 1 << 20
							return kit.Label{Style: th.T.Caption, MaxLines: 1}.Layout(gtx, th.Theme, name)
						}).size.X
						partAt(row, "name", name, (size.X-min(w, size.X))/2, mark.Max.Y+gtx.Dp(4)+gtx.Sp(th.T.Caption.Line)/2, min(w, size.X), gtx.Sp(th.T.Caption.Line))
					}
					record(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints = layout.Exact(image.Pt(size.X, gtx.Sp(th.T.Caption.Line)))
						return kit.Label{Style: th.T.Caption, Color: railInk, MaxLines: 1, Align: text.Middle}.Layout(gtx, th.Theme, name)
					}).at(gtx, 0, mark.Max.Y+gtx.Dp(4)+gtx.Sp(th.T.Caption.Line)/2)
				}
				if entry.flake {
					dot := gtx.Dp(6)
					at := image.Pt(size.X/2+iconSize/2, (mark.Min.Y+mark.Max.Y)/2-iconSize/2)
					look.FillPart(gtx, th, image.Rectangle{Min: at, Max: at.Add(image.Pt(dot, dot))}, 0, spec.Corner.Badge, th.R.Sel)
				}
				opacity.Pop()
			}
			return layout.Dimensions{Size: size}
		})
	}
	if m.rail >= .999 {
		row.tip.Layout(gtx, th, e.Overlays, i18n.Word(entry.name), body)
		return
	}
	body(gtx)
}

// plainEntry wraps a line in its folder's entrance.
func plainEntry(gtx layout.Context, slide int, alpha float32, w func(gtx layout.Context)) {
	opacity := paint.PushOpacity(gtx.Ops, alpha)
	shift := op.Offset(image.Pt(slide, 0)).Push(gtx.Ops)
	w(gtx)
	shift.Pop()
	opacity.Pop()
}
