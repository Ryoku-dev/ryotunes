package shell

import (
	"context"
	"image"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
)

// A / or a space typed into a field is text, on a page and in a dialog alike. Without a
// field they search and pause.
func TestTypingInAFieldIsNotAShortcut(t *testing.T) {
	for _, place := range []string{"page", "dialog"} {
		t.Run(place, func(t *testing.T) {
			nav := newNavigator(env.Route{Kind: env.RouteHome}, env.PanelNone, false, nil)
			pauses := 0
			e := &env.Env{
				Th: look.NewTheme(palette.Signature(true), libtheme.Comfortable), Nav: nav,
				Go: func(func(context.Context)) { pauses++ },
			}
			var shell uiShell
			var field kit.TextField
			var operations op.Ops
			var router input.Router
			frame := func() {
				operations.Reset()
				gtx := layout.Context{
					Ops: &operations, Now: time.Now(), Source: router.Source(),
					Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(400, 200)),
				}
				draw := func() {
					look.EditKeys(gtx, &field.Editor)
					field.Layout(gtx, e.Th.Theme)
				}
				if place == "page" {
					draw()
				}
				shell.handleKeys(gtx, e)
				if place == "dialog" {
					draw()
				}
				shell.handleTypedKeys(gtx, e)
				router.Frame(&operations)
			}
			typeBoth := func() {
				for _, typed := range []struct {
					name key.Name
					text string
				}{{"/", "/"}, {key.NameSpace, " "}} {
					router.Queue(key.Event{Name: typed.name, State: key.Press})
					caret := field.Len()
					router.Queue(key.EditEvent{Range: key.Range{Start: caret, End: caret}, Text: typed.text})
					frame()
				}
			}
			frame()
			typeBoth()
			if !nav.takeSearchFocus() || pauses != 1 {
				t.Fatalf("with no field focused / and Space should search and pause once, paused %d times", pauses)
			}
			router.Source().Execute(key.FocusCmd{Tag: &field.Editor})
			frame()
			typeBoth()
			if nav.takeSearchFocus() || pauses != 1 {
				t.Fatalf("typing in the field ran a shortcut, paused %d times", pauses)
			}
			if field.Text() != "/ " {
				t.Fatalf("the field holds %q, want %q", field.Text(), "/ ")
			}
		})
	}
}
