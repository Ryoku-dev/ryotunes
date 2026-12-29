package look

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/tokens"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

// The stage's node geometry, in dp: a resting source's half-diagonal, how
// much a hovered source grows, the selection ring's stand-off and the rim.
const (
	spatialNodeRadius unit.Dp = 7
	spatialNodeGrow           = .3
	spatialNodeRing   unit.Dp = 4
	spatialRim        unit.Dp = 1.5
)

// spatialChaseEpsilon is the stage fraction (about a fifth of a pixel on a
// wide map) at which a key move counts as landed.
const spatialChaseEpsilon = .002

// SpatialMapResult reports edits from the stage map.
type SpatialMapResult struct {
	Changed, Dragging, Released bool
}

// SpatialMap owns the 2D stage instrument: equal-power pan left and right,
// depth in front of and behind the listener, the listener fixed at the centre
// of the floor and the source placed around them. When the stage is split,
// low, mid and high each carry a source and the map edits the selected one.
//
// It is drawn as the response graph is: an instrument card (EQCard) with a
// faint engraved floor, a vein cross through the listener and the fixed
// listener mark. The source is a sharp diamond in Lithic, a dot in the round
// styles: filled sel with its registers around it while the spatial stage is
// on, a hollow fg3 mark while bypassed. A pointer pressing anywhere on the
// floor holds the source exactly under it (R2); the keys glide it through
// anim.Chase without overshoot. At rest it asks for no frame.
type SpatialMap struct {
	tag struct{}

	hovered    bool
	active     bool
	pointerID  pointer.ID
	keyEditing bool

	hover, press anim.Tween
	bypass       anim.Tween
	ready        bool
	hoverReady   bool

	chaseX, chaseDepth anim.Chase
	chaseReady         bool
	following          bool
	chasing            bool
	targetBand         model.SpatialBand
	display            model.Spatial
}

// FormatPan writes a pan position as the stage reads it: "Center", "L 35",
// "R 35".
func FormatPan(x float64) string {
	if math.Abs(x) < .005 {
		return i18n.T("Center")
	}
	if x < 0 {
		return i18n.Tf("L %.0f", math.Round(-x*100))
	}
	return i18n.Tf("R %.0f", math.Round(x*100))
}

// FormatDepth writes how far in front of or behind the listener a source
// sits, two decimals.
func FormatDepth(depth float64) string {
	if math.Abs(depth) < .005 {
		return i18n.T("At listener")
	}
	if depth < 0 {
		return i18n.Tf("%.2f behind", -depth)
	}
	return i18n.Tf("%.2f front", depth)
}

// SpatialBandLabel names a stage band in a notice or a bubble.
func SpatialBandLabel(band model.SpatialBand) string {
	switch band {
	case model.BandLow:
		return i18n.T("Low\u0004band")
	case model.BandMid:
		return i18n.T("Mid\u0004band")
	case model.BandHigh:
		return i18n.T("High\u0004band")
	default:
		return ""
	}
}

func spatialPlotBounds(gtx layout.Context, size image.Point) image.Rectangle {
	left, right := gtx.Dp(76), gtx.Dp(13)
	top, bottom := gtx.Dp(16), gtx.Dp(30)
	avail := image.Rect(left, top, max(left+1, size.X-right), max(top+1, size.Y-bottom))
	side := min(avail.Dx(), avail.Dy())
	x0 := avail.Min.X + (avail.Dx()-side)/2
	y0 := avail.Min.Y + (avail.Dy()-side)/2
	return image.Rect(x0, y0, x0+side, y0+side)
}

// spatialMapSize is the square card that holds a circular stage of this height.
func spatialMapSize(gtx layout.Context, height unit.Dp) image.Point {
	side := gtx.Dp(height)
	if gtx.Constraints.Max.X > 0 {
		side = min(side, gtx.Constraints.Max.X)
	}
	if gtx.Constraints.Max.Y > 0 {
		side = min(side, gtx.Constraints.Max.Y)
	}
	return gtx.Constraints.Constrain(image.Pt(side, side))
}

