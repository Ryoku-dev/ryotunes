package look

import (
	"testing"

	"gioui.org/op"
)

func TestOnlyAFadedDrawingMakesALayer(t *testing.T) {
	var ops op.Ops
	for opacity, layered := range map[float32]bool{1: false, 1.2: false, .99: true, 0: true} {
		layer := PushOpacity(&ops, opacity)
		if layer.layered != layered {
			t.Errorf("opacity %v: layer %v, want %v", opacity, layer.layered, layered)
		}
		layer.Pop()
	}
}
