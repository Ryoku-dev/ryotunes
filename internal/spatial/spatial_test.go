package spatial

import (
	"math"
	"strings"
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestDefaultIsBypassedStudio(t *testing.T) {
	value := Default()
	if value.Enabled || value.X != 0 || value.Depth != .15 || value.Preset != "Studio" || value.Split {
		t.Fatalf("default = %#v", value)
	}
	want := model.SpatialPoint{X: 0, Depth: .15}
	if value.Low != want || value.Mid != want || value.High != want {
		t.Fatalf("default bands = %#v %#v %#v, want %#v", value.Low, value.Mid, value.High, want)
	}
	if got := Chain(value); got != "" {
		t.Fatalf("bypassed chain = %q", got)
	}
}

func TestNormalizeClampsAndQuantizes(t *testing.T) {
	value := Normalize(model.Spatial{
		Enabled: true, X: math.NaN(), Depth: 4, Preset: "  Mine ",
		Split: true, Low: model.SpatialPoint{X: 9, Depth: -9},
		Mid:  model.SpatialPoint{X: math.Inf(-1), Depth: math.Inf(1)},
		High: model.SpatialPoint{X: -.123456, Depth: -.56789},
	})
	if value.X != 0 || value.Depth != 1 || value.Preset != "Mine" || !value.Split {
		t.Fatalf("normalized = %#v", value)
	}
	if value.Low != (model.SpatialPoint{X: 1, Depth: -1}) {
		t.Fatalf("low = %#v", value.Low)
	}
	if value.Mid != (model.SpatialPoint{}) {
		t.Fatalf("mid = %#v", value.Mid)
	}
	if value.High != (model.SpatialPoint{X: -.123, Depth: -.568}) {
		t.Fatalf("high = %#v", value.High)
	}
	value = Normalize(model.Spatial{X: -9, Depth: -9})
	if value.X != model.SpatialMinX || value.Depth != model.SpatialMinDepth {
		t.Fatalf("clamped = %#v", value)
	}
	if got := Normalize(model.Spatial{X: .123456, Depth: -.56789}); got.X != .123 || got.Depth != -.568 {
		t.Fatalf("rounding = %#v", got)
	}
}

func TestPresetConversionAndPointAccess(t *testing.T) {
	preset := model.SpatialPreset{
		Name: "Desk", Split: true, X: .2, Depth: -.3,
		Low: model.SpatialPoint{X: -.6, Depth: -.5}, Mid: model.SpatialPoint{X: 0, Depth: .1}, High: model.SpatialPoint{X: .7, Depth: .4},
	}
	stage := PresetStage(preset, true)
	if !stage.Enabled || stage.Preset != "Desk" || !stage.Split || stage.Low != preset.Low || stage.Mid != preset.Mid || stage.High != preset.High {
		t.Fatalf("stage from preset = %#v", stage)
	}
	if stage.Point(model.BandLow) != preset.Low || stage.Point(model.BandMid) != preset.Mid || stage.Point(model.BandHigh) != preset.High {
		t.Fatalf("Point returns wrong band: %#v", stage)
	}
	if got := stage.Point(model.BandMix); got != (model.SpatialPoint{X: .2, Depth: -.3}) {
		t.Fatalf("mix point = %#v", got)
	}
	back := PresetFromStage("Desk", stage)
	if back.Name != "Desk" || back.Builtin || back.X != .2 || back.Depth != -.3 || !back.Split ||
		back.Low != preset.Low || back.Mid != preset.Mid || back.High != preset.High {
		t.Fatalf("preset from stage = %#v", back)
	}
}

func TestChainBuildsLabelledStagesForFrontAndBehind(t *testing.T) {
	center := Chain(model.Spatial{Enabled: true, X: 0, Depth: 0})
	if center != "@rtsp00:lavfi=[aformat=channel_layouts=stereo]" {
		t.Fatalf("center chain = %q", center)
	}

	farLeft := Chain(model.Spatial{Enabled: true, X: -1, Depth: 1})
	want := "@rtsp00:lavfi=[aformat=channel_layouts=stereo]," +
		"@rtsp01:lavfi=[pan=stereo|c0=1.4142135623730951*c0|c1=0*c1]," +
		"@rtsp02:lavfi=[lowpass=f=1600:t=q:w=0.707:p=2]," +
		"@rtsp03:lavfi=[volume=volume=-12dB]," +
		"@rtsp04:lavfi=[aecho=0.8:0.88:115|225:0.36|0.24]"
	if farLeft != want {
		t.Fatalf("far left chain = %q, want %q", farLeft, want)
	}

	mid := Chain(model.Spatial{Enabled: true, X: 0, Depth: .5})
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

	behind := Chain(model.Spatial{Enabled: true, X: 0, Depth: -1})
	wantBehind := "@rtsp00:lavfi=[aformat=channel_layouts=stereo]," +
		"@rtsp02:lavfi=[lowpass=f=880:t=q:w=0.707:p=2]," +
		"@rtsp03:lavfi=[volume=volume=-15dB]," +
		"@rtsp04:lavfi=[aecho=0.8:0.88:155|304:0.42|0.3]"
	if behind != wantBehind {
		t.Fatalf("behind chain = %q, want %q", behind, wantBehind)
	}

	nearFront := Chain(model.Spatial{Enabled: true, X: 0, Depth: .1})
	if strings.Contains(nearFront, "aecho") {
		t.Fatalf("near front chain carries reflections: %q", nearFront)
	}
	nearBehind := Chain(model.Spatial{Enabled: true, X: 0, Depth: -.1})
	if !strings.Contains(nearBehind, "aecho") {
		t.Fatalf("near behind chain lacks reflections: %q", nearBehind)
	}
	if strings.Contains(Chain(model.Spatial{Enabled: true, X: 0, Depth: .19}), "aecho") {
		t.Fatal("front reflections started before 0.20")
	}
	if !strings.Contains(Chain(model.Spatial{Enabled: true, X: 0, Depth: .2}), "aecho") {
		t.Fatal("front reflections missing at 0.20")
	}
	if strings.Contains(Chain(model.Spatial{Enabled: true, X: 0, Depth: -.07}), "aecho") {
		t.Fatal("behind reflections started before 0.08")
	}
	if !strings.Contains(Chain(model.Spatial{Enabled: true, X: 0, Depth: -.08}), "aecho") {
		t.Fatal("behind reflections missing at 0.08")
	}

	if got := Attenuation(1); got != -12 {
		t.Fatalf("Attenuation(1) = %v", got)
	}
	if got := Attenuation(-1); got != -15 {
		t.Fatalf("Attenuation(-1) = %v", got)
	}
	if got := AirCutoff(0); got != 20000 {
		t.Fatalf("AirCutoff(0) = %v", got)
	}
	if got := AirCutoff(1); got != 1600 {
		t.Fatalf("AirCutoff(1) = %v", got)
	}
	if got := AirCutoff(-1); got != 880 {
		t.Fatalf("AirCutoff(-1) = %v", got)
	}
	if !(AirCutoff(-.5) < AirCutoff(.5)) || !(Attenuation(-.5) < Attenuation(.5)) {
		t.Fatalf("behind is not darker/quieter than front: air %.0f/%.0f level %.2f/%.2f",
			AirCutoff(-.5), AirCutoff(.5), Attenuation(-.5), Attenuation(.5))
	}
	if Distance(-.5) != .5 || Distance(.5) != .5 || Distance(0) != 0 {
		t.Fatalf("Distance: %.2f %.2f %.2f", Distance(-.5), Distance(.5), Distance(0))
	}
}

func TestSplitChainPlacesEachBand(t *testing.T) {
	stage := model.Spatial{
		Enabled: true, Split: true, X: 0, Depth: .1,
		Low:  model.SpatialPoint{X: -1, Depth: 1},
		Mid:  model.SpatialPoint{X: 0, Depth: 0},
		High: model.SpatialPoint{X: 1, Depth: -1},
	}
	chain := Chain(stage)
	if !strings.HasPrefix(chain, "@rtsp00:lavfi=[aformat=channel_layouts=stereo,asplit=3[rtlo][rtmi][rthi];") {
		t.Fatalf("split chain prefix = %q", chain)
	}
	if !strings.HasSuffix(chain, "[rtlo2][rtmi2][rthi2]amix=inputs=3:normalize=0]") {
		t.Fatalf("split chain suffix = %q", chain)
	}
	for _, part := range []string{
		"[rtlo]lowpass=f=220:t=q:w=0.707:p=2,lowpass=f=220:t=q:w=0.707:p=2,pan=stereo|c0=1.4142135623730951*c0|c1=0*c1,lowpass=f=1600:t=q:w=0.707:p=2,volume=volume=-12dB,aecho=0.8:0.88:115|225:0.36|0.24[rtlo2]",
		"[rtmi]highpass=f=220:t=q:w=0.707:p=2,highpass=f=220:t=q:w=0.707:p=2,lowpass=f=4000:t=q:w=0.707:p=2,lowpass=f=4000:t=q:w=0.707:p=2[rtmi2]",
		"[rthi]highpass=f=4000:t=q:w=0.707:p=2,highpass=f=4000:t=q:w=0.707:p=2,pan=stereo|c0=0*c0|c1=1.4142135623730951*c1,lowpass=f=880:t=q:w=0.707:p=2,volume=volume=-15dB,aecho=0.8:0.88:155|304:0.42|0.3[rthi2]",
	} {
		if !strings.Contains(chain, part) {
			t.Fatalf("split chain %q misses %q", chain, part)
		}
	}
	if Chain(model.Spatial{Enabled: false, Split: true, Low: stage.Low}) != "" {
		t.Fatal("disabled split stage built a chain")
	}
}

func TestBuiltinsAreStableAndUnique(t *testing.T) {
	presets := Builtins()
	if len(presets) < 10 {
		t.Fatalf("builtins = %#v", presets)
	}
	seen := map[string]bool{}
	behind, split := false, false
	for _, preset := range presets {
		key := strings.ToLower(preset.Name)
		if seen[key] {
			t.Fatalf("duplicate builtin %q", preset.Name)
		}
		seen[key] = true
		if !preset.Builtin || !IsBuiltin(preset.Name) {
			t.Fatalf("builtin flag = %#v", preset)
		}
		normalized := Normalize(model.Spatial{X: preset.X, Depth: preset.Depth, Split: preset.Split, Low: preset.Low, Mid: preset.Mid, High: preset.High})
		if normalized.X != preset.X || normalized.Depth != preset.Depth || normalized.Split != preset.Split ||
			normalized.Low != preset.Low || normalized.Mid != preset.Mid || normalized.High != preset.High {
			t.Fatalf("builtin %q is out of range: %#v", preset.Name, preset)
		}
		if _, ok := Preset(strings.ToUpper(preset.Name)); !ok {
			t.Fatalf("Preset(%q) missed", preset.Name)
		}
		if preset.Depth < 0 || preset.Low.Depth < 0 || preset.Mid.Depth < 0 || preset.High.Depth < 0 {
			behind = true
		}
		if preset.Split {
			split = true
		}
	}
	if !behind || !split {
		t.Fatalf("builtins lack behind=%v or split=%v placements", behind, split)
	}
	if IsBuiltin("My desk") {
		t.Fatal("a custom name was taken for builtin")
	}
	if got, ok := Preset("behind you"); !ok || got.Name != "Behind you" || got.Depth >= 0 {
		t.Fatalf("Preset(behind you) = %#v %v", got, ok)
	}
}

func TestEqualComparesEveryField(t *testing.T) {
	a := Default()
	if !Equal(a, a) {
		t.Fatal("same stage is not equal")
	}
	b := a
	b.Split = true
	if Equal(a, b) {
		t.Fatal("split change was ignored")
	}
	c := a
	c.High.Depth = -.4
	if Equal(a, c) {
		t.Fatal("band change was ignored")
	}
	d := a
	d.Enabled = true
	if Equal(a, d) {
		t.Fatal("bypass change was ignored")
	}
}
