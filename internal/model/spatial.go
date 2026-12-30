package model

import "encoding/json"

// The spatial stage's limits: X runs from the hard left (-1) to the hard right
// (+1); Depth runs from far behind the listener (-1) through the listener (0)
// to far in front (+1).
const (
	SpatialMinX     = -1.0
	SpatialMaxX     = 1.0
	SpatialMinDepth = -1.0
	SpatialMaxDepth = 1.0
)

// SpatialPoint is one source's place on the stage: its side and its depth
// around the listener.
type SpatialPoint struct {
	X     float64 `json:"x"`
	Depth float64 `json:"depth"`
}

// SpatialBand names the source a placement addresses: the whole mix or one of
// the three frequency bands when the stage is split.
type SpatialBand uint8

const (
	BandMix SpatialBand = iota
	BandLow
	BandMid
	BandHigh
)

// Spatial is the 2D placement of the music around the listener: X is its side
// on the stage and Depth how far in front of (positive) or behind (negative)
// the listener it sits. Split sends low, mid and high frequencies to their own
// placements. Preset names the placement it was loaded from and is cleared by
// any edit.
type Spatial struct {
	Enabled bool         `json:"enabled"`
	X       float64      `json:"x"`
	Depth   float64      `json:"depth"`
	Preset  string       `json:"preset,omitempty"`
	Split   bool         `json:"split,omitempty"`
	Low     SpatialPoint `json:"low"`
	Mid     SpatialPoint `json:"mid"`
	High    SpatialPoint `json:"high"`
}

// SpatialPreset is a named placement: a built-in one or one the listener saved.
type SpatialPreset struct {
	Name    string       `json:"name"`
	Builtin bool         `json:"builtin,omitempty"`
	X       float64      `json:"x"`
	Depth   float64      `json:"depth"`
	Split   bool         `json:"split,omitempty"`
	Low     SpatialPoint `json:"low"`
	Mid     SpatialPoint `json:"mid"`
	High    SpatialPoint `json:"high"`
}

// Point returns the placement a band addresses; BandMix is the whole mix.
func (s Spatial) Point(band SpatialBand) SpatialPoint {
	switch band {
	case BandLow:
		return s.Low
	case BandMid:
		return s.Mid
	case BandHigh:
		return s.High
	default:
		return SpatialPoint{X: s.X, Depth: s.Depth}
	}
}

// SetPoint replaces the placement a band addresses. While the stage is not
// split, moving the whole mix moves all three bands with it, so splitting
// afterwards starts with the bands where the mix is and a split layout is
// kept only while the mix stays put.
func (s *Spatial) SetPoint(band SpatialBand, point SpatialPoint) {
	switch band {
	case BandLow:
		s.Low = point
	case BandMid:
		s.Mid = point
	case BandHigh:
		s.High = point
	default:
		s.X, s.Depth = point.X, point.Depth
		if !s.Split {
			s.Low, s.Mid, s.High = point, point, point
		}
	}
}

// UnmarshalJSON reads a placement, taking the legacy positive "distance" as
// the depth in front of the listener.
func (s *Spatial) UnmarshalJSON(data []byte) error {
	var wire struct {
		Enabled  bool         `json:"enabled"`
		X        float64      `json:"x"`
		Depth    *float64     `json:"depth"`
		Distance *float64     `json:"distance"`
		Preset   string       `json:"preset,omitempty"`
		Split    bool         `json:"split,omitempty"`
		Low      SpatialPoint `json:"low"`
		Mid      SpatialPoint `json:"mid"`
		High     SpatialPoint `json:"high"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*s = Spatial{
		Enabled: wire.Enabled, X: wire.X, Depth: legacyDepth(wire.Depth, wire.Distance),
		Preset: wire.Preset, Split: wire.Split, Low: wire.Low, Mid: wire.Mid, High: wire.High,
	}
	return nil
}

// UnmarshalJSON reads a saved preset with the same legacy distance fallback.
func (p *SpatialPreset) UnmarshalJSON(data []byte) error {
	var wire struct {
		Name     string       `json:"name"`
		Builtin  bool         `json:"builtin,omitempty"`
		X        float64      `json:"x"`
		Depth    *float64     `json:"depth"`
		Distance *float64     `json:"distance"`
		Split    bool         `json:"split,omitempty"`
		Low      SpatialPoint `json:"low"`
		Mid      SpatialPoint `json:"mid"`
		High     SpatialPoint `json:"high"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*p = SpatialPreset{
		Name: wire.Name, Builtin: wire.Builtin, X: wire.X, Depth: legacyDepth(wire.Depth, wire.Distance),
		Split: wire.Split, Low: wire.Low, Mid: wire.Mid, High: wire.High,
	}
	return nil
}

func legacyDepth(depth, distance *float64) float64 {
	if depth != nil {
		return *depth
	}
	if distance != nil {
		return *distance
	}
	return 0
}
