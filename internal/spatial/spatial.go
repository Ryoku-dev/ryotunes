// Package spatial builds the 2D stage placement the daemon applies through
// mpv: equal-power pan by side, signed depth as attenuation, air absorption
// and early reflections in front of or behind the listener, with optional low,
// mid and high bands placed independently.
package spatial

import (
	"math"
	"strconv"
	"strings"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

const (
	stereoLabel     = "rtsp00"
	panLabel        = "rtsp01"
	lowpassLabel    = "rtsp02"
	gainLabel       = "rtsp03"
	reflectionLabel = "rtsp04"

	lowpassNear = 20000.0
	lowpassFar  = 1600.0
	behindAir   = 0.55
	maxCutDB    = 12.0
	behindCutDB = 3.0

	// SplitLowHz and SplitHighHz are the crossover corners of the band split:
	// low under SplitLowHz, mid between, high above SplitHighHz.
	SplitLowHz  = 220.0
	SplitHighHz = 4000.0
)

func placementPreset(name string, x, depth float64) model.SpatialPreset {
	point := model.SpatialPoint{X: x, Depth: depth}
	return model.SpatialPreset{
		Name: name, Builtin: true, X: x, Depth: depth,
		Low: point, Mid: point, High: point,
	}
}

var builtinPresets = []model.SpatialPreset{
	placementPreset("Studio", 0, .15),
	placementPreset("Front row", 0, 0),
	placementPreset("Left stage", -.55, .25),
	placementPreset("Right stage", .55, .25),
	placementPreset("Far left", -.9, .6),
	placementPreset("Far right", .9, .6),
	placementPreset("Back of hall", 0, .9),
	placementPreset("Behind you", 0, -.45),
	placementPreset("Rear left", -.55, -.45),
	placementPreset("Rear right", .55, -.45),
	{
		Name: "Bass behind", Builtin: true, Split: true, X: 0, Depth: .1,
		Low:  model.SpatialPoint{X: 0, Depth: -.45},
		Mid:  model.SpatialPoint{X: 0, Depth: .1},
		High: model.SpatialPoint{X: 0, Depth: .4},
	},
}

// Default returns the bypassed placement a new installation carries: in the
// studio, straight ahead, with every band ready at the same place.
func Default() model.Spatial {
	stage := model.Spatial{
		Enabled: false,
		X:       0,
		Depth:   .15,
		Preset:  "Studio",
	}
	point := model.SpatialPoint{X: stage.X, Depth: stage.Depth}
	stage.Low, stage.Mid, stage.High = point, point, point
	return stage
}

// Builtins returns independent copies of the factory placements.
func Builtins() []model.SpatialPreset {
	return append([]model.SpatialPreset(nil), builtinPresets...)
}

// IsBuiltin reports whether name is reserved by a factory placement.
func IsBuiltin(name string) bool {
	for _, preset := range builtinPresets {
		if strings.EqualFold(preset.Name, name) {
			return true
		}
	}
	return false
}

// Preset returns the built-in placement with this name, if one exists.
func Preset(name string) (model.SpatialPreset, bool) {
	for _, preset := range builtinPresets {
		if strings.EqualFold(preset.Name, name) {
			return preset, true
		}
	}
	return model.SpatialPreset{}, false
}

// NormalizePoint returns a finite stage point within the model's limits.
func NormalizePoint(point model.SpatialPoint) model.SpatialPoint {
	return model.SpatialPoint{
		X:     round3(clamp(finiteOr(point.X, 0), model.SpatialMinX, model.SpatialMaxX)),
		Depth: round3(clamp(finiteOr(point.Depth, 0), model.SpatialMinDepth, model.SpatialMaxDepth)),
	}
}

// Normalize returns a finite placement within the model's limits.
func Normalize(in model.Spatial) model.Spatial {
	main := NormalizePoint(model.SpatialPoint{X: in.X, Depth: in.Depth})
	return model.Spatial{
		Enabled: in.Enabled,
		X:       main.X,
		Depth:   main.Depth,
		Preset:  strings.TrimSpace(in.Preset),
		Split:   in.Split,
		Low:     NormalizePoint(in.Low),
		Mid:     NormalizePoint(in.Mid),
		High:    NormalizePoint(in.High),
	}
}

// PresetStage turns a preset into a placement with the given bypass state.
func PresetStage(preset model.SpatialPreset, enabled bool) model.Spatial {
	return Normalize(model.Spatial{
		Enabled: enabled, X: preset.X, Depth: preset.Depth, Preset: preset.Name,
		Split: preset.Split, Low: preset.Low, Mid: preset.Mid, High: preset.High,
	})
}

// PresetFromStage captures the placement under a preset name.
func PresetFromStage(name string, stage model.Spatial) model.SpatialPreset {
	value := Normalize(stage)
	return model.SpatialPreset{
		Name: name, X: value.X, Depth: value.Depth, Split: value.Split,
		Low: value.Low, Mid: value.Mid, High: value.High,
	}
}

// Distance returns how far a signed depth sits from the listener, 0 at the
// listener and 1 at the edge of the stage.
func Distance(depth float64) float64 {
	return math.Abs(clamp(finiteOr(depth, 0), model.SpatialMinDepth, model.SpatialMaxDepth))
}

// Attenuation returns the depth's level change in dB, 0 at the listener; a
// source behind the listener loses a little more level for the same distance.
func Attenuation(depth float64) float64 {
	value := clamp(finiteOr(depth, 0), model.SpatialMinDepth, model.SpatialMaxDepth)
	cut := maxCutDB
	if value < 0 {
		cut += behindCutDB
	}
	return -cut * math.Abs(value)
}

// AirCutoff returns the depth's low-pass corner in Hz, darker behind the
// listener where the high air is lost sooner.
func AirCutoff(depth float64) float64 {
	value := clamp(finiteOr(depth, 0), model.SpatialMinDepth, model.SpatialMaxDepth)
	distance := math.Abs(value)
	cutoff := lowpassNear * math.Pow(lowpassFar/lowpassNear, distance)
	if value < 0 {
		cutoff *= math.Pow(behindAir, distance)
	}
	return math.Round(cutoff)
}

func reflectionCue(depth float64) (float64, float64, float64, float64, bool) {
	value := clamp(finiteOr(depth, 0), model.SpatialMinDepth, model.SpatialMaxDepth)
	distance := math.Abs(value)
	threshold := .2
	stretch := 1.0
	decayLift := 0.0
	if value < 0 {
		threshold = .08
		stretch = 1.35
		decayLift = .06
	}
	if distance < threshold {
		return 0, 0, 0, 0, false
	}
	first := math.Round((45 + 70*distance) * stretch)
	second := math.Round((95 + 130*distance) * stretch)
	firstDecay := round2(math.Min(.95, .12+.24*distance+decayLift))
	secondDecay := round2(math.Min(.95, .08+.16*distance+decayLift))
	return first, second, firstDecay, secondDecay, true
}

func panFilter(x float64) string {
	// equal-power balance of the stereo pair, unity straight ahead
	theta := (x + 1) * math.Pi / 4
	left := math.Cos(theta) * math.Sqrt2
	right := math.Sin(theta) * math.Sqrt2
	if math.Abs(left) < 1e-12 {
		left = 0
	}
	if math.Abs(right) < 1e-12 {
		right = 0
	}
	return "pan=stereo|c0=" + number(left) + "*c0|c1=" + number(right) + "*c1"
}

func pointFilters(point model.SpatialPoint) []string {
	filters := make([]string, 0, 4)
	x, depth := point.X, point.Depth
	if math.Abs(x) >= .005 {
		filters = append(filters, panFilter(x))
	}
	if Distance(depth) >= .005 {
		filters = append(filters, "lowpass=f="+number(math.Round(AirCutoff(depth)))+":t=q:w=0.707:p=2")
		filters = append(filters, "volume=volume="+number(round2(Attenuation(depth)))+"dB")
		if first, second, firstDecay, secondDecay, ok := reflectionCue(depth); ok {
			filters = append(filters, "aecho=0.8:0.88:"+
				number(first)+"|"+number(second)+":"+
				number(firstDecay)+"|"+number(secondDecay))
		}
	}
	return filters
}

func labelledFilters(point model.SpatialPoint) []string {
	filters := []string{"@" + stereoLabel + ":lavfi=[aformat=channel_layouts=stereo]"}
	x, depth := point.X, point.Depth
	if math.Abs(x) >= .005 {
		filters = append(filters, "@"+panLabel+":lavfi=["+panFilter(x)+"]")
	}
	if Distance(depth) >= .005 {
		filters = append(filters, "@"+lowpassLabel+":lavfi=[lowpass=f="+number(math.Round(AirCutoff(depth)))+":t=q:w=0.707:p=2]")
		filters = append(filters, "@"+gainLabel+":lavfi=[volume=volume="+number(round2(Attenuation(depth)))+"dB]")
		if first, second, firstDecay, secondDecay, ok := reflectionCue(depth); ok {
			filters = append(filters, "@"+reflectionLabel+":lavfi=[aecho=0.8:0.88:"+
				number(first)+"|"+number(second)+":"+
				number(firstDecay)+"|"+number(secondDecay)+"]")
		}
	}
	return filters
}

func splitChain(value model.Spatial) string {
	lowpass := func(hz float64) string {
		return "lowpass=f=" + number(hz) + ":t=q:w=0.707:p=2"
	}
	highpass := func(hz float64) string {
		return "highpass=f=" + number(hz) + ":t=q:w=0.707:p=2"
	}
	lowPre := []string{lowpass(SplitLowHz), lowpass(SplitLowHz)}
	midPre := []string{highpass(SplitLowHz), highpass(SplitLowHz), lowpass(SplitHighHz), lowpass(SplitHighHz)}
	highPre := []string{highpass(SplitHighHz), highpass(SplitHighHz)}
	branch := func(input string, pre []string, point model.SpatialPoint, output string) string {
		parts := append(append([]string(nil), pre...), pointFilters(point)...)
		return "[" + input + "]" + strings.Join(parts, ",") + "[" + output + "]"
	}
	graph := []string{
		"aformat=channel_layouts=stereo,asplit=3[rtlo][rtmi][rthi]",
		branch("rtlo", lowPre, value.Low, "rtlo2"),
		branch("rtmi", midPre, value.Mid, "rtmi2"),
		branch("rthi", highPre, value.High, "rthi2"),
		"[rtlo2][rtmi2][rthi2]amix=inputs=3:normalize=0",
	}
	return "@" + stereoLabel + ":lavfi=[" + strings.Join(graph, ";") + "]"
}

// Chain returns the labelled mpv audio filters for a spatial placement, empty
// while bypassed. Each stage is labelled so mpv can carry the chain beside the
// equalizer's filters without a name clash.
func Chain(in model.Spatial) string {
	value := Normalize(in)
	if !value.Enabled {
		return ""
	}
	if value.Split {
		return splitChain(value)
	}
	return strings.Join(labelledFilters(model.SpatialPoint{X: value.X, Depth: value.Depth}), ",")
}

// Equal reports whether two placements carry the same stage values.
func Equal(a, b model.Spatial) bool {
	return a == b
}

func number(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func round2(value float64) float64 {
	rounded := math.Round(value*100) / 100
	if rounded == 0 {
		return 0
	}
	return rounded
}

func round3(value float64) float64 {
	rounded := math.Round(value*1000) / 1000
	if rounded == 0 {
		return 0
	}
	return rounded
}

func finiteOr(value, fallback float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fallback
	}
	return value
}

func clamp(value, low, high float64) float64 {
	return math.Max(low, math.Min(high, value))
}
