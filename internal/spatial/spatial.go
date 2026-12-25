// Package spatial builds the 2D stage placement the daemon applies through
// mpv: equal-power pan by side, distance as attenuation, air absorption and
// early reflections.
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
	maxCutDB    = -12.0
)

var builtinPresets = []model.SpatialPreset{
	{Name: "Studio", Builtin: true, X: 0, Distance: .15},
	{Name: "Front row", Builtin: true, X: 0, Distance: 0},
	{Name: "Left stage", Builtin: true, X: -.55, Distance: .25},
	{Name: "Right stage", Builtin: true, X: .55, Distance: .25},
	{Name: "Far left", Builtin: true, X: -.9, Distance: .6},
	{Name: "Far right", Builtin: true, X: .9, Distance: .6},
	{Name: "Back of hall", Builtin: true, X: 0, Distance: .9},
}

// Default returns the bypassed placement a new installation carries: in the
// studio, straight ahead.
func Default() model.Spatial {
	return model.Spatial{
		Enabled:  false,
		X:        0,
		Distance: .15,
		Preset:   "Studio",
	}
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

// Normalize returns a finite placement within the model's limits.
func Normalize(in model.Spatial) model.Spatial {
	return model.Spatial{
		Enabled:  in.Enabled,
		X:        round3(clamp(finiteOr(in.X, 0), model.SpatialMinX, model.SpatialMaxX)),
		Distance: round3(clamp(finiteOr(in.Distance, 0), model.SpatialMinDistance, model.SpatialMaxDistance)),
		Preset:   strings.TrimSpace(in.Preset),
	}
}

// Chain returns the labelled mpv audio filters for a spatial placement, empty
// while bypassed. Each stage is labelled so mpv can carry the chain beside the
// equalizer's filters without a name clash.
func Chain(in model.Spatial) string {
	value := Normalize(in)
	if !value.Enabled {
		return ""
	}
	filters := make([]string, 0, 5)
	filters = append(filters, "@"+stereoLabel+":lavfi=[aformat=channel_layouts=stereo]")
	if math.Abs(value.X) >= .005 {
		// equal-power balance of the stereo pair, unity straight ahead
		theta := (value.X + 1) * math.Pi / 4
		left := math.Cos(theta) * math.Sqrt2
		right := math.Sin(theta) * math.Sqrt2
		filters = append(filters, "@"+panLabel+":lavfi=[pan=stereo|c0="+number(left)+"*c0|c1="+number(right)+"*c1]")
	}
	if value.Distance >= .005 {
		cutoff := AirCutoff(value.Distance)
		filters = append(filters, "@"+lowpassLabel+":lavfi=[lowpass=f="+number(math.Round(cutoff))+":t=q:w=0.707:p=2]")
		filters = append(filters, "@"+gainLabel+":lavfi=[volume=volume="+number(round2(Attenuation(value.Distance)))+"dB]")
		if value.Distance >= .2 {
			first := math.Round(45 + 70*value.Distance)
			second := math.Round(95 + 130*value.Distance)
			firstDecay := round2(.12 + .24*value.Distance)
			secondDecay := round2(.08 + .16*value.Distance)
			filters = append(filters, "@"+reflectionLabel+":lavfi=[aecho=0.8:0.88:"+
				number(first)+"|"+number(second)+":"+
				number(firstDecay)+"|"+number(secondDecay)+"]")
		}
	}
	return strings.Join(filters, ",")
}

// Attenuation returns the distance's level change in dB, 0 at the listener.
func Attenuation(distance float64) float64 {
	return maxCutDB * clamp(finiteOr(distance, 0), model.SpatialMinDistance, model.SpatialMaxDistance)
}

// AirCutoff returns the distance's low-pass corner in Hz.
func AirCutoff(distance float64) float64 {
	distance = clamp(finiteOr(distance, 0), model.SpatialMinDistance, model.SpatialMaxDistance)
	return lowpassNear * math.Pow(lowpassFar/lowpassNear, distance)
}

// Equal reports whether two placements carry the same stage values.
func Equal(a, b model.Spatial) bool {
	return a.Enabled == b.Enabled && a.X == b.X && a.Distance == b.Distance && a.Preset == b.Preset
}

func number(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}

func round3(value float64) float64 {
	return math.Round(value*1000) / 1000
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