func spatialPoint(point model.SpatialPoint, bounds image.Rectangle) f32.Point {
	x := (point.X - model.SpatialMinX) / (model.SpatialMaxX - model.SpatialMinX)
	depth := (point.Depth - model.SpatialMinDepth) / (model.SpatialMaxDepth - model.SpatialMinDepth)
	return f32.Pt(
		float32(bounds.Min.X)+float32(x)*float32(bounds.Dx()),
		float32(bounds.Max.Y)-float32(depth)*float32(bounds.Dy()),
	)
}

func spatialListener(bounds image.Rectangle) f32.Point {
	return f32.Pt(
		float32(bounds.Min.X)+float32(bounds.Dx())/2,
		float32(bounds.Min.Y)+float32(bounds.Dy())/2,
	)
}

func spatialBand(stage model.Spatial, selected model.SpatialBand) model.SpatialBand {
	if !stage.Split {
		return model.BandMix
	}
	switch selected {
	case model.BandLow, model.BandMid, model.BandHigh:
		return selected
	default:
		return model.BandLow
	}
}

// drawSpatialGrid engraves the floor as the charts engrave their plot: a
// faint line wash at every half step and two faint rings of reach around the
// listener, the centre cross a vein.
func drawSpatialGrid(gtx layout.Context, th *Theme, bounds image.Rectangle) {
	hair := max(1, gtx.Dp(unit.Dp(tokens.SizeHairline)))
	line := th.R.Line()
	for _, depth := range []float64{-.5, .5} {
		y := bounds.Min.Y + int(math.Round((1-depth)/2*float64(bounds.Dy())))
		paint.FillShape(gtx.Ops, line, clip.Rect(image.Rect(bounds.Min.X, y, bounds.Max.X, y+hair)).Op())
	}
	for _, x := range []float64{-.5, .5} {
		px := bounds.Min.X + int(math.Round((x+1)/2*float64(bounds.Dx())))
		paint.FillShape(gtx.Ops, line, clip.Rect(image.Rect(px, bounds.Min.Y, px+hair, bounds.Max.Y)).Op())
	}
	center := spatialListener(bounds)
	for _, reach := range []float32{.5, 1} {
		ring := make([]f32.Point, 73)
		for index := range ring {
			angle := float64(index) / 72 * 2 * math.Pi
			ring[index] = f32.Pt(
				center.X+float32(math.Cos(angle))*float32(bounds.Dx())/2*reach,
				center.Y+float32(math.Sin(angle))*float32(bounds.Dy())/2*reach,
			)
		}
		strokePolyline(gtx.Ops, ring, float32(hair), line)
	}
	midX, midY := int(center.X), int(center.Y)
	paint.FillShape(gtx.Ops, th.R.Vein, clip.Rect(image.Rect(midX, bounds.Min.Y, midX+hair, bounds.Max.Y)).Op())
	paint.FillShape(gtx.Ops, th.R.Vein, clip.Rect(image.Rect(bounds.Min.X, midY, bounds.Max.X, midY+hair)).Op())
}

