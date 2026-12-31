package settings

import (
	"image"
	"testing"

	"gioui.org/io/key"
	"gioui.org/layout"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"

	"github.com/ryoku-dev/ryotunes/internal/client/state"
)

// Signed out, the Subsonic row is as tall as another service's until asked for
// its sign-in form.
func TestSubsonicSignInStartsFolded(t *testing.T) {
	h := newHarness(t, image.Pt(900, 900))
	h.page.th = h.env.Th
	row := func(build func() layout.Widget) int {
		h.page.rowSection, h.page.rowCursor, h.page.slabStart = 0, 0, 0
		return h.frame(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return build()(gtx)
		}).Size.Y
	}
	tidal := row(func() layout.Widget { return h.page.tidalRow(h.env, state.State{}) })
	subsonic := func() layout.Widget { return h.page.subsonicRow(h.env, state.State{}) }
	if folded := row(subsonic); folded != tidal {
		t.Fatalf("folded Subsonic row is %d high, TIDAL's is %d", folded, tidal)
	}
	h.page.accounts.subsonicOpen = true
	if open := row(subsonic); open < 3*tidal {
		t.Fatalf("open Subsonic row is %d high, no room for the form", open)
	}
}

// Enter submits a field and leaves its text alone.
func TestEnterSubmitsAFieldWithoutTypingIntoIt(t *testing.T) {
	h := newHarness(t, image.Pt(400, 200))
	var field kit.TextField
	field.SetText("music.lan")
	pressed := false
	draw := func() {
		h.frame(func(gtx layout.Context) layout.Dimensions {
			pressed = entered(gtx, &field) || pressed
			return field.Layout(gtx, h.env.Th.Theme)
		})
	}
	draw()
	h.frame(func(gtx layout.Context) layout.Dimensions {
		field.Focus(gtx)
		return field.Layout(gtx, h.env.Th.Theme)
	})
	draw()
	h.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	draw()
	if !pressed || field.Text() != "music.lan" {
		t.Fatalf("pressed = %v, text = %q", pressed, field.Text())
	}
}

func TestPlainHTTPAddressesAreNoticed(t *testing.T) {
	for _, test := range []struct {
		server, alt string
		want        bool
	}{
		{"https://music.example.com", "", false},
		{"https://music.example.com", "music.lan", false},
		{"http://music.lan:4533", "", true},
		{"https://music.example.com", " HTTP://music.lan ", true},
		{"", "http://music.lan", true},
		{"http://127.0.0.1:4533", "http://localhost", false},
	} {
		if got := plainHTTP(test.server, test.alt); got != test.want {
			t.Errorf("plainHTTP(%q, %q) = %v, want %v", test.server, test.alt, got, test.want)
		}
	}
}
