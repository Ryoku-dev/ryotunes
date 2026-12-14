package look

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/tokens"
)

// The seek bar and the volume outside Lithic, in the sizes and paints of the
// style's slider: a thin track under a round knob, or Material's bar and
// handle, whose seek bar is M3's thin progress line, a wave while music plays.

// seekThick is the thickness in dp of M3's wavy progress line.
const seekThick = 4

// styleFace draws the scrubber at display over bounds of size and returns the
// handle's box, for the focus ring and the bubble.
func (s *Scrubber) styleFace(gtx layout.Context, th *Theme, size image.Point, display, hover float32, style ScrubberStyle) image.Rectangle {
	spec := th.Spec()
	scale := max(gtx.Metric.PxPerDp, 1)
	ink := sliderInk(th, style.Disabled)
	wide := spec.Size.SliderHandleWidth * scale
	width, middle := float32(size.X), float32(size.Y)/2
	at := min(max(display*width, wide/2), max(wide/2, width-wide/2))
	box := func(x0, x1, tall float32) image.Rectangle {
		return image.Rect(int(x0+.5), int(middle-tall/2+.5), int(x1+.5), int(middle+tall/2+.5))
	}
	rest, fill := ink(spec.Paint.SliderRest), ink(spec.Paint.SliderFill)

	if spec.Look.Slider == "knob" {
		s.wave.reset()
		thick := spec.Size.SliderTrack * scale
		kit.FillPart(gtx, th.Theme, box(0, width, thick), spec.Corner.Slider, rest)
		kit.FillPart(gtx, th.Theme, box(0, at, thick), spec.Corner.Slider, fill)
		return sliderKnob(gtx, th, ink, at, middle, hover)
	}

	thick, corner := spec.Size.SliderTrack*scale, spec.Corner.Slider
	if !style.AlwaysHandle {
		thick, corner = seekThick*scale, 999
	}
	gap := wide/2 + spec.Size.SliderGap*scale
	amplitude := float32(0)
	if style.Wave {
		amplitude = s.wave.step(gtx, th, 3*scale, 40*scale, style.Live && !s.active && !style.Disabled)
	} else {
		s.wave.reset()
	}
	switch {
	case at-gap <= 0:
	case amplitude > 0:
		drawSine(gtx, 0, at-gap, middle, amplitude, 40*scale, s.wave.phase, thick, fill)
	default:
		kit.FillPart(gtx, th.Theme, box(0, at-gap, thick), corner, fill)
	}
	if at+gap < width {
		kit.FillPart(gtx, th.Theme, box(at+gap, width, thick), corner, rest)
		if stop := spec.Size.SliderStop * scale; width-at-gap >= thick {
			inset := (thick - stop) / 2
			paint.FillShape(gtx.Ops, ink(spec.Paint.SliderStop), clip.Ellipse(box(width-inset-stop, width-inset, stop)).Op(gtx.Ops))
		}
	}
	tall := min(float32(size.Y), spec.Size.SliderHandleHeight*scale)
	grip := wide
	if s.active {
		grip = spec.Size.SliderHandlePress * scale
	}
	handle := box(at-grip/2, at+grip/2, tall)
	kit.FillPart(gtx, th.Theme, handle, 999, ink(spec.Paint.SliderHandle))
	return handle
}

// sliderInk reads the slider's paints, faded where it is off.
func sliderInk(th *Theme, disabled bool) func(string) color.NRGBA {
	return func(name string) color.NRGBA {
		value := th.Paint(name, th.R.Slab)
		if disabled {
			value = palette.SRGBAlpha(value, th.R.Ground, tokens.AlphaDisabled)
		}
		return value
	}
}