// drawSpatialLabels sets the floor's scales in the smallest mono, fg3: left,
// centre and right under the stage, front and behind at its left.
func drawSpatialLabels(gtx layout.Context, th *Theme, bounds image.Rectangle) {
	hair := max(1, gtx.Dp(unit.Dp(tokens.SizeHairline)))
	tick := max(1, gtx.Dp(unit.Dp(tokens.SizeChartTick)))
	ticks := []struct {
		label string
		x     int
		align text.Alignment
	}{
		{"L", bounds.Min.X, text.Start},
		{"C", bounds.Min.X + bounds.Dx()/2, text.Middle},
		{"R", bounds.Max.X, text.End},
	}
	for _, item := range ticks {
		paint.FillShape(gtx.Ops, th.R.Vein, clip.Rect(image.Rect(item.x, bounds.Max.Y, item.x+hair, bounds.Max.Y+tick)).Op())
		width := gtx.Dp(40)
		labelX := item.x - width/2
		if item.align == text.Start {
			labelX = item.x
		} else if item.align == text.End {
			labelX = item.x - width
		}
		labelGTX := gtx
		labelGTX.Constraints.Min = image.Pt(width, 0)
		labelGTX.Constraints.Max = image.Pt(width, gtx.Dp(18))
		offset := op.Offset(image.Pt(labelX, bounds.Max.Y+tick+gtx.Dp(3))).Push(gtx.Ops)
		kit.Label{Style: th.NumSm(), Color: th.R.Fg3, MaxLines: 1, Align: item.align}.Layout(labelGTX, th.Theme, item.label)
		offset.Pop()
	}
	axisWidth := gtx.Dp(70)
	axisX := bounds.Min.X - axisWidth - gtx.Dp(4)
	farGTX := gtx
	farGTX.Constraints.Min = image.Pt(axisWidth, 0)
	farGTX.Constraints.Max = image.Pt(axisWidth, gtx.Dp(16))
	offset := op.Offset(image.Pt(axisX, bounds.Min.Y)).Push(gtx.Ops)
	kit.Label{Style: th.NumSm(), Color: th.R.Fg3, MaxLines: 1, Align: text.End}.Layout(farGTX, th.Theme, i18n.T("In front"))
	offset.Pop()
	nearGTX := farGTX
	offset = op.Offset(image.Pt(axisX, bounds.Max.Y-gtx.Dp(16))).Push(gtx.Ops)
	kit.Label{Style: th.NumSm(), Color: th.R.Fg3, MaxLines: 1, Align: text.End}.Layout(nearGTX, th.Theme, i18n.T("Behind"))
	offset.Pop()
}

func spatialRound(value float64) float64 {
	rounded := math.Round(value*1000) / 1000
	if rounded == 0 {
		return 0
	}
	return rounded
}

func (m *SpatialMap) applyPointer(stage *model.Spatial, band model.SpatialBand, bounds image.Rectangle, position f32.Point) {
	fx := float64(position.X-float32(bounds.Min.X)) / float64(max(1, bounds.Dx()))
	fd := float64(position.Y-float32(bounds.Min.Y)) / float64(max(1, bounds.Dy()))
	x := spatialRound((min(max(fx, 0), 1)*2 - 1))
	depth := spatialRound(1 - 2*min(max(fd, 0), 1))
	point := model.SpatialPoint{
		X:     min(max(x, model.SpatialMinX), model.SpatialMaxX),
		Depth: min(max(depth, model.SpatialMinDepth), model.SpatialMaxDepth),
	}
	stage.SetPoint(band, point)
	stage.Preset = ""
}

// displayed is the placement as the map shows it this frame: a source the
// keys step glides to its value through anim.Chase and keeps gliding after
// the key is let go until it lands; a source the pointer holds stands
// exactly under it (R2), and any other change stands at once. It returns the
// placement itself when nothing chases, so a map at rest copies nothing.
func (m *SpatialMap) displayed(gtx layout.Context, stage model.Spatial, band model.SpatialBand) model.Spatial {
	m.chasing = false
	point := stage.Point(band)
	if band != m.targetBand {
		m.targetBand = band
		m.chaseReady = false
		m.following = false
	}
	x, depth := float32(point.X), float32(point.Depth)
	m.chaseX.Epsilon, m.chaseDepth.Epsilon = spatialChaseEpsilon, spatialChaseEpsilon
	if m.keyEditing {
		m.following = true
	}
	if !m.chaseReady || !m.following || m.active {
		m.chaseX.Snap(x)
		m.chaseDepth.Snap(depth)
		m.chaseReady = true
		m.following = m.keyEditing && !m.active
		return stage
	}
	m.chaseX.Set(x)
	m.chaseDepth.Set(depth)
	shownX, shownDepth := m.chaseX.Value(gtx), m.chaseDepth.Value(gtx)
	if shownX == x && shownDepth == depth {
		m.following = m.keyEditing
		return stage
	}
	m.display = stage
	m.display.SetPoint(band, model.SpatialPoint{X: float64(shownX), Depth: float64(shownDepth)})
	m.chasing = true
	return m.display
}

