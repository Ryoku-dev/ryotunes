package spatial

import (
	"math"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestDefaultIsBypassedStudio(t *testing.T) {
	value := Default()
	if value.Enabled || value.X != 0 || value.Distance != .15 || value.Preset != "Studio" {
		t.Fatalf("default = %#v", value)
	}
	if got := Chain(value); got != "" {
		t.Fatalf("bypassed chain = %q", got)
	}
}

func TestNormalizeClampsAndQuantizes(t *testing.T) {
	value := Normalize(model.Spatial{
		Enabled: true, X: math.NaN(), Distance: 4, Preset: "  Mine ",
	})
	if value.X != 0 || value.Distance != 1 || value.Preset != "Mine" {
		t.Fatalf("normalized = %#v", value)
	}
	value = Normalize(model.Spatial{X: -9, Distance: -1})
	if value.X != model.SpatialMinX || value.Distance != model.SpatialMinDistance {
		t.Fatalf("clamped = %#v", value)
	}
	if got := Normalize(model.Spatial{X: .123456, Distance: .56789}); got.X != .123 || got.Distance != .568 {
		t.Fatalf("rounding = %#v", got)
	}
}

func TestChainBuildsLabelledStages(t *testing.T) {
	center := Chain(model.Spatial{Enabled: true, X: 0, Distance: 0})
	if center != "@rtsp00:lavfi=[aformat=channel_layouts=stereo]" {
		t.Fatalf("center chain = %q", center)
	}

	farLeft := Chain(model.Spatial{Enabled: true, X: -1, Distance: 1})
	want := "@rtsp00:lavfi=[aformat=channel_layouts=stereo]," +
		"@rtsp01:lavfi=[pan=stereo|c0=1.4142135623730951*c0|c1=0*c1]," +
		"@rtsp02:lavfi=[lowpass=f=1600:t=q:w=0.707:p=2]," +
		"@rtsp03:lavfi=[volume=volume=-12dB]," +
		"@rtsp04:lavfi=[aecho=0.8:0.88:115|225:0.36|0.24]"
	if farLeft != want {
		t.Fatalf("far left chain = %q, want %q", farLeft, want)
	}

	mid := Chain(model.Spatial{Enabled: true, X: 0, Distance: .5})
	if strings.Contains(mid, "pan=") {
		t.Fatalf("center chain panned: %q", mid)
	}
	for _, part := range []string{
		"@rtsp02:lavfi=[lowpass=f=5657:t=q:w=0.707:p=2]",
		"@rtsp03:lavfi=[volume=volume=-6dB]",
		"@rtsp04:lavfi=[aecho=0.8:0.88:80|160:0.24|0.16]",
	} {
		if !strings.Contains(mid, part) {
			t.Fatalf("mid chain %q misses %q", mid, part)
		}
	}

	near := Chain(model.Spatial{Enabled: true, X: 0, Distance: .1})
	if strings.Contains(near, "aecho") {
		t.Fatalf("near chain carries reflections: %q", near)
	}
	if Attenuation(1) != -12 || AirCutoff(0) != 20000 || AirCutoff(1) != 1600 {
		t.Fatalf("distance curves: %.1f %.0f %.0f", Attenuation(1), AirCutoff(0), AirCutoff(1))
	}
}

func TestBuiltinsAreStableAndUnique(t *testing.T) {
	presets := Builtins()
	if len(presets) < 5 {
		t.Fatalf("builtins = %#v", presets)
	}
	seen := map[string]bool{}
	for _, preset := range presets {
		key := strings.ToLower(preset.Name)
		if seen[key] {
			t.Fatalf("duplicate builtin %q", preset.Name)
		}
		seen[key] = true
		if !preset.Builtin || !IsBuiltin(preset.Name) {
			t.Fatalf("builtin flag = %#v", preset)
		}
		normalized := Normalize(model.Spatial{X: preset.X, Distance: preset.Distance})
		if normalized.X != preset.X || normalized.Distance != preset.Distance {
			t.Fatalf("builtin %q is out of range: %#v", preset.Name, preset)
		}
		if _, ok := Preset(strings.ToUpper(preset.Name)); !ok {
			t.Fatalf("Preset(%q) missed", preset.Name)
		}
	}
	if IsBuiltin("My desk") {
		t.Fatal("a custom name was taken for builtin")
	}
}