// sliderKnob draws the style's round knob about x, y and returns its box.
func sliderKnob(gtx layout.Context, th *Theme, ink func(string) color.NRGBA, x, y, hover float32) image.Rectangle {
	spec := th.Spec()
	scale := max(gtx.Metric.PxPerDp, 1)
	disc := func(across float32) image.Rectangle {
		half := across / 2
		return image.Rect(int(x-half+.5), int(y-half+.5), int(x+half+.5), int(y+half+.5))
	}
	knob := disc(spec.Size.SliderHandleWidth * scale)
	face := ink(spec.Paint.SliderHandle)
	// a light theme needs an edge to tell a white knob from the page
	rim := palette.Mix(face, th.R.Fg, .3)
	if spec.Size.SliderKnobInner > 0 {
		rim = th.R.Vein
	}
	paint.FillShape(gtx.Ops, face, clip.Ellipse(knob).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, rim, clip.Stroke{Path: clip.Ellipse(knob.Inset(1)).Path(gtx.Ops), Width: max(1, scale)}.Op())
	if inner := spec.Size.SliderKnobInner * scale * (1 + .17*hover); inner > 0 {
		paint.FillShape(gtx.Ops, ink(spec.Paint.SliderKnob), clip.Ellipse(disc(inner)).Op(gtx.Ops))
	}
	return knob
}

// faderFace is styleFace stood upright, filled from the resting value's height
// (from) to the value's (y). It returns the handle's box.
func faderFace(gtx layout.Context, th *Theme, size image.Point, y, from int, hover float32, disabled bool) image.Rectangle {
	spec := th.Spec()
	scale := max(gtx.Metric.PxPerDp, 1)
	ink := sliderInk(th, disabled)
	knob := spec.Look.Slider == "knob"
	thick := spec.Size.SliderTrack * scale
	if most := float32(size.X) * .4; thick > most {
		thick = most
	}
	middle := float32(size.X) / 2
	run := func(top, bottom int, name string) {
		if bottom > top {
			bounds := image.Rect(int(middle-thick/2+.5), top, int(middle+thick/2+.5), bottom)
			kit.FillPart(gtx, th.Theme, bounds, spec.Corner.Slider, ink(name))
		}
	}
	low, high := min(y, from), max(y, from)
	if knob {
		run(0, size.Y, spec.Paint.SliderRest)
		run(low, high, spec.Paint.SliderFill)
		return sliderKnob(gtx, th, ink, middle, float32(y), hover)
	}
	// Material leaves a gap on both sides of the handle
	gap := int((spec.Size.SliderHandleWidth/2+spec.Size.SliderGap)*scale + .5)
	above, below := y-gap, y+gap
	run(0, min(above, low), spec.Paint.SliderRest)
	run(max(below, high), size.Y, spec.Paint.SliderRest)
	run(max(below, low), high, spec.Paint.SliderFill)
	run(low, min(above, high), spec.Paint.SliderFill)
	wide := min(spec.Size.SliderHandleHeight*scale, float32(size.X))
	tall := spec.Size.SliderHandleWidth * scale
	handle := image.Rect(int((float32(size.X)-wide)/2+.5), int(float32(y)-tall/2+.5), int((float32(size.X)+wide)/2+.5), int(float32(y)+tall/2+.5))
	kit.FillPart(gtx, th.Theme, handle, 999, ink(spec.Paint.SliderHandle))
	return handle
}

// drawSine strokes a round-ended sine wave from start to end.
func drawSine(gtx layout.Context, start, end, middle, amplitude, wavelength, phase, thick float32, ink color.NRGBA) {
	start, end = start+thick/2, end-thick/2
	if end <= start {
		return
	}
	turn := 2 * math.Pi / float64(wavelength)
	point := func(x float32) (at f32.Point, slope float32) {
		sin, cos := math.Sincos(float64(x-phase) * turn)
		return f32.Pt(x, middle+amplitude*float32(sin)), amplitude * float32(cos*turn)
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	from, slope := point(start)
	path.MoveTo(from)
	for step := wavelength / 8; from.X < end; {
		to, next := point(min(from.X+step, end))
		third := (to.X - from.X) / 3
		path.CubeTo(from.Add(f32.Pt(third, third*slope)), to.Sub(f32.Pt(third, third*next)), to)
		from, slope = to, next
	}
	paint.FillShape(gtx.Ops, ink, clip.Stroke{Path: path.End(), Width: thick}.Op())
	for _, x := range [2]float32{start, end} {
		at, _ := point(x)
		half := thick / 2
		paint.FillShape(gtx.Ops, ink, clip.Ellipse(image.Rect(int(at.X-half+.5), int(at.Y-half+.5), int(at.X+half+.5), int(at.Y+half+.5))).Op(gtx.Ops))
	}
}