func (m *SpatialMap) updatePointer(gtx layout.Context, stage *model.Spatial, band model.SpatialBand, bounds image.Rectangle, result *SpatialMapResult) {
	filter := pointer.Filter{
		Target: &m.tag,
		Kinds:  pointer.Enter | pointer.Leave | pointer.Move | pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
	}
	for {
		raw, ok := gtx.Event(filter)
		if !ok {
			break
		}
		value := raw.(pointer.Event)
		switch value.Kind {
		case pointer.Enter, pointer.Move:
			m.hovered = value.Position.Round().In(bounds)
		case pointer.Leave:
			if !m.active {
				m.hovered = false
			}
		case pointer.Press:
			if !value.Buttons.Contain(pointer.ButtonPrimary) {
				continue
			}
			gtx.Execute(key.FocusCmd{Tag: &m.tag})
			if !value.Position.Round().In(bounds) {
				continue
			}
			m.active, m.pointerID, m.hovered = true, value.PointerID, true
			m.applyPointer(stage, band, bounds, value.Position)
			result.Changed, result.Dragging = true, true
			gtx.Execute(pointer.GrabCmd{Tag: &m.tag, ID: value.PointerID})
		case pointer.Drag:
			if m.active && value.PointerID == m.pointerID {
				m.applyPointer(stage, band, bounds, value.Position)
				result.Changed, result.Dragging = true, true
			}
		case pointer.Release:
			if m.active && value.PointerID == m.pointerID {
				m.applyPointer(stage, band, bounds, value.Position)
				m.active = false
				m.hovered = value.Position.Round().In(bounds)
				result.Changed, result.Released = true, true
			}
		case pointer.Cancel:
			if m.active && value.PointerID == m.pointerID {
				m.active = false
				m.hovered = false
				result.Released = true
			}
		}
	}
}

func (m *SpatialMap) updateKeys(gtx layout.Context, stage *model.Spatial, band model.SpatialBand, result *SpatialMapResult) {
	filters := []event.Filter{
		key.FocusFilter{Target: &m.tag},
		key.Filter{Focus: &m.tag, Name: key.NameLeftArrow, Optional: key.ModShift},
		key.Filter{Focus: &m.tag, Name: key.NameRightArrow, Optional: key.ModShift},
		key.Filter{Focus: &m.tag, Name: key.NameUpArrow, Optional: key.ModShift},
		key.Filter{Focus: &m.tag, Name: key.NameDownArrow, Optional: key.ModShift},
		key.Filter{Focus: &m.tag, Name: key.NameHome},
	}
	for {
		raw, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		value, ok := raw.(key.Event)
		if !ok {
			continue
		}
		if value.State == key.Release {
			if m.keyEditing {
				m.keyEditing = false
				result.Released = true
			}
			continue
		}
		if value.State != key.Press {
			continue
		}
		step := .1
		if value.Modifiers.Contain(key.ModShift) {
			step = .02
		}
		point := stage.Point(band)
		switch value.Name {
		case key.NameLeftArrow:
			point.X -= step
		case key.NameRightArrow:
			point.X += step
		case key.NameUpArrow:
			point.Depth += step
		case key.NameDownArrow:
			point.Depth -= step
		case key.NameHome:
			point = model.SpatialPoint{X: 0, Depth: 0}
		default:
			continue
		}
		point.X = spatialRound(min(max(point.X, model.SpatialMinX), model.SpatialMaxX))
		point.Depth = spatialRound(min(max(point.Depth, model.SpatialMinDepth), model.SpatialMaxDepth))
		stage.SetPoint(band, point)
		stage.Preset = ""
		m.keyEditing = true
		result.Changed, result.Dragging = true, true
	}
}

