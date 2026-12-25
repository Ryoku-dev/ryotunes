package look

import (
	"fmt"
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
// near to far, the listener fixed at the foot of the stage and the source
// placed around it.
//
// It is drawn as the response graph is: an instrument card (EQCard) with a
// faint engraved floor, a vein centre line and the fixed listener mark. The
// source is a sharp diamond in Lithic, a dot in the round styles: filled sel
// with its registers around it while the spatial stage is on, a hollow fg3
// mark while bypassed. A pointer pressing anywhere on the floor holds the
// source exactly under it (R2); the keys glide it through anim.Chase without
// overshoot. At rest it asks for no frame.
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

	chaseX, chaseDist anim.Chase
	chaseReady        bool
	following         bool
	chasing           bool
	display           model.Spatial
}

// FormatPan writes a pan position as the stage reads it: "Center", "L 35",
// "R 35".
func FormatPan(x float64) string {
	if math.Abs(x) < .005 {
		return "Center"
	}
	if x < 0 {
		return fmt.Sprintf("L %.0f", math.Round(-x*100))
	}
	return fmt.Sprintf("R %.0f", math.Round(x*100))
}

// FormatDistance writes how far back the source sits, two decimals.
func FormatDistance(distance float64) string {
	return fmt.Sprintf("%.2f", distance)
}

func spatialPlotBounds(gtx layout.Context, size image.Point) image.Rectangle {
	left, right := gtx.Dp(38), gtx.Dp(13)
	top, bottom := gtx.Dp(16), gtx.Dp(30)
	return image.Rect(left, top, max(left+1, size.X-right), max(top+1, size.Y-bottom))
}

func spatialPoint(stage model.Spatial, bounds image.Rectangle) f32.Point {
	x := (stage.X - model.SpatialMinX) / (model.SpatialMaxX - model.SpatialMinX)
	y := (stage.Distance - model.SpatialMinDistance) / (model.SpatialMaxDistance - model.SpatialMinDistance)
	return f32.Pt(
		float32(bounds.Min.X)+float32(x)*float32(bounds.Dx()),
		float32(bounds.Max.Y)-float32(y)*float32(bounds.Dy()),
	)
}

func spatialListener(bounds image.Rectangle) f32.Point {
	return f32.Pt(float32(bounds.Min.X)+float32(bounds.Dx())/2, float32(bounds.Max.Y))
}

// drawSpatialGrid engraves the floor as the charts engrave their plot: a
// faint line wash at every half step, the centre straight ahead a vein.
func drawSpatialGrid(gtx layout.Context, th *Theme, bounds image.Rectangle) {
	hair := max(1, gtx.Dp(unit.Dp(tokens.SizeHairline)))
	line := th.R.Line()
	for _, distance := range []float64{.25, .5, .75} {
		y := bounds.Min.Y + int(math.Round((1-distance)*float64(bounds.Dy())))
		paint.FillShape(gtx.Ops, line, clip.Rect(image.Rect(bounds.Min.X, y, bounds.Max.X, y+hair)).Op())
	}
	for _, x := range []float64{-.5, .5} {
		px := bounds.Min.X + int(math.Round((x+1)/2*float64(bounds.Dx())))
		paint.FillShape(gtx.Ops, line, clip.Rect(image.Rect(px, bounds.Min.Y, px+hair, bounds.Max.Y)).Op())
	}
	center := bounds.Min.X + bounds.Dx()/2
	paint.FillShape(gtx.Ops, th.R.Vein, clip.Rect(image.Rect(center, bounds.Min.Y, center+hair, bounds.Max.Y)).Op())
}

// drawSpatialLabels sets the floor's scales in the smallest mono, fg3: left,
// centre and right under the stage, near and far at its left.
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
	farGTX := gtx
	farGTX.Constraints.Min = image.Pt(gtx.Dp(34), 0)
	farGTX.Constraints.Max = image.Pt(gtx.Dp(34), gtx.Dp(16))
	offset := op.Offset(image.Pt(gtx.Dp(2), bounds.Min.Y)).Push(gtx.Ops)
	kit.Label{Style: th.NumSm(), Color: th.R.Fg3, MaxLines: 1, Align: text.End}.Layout(farGTX, th.Theme, "Far")
	offset.Pop()
	nearGTX := farGTX
	offset = op.Offset(image.Pt(gtx.Dp(2), bounds.Max.Y-gtx.Dp(16))).Push(gtx.Ops)
	kit.Label{Style: th.NumSm(), Color: th.R.Fg3, MaxLines: 1, Align: text.End}.Layout(nearGTX, th.Theme, "Near")
	offset.Pop()
}

