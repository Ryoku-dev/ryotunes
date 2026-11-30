package look

import (
	"image"
	"testing"
	"time"

	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func TestEditKeysDeleteWordsAndLines(t *testing.T) {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	var editor widget.Editor
	var ops op.Ops
	var router input.Router
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Now: time.Now(), Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(600, 200))}
		EditKeys(gtx, &editor)
		material.Editor(th, &editor, "").Layout(gtx)
		router.Frame(&ops)
	}
	frame()
	router.Source().Execute(key.FocusCmd{Tag: &editor})
	frame()

	cases := []struct {
		name      key.Name
		mods      key.Modifiers
		text      string
		caret     int
		want      string
		wantCaret int
	}{
		{key.NameDeleteBackward, key.ModCtrl, "daft punk  one more", 11, "daft one more", 5},
		{key.NameDeleteBackward, key.ModCtrl, "daft punk", 7, "daft nk", 5},
		{key.NameDeleteForward, key.ModCtrl, "daft punk  one more", 4, "daft  one more", 4},
		{key.NameDeleteForward, key.ModCtrl, "daft punk", 9, "daft punk", 9},
		{key.NameDeleteBackward, key.ModCtrl | key.ModShift, "daft punk one", 9, " one", 0},
		{key.NameDeleteForward, key.ModCtrl | key.ModShift, "daft punk one", 4, "daft", 4},
		{key.NameDeleteBackward, key.ModCtrl | key.ModShift, "first\nsecond line", 13, "first\nline", 6},
		{key.NameDeleteForward, key.ModCtrl | key.ModShift, "first\nsecond", 5, "firstsecond", 5},
	}
	for _, c := range cases {
		editor.SetText(c.text)
		editor.SetCaret(c.caret, c.caret)
		router.Queue(key.Event{Name: c.name, Modifiers: c.mods, State: key.Press}, key.Event{Name: c.name, Modifiers: c.mods, State: key.Release})
		frame()
		if got := editor.Text(); got != c.want {
			t.Errorf("%v %v on %q at %d = %q; want %q", c.mods, c.name, c.text, c.caret, got, c.want)
		} else if caret, _ := editor.Selection(); caret != c.wantCaret {
			t.Errorf("%v %v on %q at %d left the caret at %d; want %d", c.mods, c.name, c.text, c.caret, caret, c.wantCaret)
		}
	}

	editor.SetText("daft punk one")
	editor.SetCaret(5, 9)
	router.Queue(key.Event{Name: key.NameDeleteBackward, Modifiers: key.ModCtrl, State: key.Press})
	frame()
	if got := editor.Text(); got != "daft  one" {
		t.Errorf("Ctrl+Backspace over a selection = %q; want the selection gone", got)
	}
}