func (m *SpatialMap) motion(gtx layout.Context, th *Theme) (hover, press float32) {
	on := m.hovered || m.active
	m.hover.Ease, m.press.Ease = th.Ease, th.Ease
	if !m.hoverReady {
		m.hover.Set(gtx, 0)
		m.press.Set(gtx, 0)
		m.hoverReady = true
	}
	m.hover.Set(gtx, boolValue(on))
	m.press.Set(gtx, boolValue(m.active))
	m.hover.Duration = th.Motion.Move
	if on {
		m.hover.Duration = th.Motion.Quick
	}
	m.press.Duration = th.Motion.Press
	return m.hover.Value(gtx), m.press.Value(gtx)
}

func drawSpatialBandLabel(gtx layout.Context, th *Theme, label string, point f32.Point, bounds image.Rectangle, radius float32, ink color.NRGBA) {
	if label == "" {
		return
	}
	width := gtx.Dp(30)
	height := gtx.Dp(14)
	gap := float32(gtx.Dp(3))
	x := int(point.X + radius + gap)
	align := text.Start
	if x+width > bounds.Max.X {
		x = int(point.X-radius-gap) - width
		align = text.End
	}
	x = min(max(x, bounds.Min.X), max(bounds.Min.X, bounds.Max.X-width))
	y := min(max(int(point.Y)-height/2, bounds.Min.Y), max(bounds.Min.Y, bounds.Max.Y-height))
	labelGTX := gtx
	labelGTX.Constraints.Min = image.Pt(width, 0)
	labelGTX.Constraints.Max = image.Pt(width, height)
	offset := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	kit.Label{Style: th.NumSm(), Color: ink, MaxLines: 1, Align: align}.Layout(labelGTX, th.Theme, label)
	offset.Pop()
}

