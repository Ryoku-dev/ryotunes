package model

// The spatial stage's limits: X runs from the hard left (-1) to the hard right
// (+1), Distance from at the listener (0) to the back of the room (1).
const (
	SpatialMinX        = -1.0
	SpatialMaxX        = 1.0
	SpatialMinDistance = 0.0
	SpatialMaxDistance = 1.0
)

// Spatial is the 2D placement of the music around the listener: X is its side
// on the stage and Distance how far away it sits. Preset names the placement
// it was loaded from and is cleared by any edit.
type Spatial struct {
	Enabled  bool    `json:"enabled"`
	X        float64 `json:"x"`
	Distance float64 `json:"distance"`
	Preset   string  `json:"preset,omitempty"`
}

// SpatialPreset is a named placement: a built-in one or one the listener saved.
type SpatialPreset struct {
	Name     string  `json:"name"`
	Builtin  bool    `json:"builtin,omitempty"`
	X        float64 `json:"x"`
	Distance float64 `json:"distance"`
}
