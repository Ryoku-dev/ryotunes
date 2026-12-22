package settings

import (
	"image"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

func TestLocalFolderExclusionControl(t *testing.T) {
	h := newHarness(t, image.Pt(850, 640))
	h.page.local.library = model.LocalLibrary{Folders: []string{"/music/A"}, Excluded: []string{"/music/A/Old"}}
	h.page.local.loaded = true
	var confirmations, errors int
	h.env.Confirm = func(title, body, action, _ string, _ func()) {
		confirmations++
		if title != "Exclude Disc?" || action != "Exclude" || !strings.Contains(body, "Files stay on disk") {
			t.Errorf("unexpected confirmation: %s / %s / %s", title, body, action)
		}
	}
	h.env.Toast = func(_ string, kind env.ToastKind) {
		if kind == env.ToastError {
			errors++
		}
	}
	section := h.section("local")
	h.frame(section)
	var exclude image.Rectangle
	var walk func([]input.SemanticNode)
	walk = func(nodes []input.SemanticNode) {
		for _, node := range nodes {
			if node.Desc.Class == semantic.Button && node.Desc.Label == "Exclude" {
				exclude = node.Desc.Bounds
			}
			walk(node.Children)
		}
	}
	walk(h.router.AppendSemantics(nil))
	if exclude.Empty() {
		t.Fatal("no accessible Exclude button")
	}
	var visible bool
	for _, row := range h.page.rows[sectionIndex("local")] {
		visible = visible || (strings.Contains(row.spec.title, "restore") && row.spec.detail == "/music/A/Old")
	}
	if !visible {
		t.Fatal("excluded path has no restore instructions")
	}
	for _, path := range []string{"/music/A", "/music/AB/Disc", "/music/A/Disc"} {
		h.page.local.path.field.SetText(path)
		h.click(f32.Pt(float32(exclude.Min.X+exclude.Dx()/2), float32(exclude.Min.Y+exclude.Dy()/2)))
		h.frame(section)
	}
	if confirmations != 1 || errors != 2 || h.page.local.busy {
		t.Fatalf("confirmations=%d errors=%d busy=%v", confirmations, errors, h.page.local.busy)
	}
}