func (m *SpatialMap) draw(gtx layout.Context, th *Theme, stage model.Spatial, band model.SpatialBand, bounds image.Rectangle) {
	plane := eqCardPlane(th)
	drawSpatialGrid(gtx, th, bounds)

	shown := m.displayed(gtx, stage, band)
	hover, press := m.motion(gtx, th)
	active := m.bypass.Value(gtx)
	listener := spatialListener(bounds)

	// the line from the listener to the source: the reach of the stage
	lineInk := palette.Mix(palette.WithAlpha(th.R.Fg3, .35), palette.WithAlpha(th.R.GuideLit(), .7), active)
	hair := max(1, gtx.Dp(unit.Dp(tokens.SizeHairline)))
	if stage.Split {
		for _, item := range []model.SpatialBand{model.BandLow, model.BandMid, model.BandHigh} {
			if item == band {
				continue
			}
			point := spatialPoint(shown.Point(item), bounds)
			strokePolyline(gtx.Ops, []f32.Point{listener, point}, float32(max(1, gtx.Dp(1))), palette.WithAlpha(th.R.Fg3, .45))
		}
	}
	point := spatialPoint(shown.Point(band), bounds)
	strokePolyline(gtx.Ops, []f32.Point{listener, point}, float32(max(1, gtx.Dp(1))), lineInk)

	// the fixed listener mark at the centre of the floor
	listenerRadius := float32(gtx.Dp(4))
	drawNode(gtx.Ops, th, listener, listenerRadius*1.9, color.NRGBA{}, th.R.Vein, float32(hair), true)
	drawNode(gtx.Ops, th, listener, listenerRadius, th.R.Fg2, color.NRGBA{}, 0, false)

	// guides under the pointer, to both scales
	if hover > 0 {
		point := spatialPoint(shown.Point(band), bounds)
		guide := palette.WithAlpha(th.R.GuideLit(), hover)
		x, y := int(point.X+.5), int(point.Y+.5)
		paint.FillShape(gtx.Ops, guide, clip.Rect(image.Rect(bounds.Min.X, y, bounds.Max.X, y+hair)).Op())
		paint.FillShape(gtx.Ops, guide, clip.Rect(image.Rect(x, bounds.Min.Y, x+hair, bounds.Max.Y)).Op())
	}

	rim := float32(gtx.Dp(spatialRim))
	if rim <= 0 {
		rim = 1
	}
	radius := float32(gtx.Dp(spatialNodeRadius))
	if stage.Split {
		for _, item := range []model.SpatialBand{model.BandMid, model.BandHigh, model.BandLow} {
			if item == band {
				continue
			}
			point := spatialPoint(shown.Point(item), bounds)
			ink := th.R.Fg2
			if active <= .5 {
				ink = palette.WithAlpha(th.R.Fg3, .75)
				drawNode(gtx.Ops, th, point, radius, plane, ink, rim, false)
			} else {
				drawNode(gtx.Ops, th, point, radius, ink, color.NRGBA{}, 0, false)
			}
			drawSpatialBandLabel(gtx, th, SpatialBandLabel(item), point, bounds, radius, ink)
		}
	}
	point = spatialPoint(shown.Point(band), bounds)
	selectedRadius := radius * (1 + spatialNodeGrow*hover) * (1 - .08*press)
	if active > .5 {
		ring := selectedRadius + float32(gtx.Dp(spatialNodeRing))
		drawNode(gtx.Ops, th, point, ring, color.NRGBA{}, palette.WithAlpha(th.R.GuideLit(), .55), rim, true)
		drawNode(gtx.Ops, th, point, selectedRadius+rim, plane, color.NRGBA{}, 0, false)
		drawNode(gtx.Ops, th, point, selectedRadius, palette.Mix(th.R.Sel, th.R.Fg, tokens.AlphaHoverFill*hover), color.NRGBA{}, 0, false)
	} else {
		drawNode(gtx.Ops, th, point, selectedRadius, plane, th.R.Fg3, rim, false)
	}
	if stage.Split {
		ink := th.R.Fg2
		if active <= .5 {
			ink = th.R.Fg3
		}
		drawSpatialBandLabel(gtx, th, SpatialBandLabel(band), point, bounds, selectedRadius, ink)
	}
}

// Layout draws and operates the stage map. It edits only the caller's local copy.
func (m *SpatialMap) Layout(gtx layout.Context, th *Theme, stage *model.Spatial, selected *model.SpatialBand, height unit.Dp) (layout.Dimensions, SpatialMapResult) {
	size := spatialMapSize(gtx, height)
	bounds := spatialPlotBounds(gtx, size)
	if !m.ready {
		m.hovered = false
		m.bypass.Duration, m.bypass.Ease = th.Motion.Field, th.Ease
		m.bypass.Set(gtx, boolValue(stage.Enabled))
		m.ready = true
	}
	m.bypass.Duration, m.bypass.Ease = th.Motion.Field, th.Ease
	m.bypass.Set(gtx, boolValue(stage.Enabled))
	selection := model.BandMix
	if selected != nil {
		selection = *selected
	}
	band := spatialBand(*stage, selection)
	result := SpatialMapResult{}
	m.updatePointer(gtx, stage, band, bounds, &result)
	m.updateKeys(gtx, stage, band, &result)

	outer := image.Rectangle{Max: size}
	cut := gtx.Dp(th.Cut.Mid)
	area := clip.Rect(outer).Push(gtx.Ops)
	EQCard(gtx, th, outer, cut)
	m.draw(gtx, th, *stage, band, bounds)
	semantic.DescriptionOp(i18n.T("Spatial stage. Drag or use the arrow keys to place the music around the listener, left or right, in front or behind.")).Add(gtx.Ops)
	event.Op(gtx.Ops, &m.tag)
	if m.active {
		pointer.CursorGrabbing.Add(gtx.Ops)
	} else if m.hovered {
		pointer.CursorGrab.Add(gtx.Ops)
	}
	area.Pop()
	drawSpatialLabels(gtx, th, bounds)
	if gtx.Focused(&m.tag) {
		kit.FocusRing(gtx, th.Theme, outer, cut)
	}
	if m.hovered || m.active {
		shown := *stage
		if m.chasing {
			shown = m.display
		}
		point := spatialPoint(shown.Point(band), bounds)
		at := image.Pt(int(point.X+.5), int(point.Y+.5)-gtx.Dp(spatialNodeRadius))
		text := FormatPan(shown.Point(band).X) + " · " + FormatDepth(shown.Point(band).Depth)
		if label := SpatialBandLabel(band); label != "" {
			text = label + " · " + text
		}
		Bubble(gtx, th, at, text, m.hover.Value(gtx))
	}
	return layout.Dimensions{Size: size}, result
}

