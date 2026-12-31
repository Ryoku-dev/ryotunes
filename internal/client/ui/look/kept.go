package look

import (
	"sync"

	"gioui.org/op"
	"gioui.org/op/clip"
)

// Gio caches a path's GPU data by where it was recorded, so a shape recorded in
// the frame's ops is rebuilt every frame. These keep their own ops. Gio's cache
// key points at them, so dropping one cannot hand its address to another shape.
var (
	keptMu sync.Mutex
	kept   = map[any]clip.PathSpec{}
)

// shortcut: drops everything when full, use an LRU if rebuilding shows while resizing.
const keptLimit = 512

// Keep returns the shape built for key, building it once. The key must hold all
// that decides the outline.
func Keep(key any, build func(*op.Ops) clip.PathSpec) clip.PathSpec {
	keptMu.Lock()
	defer keptMu.Unlock()
	if spec, ok := kept[key]; ok {
		return spec
	}
	if len(kept) >= keptLimit {
		clear(kept)
	}
	spec := build(new(op.Ops))
	kept[key] = spec
	return spec
}