func (m *SpatialMap) applyPointer(stage *model.Spatial, bounds image.Rectangle, position f32.Point) {
	fx := float64(position.X-float32(bounds.Min.X)) / float64(max(1, bounds.Dx()))
	fd := float64(float32(bounds.Max.Y)-position.Y) / float64(max(1, bounds.Dy()))
	x := math.Round((min(max(fx, 0), 1)*2-1)*1000) / 1000
	distance := math.Round(min(max(fd, 0), 1)*1000) / 1000
	stage.X = min(max(x, model.SpatialMinX), model.SpatialMaxX)
	stage.Distance = min(max(distance, model.SpatialMinDistance), model.SpatialMaxDistance)
	stage.Preset = ""
}

// displayed is the placement as the map shows it this frame: a source the
// keys step glides to its value through anim.Chase and keeps gliding after
// the key is let go until it lands; a source the pointer holds stands
// exactly under it (R2), and any other change stands at once. It returns the
// placement itself when nothing chases, so a map at rest copies nothing.
func (m *SpatialMap) displayed(gtx layout.Context, stage model.Spatial) model.Spatial {
	m.chasing = false
	x, distance := float32(stage.X), float32(stage.Distance)
	m.chaseX.Epsilon, m.chaseDist.Epsilon = spatialChaseEpsilon, spatialChaseEpsilon
	if m.keyEditing {
		m.following = true
	}
	if !m.chaseReady || !m.following || m.active {
		m.chaseX.Snap(x)
		m.chaseDist.Snap(distance)
		m.chaseReady = true
		m.following = m.keyEditing && !m.active
		return stage
	}
	m.chaseX.Set(x)
	m.chaseDist.Set(distance)
	shownX, shownDistance := m.chaseX.Value(gtx), m.chaseDist.Value(gtx)
	if shownX == x && shownDistance == distance {
		m.following = m.keyEditing
		return stage
	}
	m.display = stage
	m.display.X = float64(shownX)
	m.display.Distance = float64(shownDistance)
	m.chasing = true
	return m.display
}