// SpatialPreview draws the compact 2D stage used by Sound and Settings: the
// floor centre and listener at the cross, the source on its side and depth in
// sel, fg3 while bypassed.
func SpatialPreview(gtx layout.Context, th *Theme, stage model.Spatial, height unit.Dp) layout.Dimensions {
	width := gtx.Constraints.Max.X
	if width <= 0 {
		width = gtx.Dp(180)
	}
	h := gtx.Dp(height)
	if h <= 0 {
		h = gtx.Dp(48)
	}
	side := min(width, h)
	size := gtx.Constraints.Constrain(image.Pt(side, side))
	outer := image.Rectangle{Max: size}
	area := clip.Rect(outer).Push(gtx.Ops)
	margin := gtx.Dp(5)
	avail := image.Rect(margin, margin, max(margin+1, size.X-margin), max(margin+1, size.Y-margin))
	plot := min(avail.Dx(), avail.Dy())
	bounds := image.Rect(
		avail.Min.X+(avail.Dx()-plot)/2,
		avail.Min.Y+(avail.Dy()-plot)/2,
		avail.Min.X+(avail.Dx()-plot)/2+plot,
		avail.Min.Y+(avail.Dy()-plot)/2+plot,
	)
	hair := max(1, gtx.Dp(unit.Dp(tokens.SizeHairline)))
	center := spatialListener(bounds)
	midX, midY := int(center.X), int(center.Y)
	paint.FillShape(gtx.Ops, th.R.Line(), clip.Rect(image.Rect(midX, bounds.Min.Y, midX+hair, bounds.Max.Y)).Op())
	paint.FillShape(gtx.Ops, th.R.Vein, clip.Rect(image.Rect(bounds.Min.X, midY, bounds.Max.X, midY+hair)).Op())
	ink := th.R.Sel
	if !stage.Enabled {
		ink = palette.WithAlpha(th.R.Fg3, .6)
	}
	bands := []model.SpatialBand{model.BandMix}
	if stage.Split {
		bands = []model.SpatialBand{model.BandHigh, model.BandMid, model.BandLow}
	}
	for index, band := range bands {
		point := spatialPoint(stage.Point(band), bounds)
		bandInk := ink
		if stage.Split {
			bandInk = palette.WithAlpha(ink, .5+float32(index)*.25)
		}
		strokePolyline(gtx.Ops, []f32.Point{center, point}, float32(hair), palette.WithAlpha(bandInk, .6))
		drawNode(gtx.Ops, th, point, float32(gtx.Dp(4)), bandInk, color.NRGBA{}, 0, false)
	}
	drawNode(gtx.Ops, th, center, float32(gtx.Dp(2)), th.R.Fg3, color.NRGBA{}, 0, false)
	area.Pop()
	return layout.Dimensions{Size: size}
}
