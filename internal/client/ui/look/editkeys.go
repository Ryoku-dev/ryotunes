package look

import (
	"unicode"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
)

// EditKeys gives each editor the Linux word and line deletes: Ctrl+Backspace and
// Ctrl+Delete take the word before or after the caret, with Shift the rest of the line.
// Gio 0.10 reads Ctrl as its shortcut modifier on Linux and drops these keys, so call
// this before the editors lay out, while the keys are still queued.
//
// It also keeps a plain / and Space from the window's shortcuts while an editor has the
// keyboard. The character itself arrives as an edit, so there is nothing else to do.
func EditKeys(gtx layout.Context, editors ...*widget.Editor) {
	for _, editor := range editors {
		for {
			raw, ok := gtx.Event(
				key.Filter{Focus: editor, Name: key.NameDeleteBackward, Required: key.ModCtrl, Optional: key.ModShift},
				key.Filter{Focus: editor, Name: key.NameDeleteForward, Required: key.ModCtrl, Optional: key.ModShift},
				key.Filter{Focus: editor, Name: "/"},
				key.Filter{Focus: editor, Name: key.NameSpace},
			)
			if !ok {
				break
			}
			pressed, ok := raw.(key.Event)
			if !ok || pressed.State != key.Press || editor.ReadOnly {
				continue
			}
			switch pressed.Name {
			case key.NameDeleteBackward, key.NameDeleteForward:
				editDelete(editor, pressed.Name == key.NameDeleteForward, pressed.Modifiers.Contain(key.ModShift))
			}
		}
	}
}

// editDelete removes the selection if there is one, otherwise the word or line part on
// one side of the caret. A word is the run of non-space after any spaces next to the caret.
func editDelete(editor *widget.Editor, forward, line bool) {
	start, end := editor.Selection()
	if start == end {
		runes := []rune(editor.Text())
		end = editReach(runes, start, forward, line)
	}
	editor.SetCaret(start, end)
	editor.Insert("")
}

func editReach(runes []rune, caret int, forward, line bool) int {
	step, at := -1, caret
	if forward {
		step = 1
	}
	inside := func() bool { return (forward && at < len(runes)) || (!forward && at > 0) }
	next := func() rune {
		if forward {
			return runes[at]
		}
		return runes[at-1]
	}
	if line {
		for inside() && next() != '\n' {
			at += step
		}
		if at == caret && inside() {
			at += step
		}
		return at
	}
	for inside() && unicode.IsSpace(next()) {
		at += step
	}
	for inside() && !unicode.IsSpace(next()) {
		at += step
	}
	return at
}