func (m *SpatialMap) updatePointer(gtx layout.Context, stage *model.Spatial, bounds image.Rectangle, result *SpatialMapResult) {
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
			m.applyPointer(stage, bounds, value.Position)
			result.Changed, result.Dragging = true, true
			gtx.Execute(pointer.GrabCmd{Tag: &m.tag, ID: value.PointerID})
		case pointer.Drag:
			if m.active && value.PointerID == m.pointerID {
				m.applyPointer(stage, bounds, value.Position)
				result.Changed, result.Dragging = true, true
			}
		case pointer.Release:
			if m.active && value.PointerID == m.pointerID {
				m.applyPointer(stage, bounds, value.Position)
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

func (m *SpatialMap) updateKeys(gtx layout.Context, stage *model.Spatial, result *SpatialMapResult) {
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
		switch value.Name {
		case key.NameLeftArrow:
			stage.X -= step
		case key.NameRightArrow:
			stage.X += step
		case key.NameUpArrow:
			stage.Distance += step
		case key.NameDownArrow:
			stage.Distance -= step
		case key.NameHome:
			stage.X, stage.Distance = 0, 0
		default:
			continue
		}
		stage.X = math.Round(min(max(stage.X, model.SpatialMinX), model.SpatialMaxX)*1000) / 1000
		stage.Distance = math.Round(min(max(stage.Distance, model.SpatialMinDistance), model.SpatialMaxDistance)*1000) / 1000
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

func (m *SpatialMap) draw(gtx layout.Context, th *Theme, stage model.Spatial, bounds image.Rectangle) {
	plane := eqCardPlane(th)
	drawSpatialGrid(gtx, th, bounds)

	shown := m.displayed(gtx, stage)
	hover, press := m.motion(gtx, th)
	active := m.bypass.Value(gtx)
	point := spatialPoint(shown, bounds)
	listener := spatialListener(bounds)

	// the line from the listener to the source: the reach of the stage
	lineInk := palette.Mix(palette.WithAlpha(th.R.Fg3, .35), palette.WithAlpha(th.R.GuideLit(), .7), active)
	strokePolyline(gtx.Ops, []f32.Point{listener, point}, float32(max(1, gtx.Dp(1))), lineInk)

	// the fixed listener mark at the foot of the stage
	hair := max(1, gtx.Dp(unit.Dp(tokens.SizeHairline)))
	listenerRadius := float32(gtx.Dp(4))
	drawNode(gtx.Ops, th, listener, listenerRadius*1.9, color.NRGBA{}, th.R.Vein, float32(hair), true)
	drawNode(gtx.Ops, th, listener, listenerRadius, th.R.Fg2, color.NRGBA{}, 0, false)

	// guides under the pointer, to both scales
	if hover > 0 {
		guide := palette.WithAlpha(th.R.GuideLit(), hover)
		x, y := int(point.X+.5), int(point.Y+.5)
		paint.FillShape(gtx.Ops, guide, clip.Rect(image.Rect(bounds.Min.X, y, bounds.Max.X, y+hair)).Op())
		paint.FillShape(gtx.Ops, guide, clip.Rect(image.Rect(x, bounds.Min.Y, x+hair, bounds.Max.Y)).Op())
	}

	rim := float32(gtx.Dp(spatialRim))
	if rim <= 0 {
		rim = 1
	}
	radius := float32(gtx.Dp(spatialNodeRadius)) * (1 + spatialNodeGrow*hover) * (1 - .08*press)
	if active > .5 {
		ring := radius + float32(gtx.Dp(spatialNodeRing))
		drawNode(gtx.Ops, th, point, ring, color.NRGBA{}, palette.WithAlpha(th.R.GuideLit(), .55), rim, true)
		drawNode(gtx.Ops, th, point, radius+rim, plane, color.NRGBA{}, 0, false)
		drawNode(gtx.Ops, th, point, radius, palette.Mix(th.R.Sel, th.R.Fg, tokens.AlphaHoverFill*hover), color.NRGBA{}, 0, false)
	} else {
		drawNode(gtx.Ops, th, point, radius, plane, th.R.Fg3, rim, false)
	}
}

// Layout draws and operates the stage map. It edits only the caller's local copy.
func (m *SpatialMap) Layout(gtx layout.Context, th *Theme, stage *model.Spatial, height unit.Dp) (layout.Dimensions, SpatialMapResult) {
	size := gtx.Constraints.Constrain(image.Pt(gtx.Constraints.Max.X, gtx.Dp(height)))
	bounds := spatialPlotBounds(gtx, size)
	if !m.ready {
		m.hovered = false
		m.bypass.Duration, m.bypass.Ease = th.Motion.Field, th.Ease
		m.bypass.Set(gtx, boolValue(stage.Enabled))
		m.ready = true
	}
	m.bypass.Duration, m.bypass.Ease = th.Motion.Field, th.Ease
	m.bypass.Set(gtx, boolValue(stage.Enabled))
	result := SpatialMapResult{}
	m.updatePointer(gtx, stage, bounds, &result)
	m.updateKeys(gtx, stage, &result)

	outer := image.Rectangle{Max: size}
	cut := gtx.Dp(th.Cut.Mid)
	area := clip.Rect(outer).Push(gtx.Ops)
	EQCard(gtx, th, outer, cut)
	m.draw(gtx, th, *stage, bounds)
	semantic.DescriptionOp("Spatial stage. Drag or use the arrow keys to place the music around the listener.").Add(gtx.Ops)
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
		point := spatialPoint(shown, bounds)
		at := image.Pt(int(point.X+.5), int(point.Y+.5)-gtx.Dp(spatialNodeRadius))
		Bubble(gtx, th, at, FormatPan(shown.X)+" · "+FormatDistance(shown.Distance)+" back", m.hover.Value(gtx))
	}
	return layout.Dimensions{Size: size}, result
}

// SpatialPreview draws the compact 2D stage used by Sound and Settings: the
// floor centre and foot a hairline, the source on its side and distance in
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
	size := gtx.Constraints.Constrain(image.Pt(width, h))
	outer := image.Rectangle{Max: size}
	area := clip.Rect(outer).Push(gtx.Ops)
	marginX, marginY := gtx.Dp(14), gtx.Dp(5)
	bounds := image.Rect(marginX, marginY, max(marginX+1, size.X-marginX), max(marginY+1, size.Y-marginY))
	hair := max(1, gtx.Dp(unit.Dp(tokens.SizeHairline)))
	center := bounds.Min.X + bounds.Dx()/2
	paint.FillShape(gtx.Ops, th.R.Line(), clip.Rect(image.Rect(center, bounds.Min.Y, center+hair, bounds.Max.Y)).Op())
	paint.FillShape(gtx.Ops, th.R.Vein, clip.Rect(image.Rect(bounds.Min.X, bounds.Max.Y, bounds.Max.X, bounds.Max.Y+hair)).Op())
	point := spatialPoint(stage, bounds)
	listener := spatialListener(bounds)
	ink := th.R.Sel
	if !stage.Enabled {
		ink = palette.WithAlpha(th.R.Fg3, .6)
	}
	strokePolyline(gtx.Ops, []f32.Point{listener, point}, float32(hair), palette.WithAlpha(ink, .6))
	drawNode(gtx.Ops, th, listener, float32(gtx.Dp(2)), th.R.Fg3, color.NRGBA{}, 0, false)
	drawNode(gtx.Ops, th, point, float32(gtx.Dp(4)), ink, color.NRGBA{}, 0, false)
	area.Pop()
	return layout.Dimensions{Size: size}
}
