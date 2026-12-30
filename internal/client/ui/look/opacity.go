package look

import (
	"gioui.org/op"
	"gioui.org/op/paint"
)

// Opacity is an opacity layer to Pop, or nothing where there was none to make.
type Opacity struct {
	stack   paint.OpacityStack
	layered bool
}

// PushOpacity is paint.PushOpacity without the layer at full opacity: Gio draws
// every layer off screen and copies it back, which software rendering pays for
// dearly, even when it changes nothing.
func PushOpacity(ops *op.Ops, opacity float32) Opacity {
	if opacity >= 1 {
		return Opacity{}
	}
	return Opacity{stack: paint.PushOpacity(ops, opacity), layered: true}
}

// Pop ends the layer.
func (o Opacity) Pop() {
	if o.layered {
		o.stack.Pop()
	}
}
