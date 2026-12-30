package settings

import (
	"testing"

	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestEqualizerProof(t *testing.T) {
	tests := []struct {
		name      string
		equalizer model.Equalizer
		want      string
	}{
		{name: "bypassed", equalizer: model.Equalizer{Enabled: false, Preset: "Bass boost"}, want: "Bypassed"},
		{name: "preset", equalizer: model.Equalizer{Enabled: true, Preset: "Bass boost"}, want: "On · Bass boost"},
		{name: "custom empty", equalizer: model.Equalizer{Enabled: true}, want: "On · Custom"},
		{name: "custom whitespace", equalizer: model.Equalizer{Enabled: true, Preset: "  "}, want: "On · Custom"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := equalizerProof(test.equalizer); got != test.want {
				t.Fatalf("equalizerProof() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestSpatialProof(t *testing.T) {
	tests := []struct {
		name  string
		stage model.Spatial
		want  string
	}{
		{name: "bypassed", stage: model.Spatial{Enabled: false, Preset: "Desk"}, want: "Bypassed"},
		{name: "preset", stage: model.Spatial{Enabled: true, Preset: "Left stage"}, want: "On · Left stage"},
		{name: "custom empty", stage: model.Spatial{Enabled: true}, want: "On · Custom"},
		{name: "custom whitespace", stage: model.Spatial{Enabled: true, Preset: "  "}, want: "On · Custom"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := spatialProof(test.stage); got != test.want {
				t.Fatalf("spatialProof() = %q, want %q", got, test.want)
			}
		})
	}
}
