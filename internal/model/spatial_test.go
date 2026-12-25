package model

import (
	"encoding/json"
	"testing"
)

func TestSpatialPointMappingAndSync(t *testing.T) {
	stage := Spatial{Enabled: true, X: .1, Depth: .2}
	point := SpatialPoint{X: -.4, Depth: -.6}
	stage.SetPoint(BandMix, point)
	if stage.X != point.X || stage.Depth != point.Depth {
		t.Fatalf("mix point = %v %v", stage.X, stage.Depth)
	}
	// moving the whole mix while the stage is whole moves every band too
	if stage.Low != point || stage.Mid != point || stage.High != point {
		t.Fatalf("bands after mix move = %v %v %v", stage.Low, stage.Mid, stage.High)
	}
	stage.Split = true
	band := SpatialPoint{X: .8, Depth: -.2}
	stage.SetPoint(BandMid, band)
	if stage.Mid != band || stage.Low != point || stage.High != point || stage.X != point.X || stage.Depth != point.Depth {
		t.Fatalf("band move disturbed other fields: %#v", stage)
	}
	if stage.Point(BandMix) != point || stage.Point(BandLow) != point || stage.Point(BandMid) != band || stage.Point(BandHigh) != point {
		t.Fatalf("Point lookup mismatch: %#v", stage)
	}
	mix := SpatialPoint{X: .3, Depth: .9}
	stage.SetPoint(BandMix, mix)
	if stage.X != mix.X || stage.Depth != mix.Depth || stage.Low != point || stage.Mid != band {
		t.Fatalf("split mix move touched bands: %#v", stage)
	}
}

func TestSpatialJSONRoundTripAndLegacyDistance(t *testing.T) {
	original := Spatial{
		Enabled: true, X: -.35, Depth: -.3, Preset: "Mineral stage", Split: true,
		Low:  SpatialPoint{X: -.35, Depth: -.3},
		Mid:  SpatialPoint{X: .15, Depth: .1},
		High: SpatialPoint{X: .4, Depth: .45},
	}
	encoded, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Spatial
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded != original {
		t.Fatalf("round trip = %#v, want %#v", decoded, original)
	}

	var legacy Spatial
	if err := json.Unmarshal([]byte("{\"enabled\":true,\"x\":-0.35,\"distance\":0.3,\"preset\":\"Left stage\"}"), &legacy); err != nil {
		t.Fatal(err)
	}
	if !legacy.Enabled || legacy.X != -.35 || legacy.Depth != .3 || legacy.Preset != "Left stage" || legacy.Split {
		t.Fatalf("legacy stage = %#v", legacy)
	}
	if legacy.Low != (SpatialPoint{}) || legacy.Mid != (SpatialPoint{}) || legacy.High != (SpatialPoint{}) {
		t.Fatalf("legacy stage fabricated bands: %#v", legacy)
	}

	var precedence Spatial
	if err := json.Unmarshal([]byte("{\"depth\":-0.4,\"distance\":0.3}"), &precedence); err != nil {
		t.Fatal(err)
	}
	if precedence.Depth != -.4 {
		t.Fatalf("depth did not win over legacy distance: %#v", precedence)
	}
	var empty Spatial
	if err := json.Unmarshal([]byte("{\"enabled\":true}"), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Depth != 0 || !empty.Enabled {
		t.Fatalf("missing depths = %#v", empty)
	}

	var legacyPreset SpatialPreset
	if err := json.Unmarshal([]byte("{\"name\":\"Old chair\",\"x\":0.5,\"distance\":0.25}"), &legacyPreset); err != nil {
		t.Fatal(err)
	}
	if legacyPreset.Name != "Old chair" || legacyPreset.X != .5 || legacyPreset.Depth != .25 || legacyPreset.Split {
		t.Fatalf("legacy preset = %#v", legacyPreset)
	}
	modern := SpatialPreset{
		Name: "Desk", Builtin: false, X: .1, Depth: -.5, Split: true,
		Low: SpatialPoint{X: -.2, Depth: -.6}, Mid: SpatialPoint{X: .2, Depth: .1}, High: SpatialPoint{X: .3, Depth: .5},
	}
	encoded, err = json.Marshal(modern)
	if err != nil {
		t.Fatal(err)
	}
	var decodedPreset SpatialPreset
	if err := json.Unmarshal(encoded, &decodedPreset); err != nil {
		t.Fatal(err)
	}
	if decodedPreset != modern {
		t.Fatalf("preset round trip = %#v, want %#v", decodedPreset, modern)
	}
}
