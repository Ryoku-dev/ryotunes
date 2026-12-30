package shell

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/model"
)

// TestPagesLayOutInEveryStyle lays out every page, and what opens over one, in the four
// styles at a normal and a narrow window, and checks that no button runs out of the window
// sideways or lies on another. RYOTUNES_SHOTS names a folder for a picture of each.
func TestPagesLayOutInEveryStyle(t *testing.T) {
	shots := os.Getenv("RYOTUNES_SHOTS")
	for _, name := range []string{"XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		t.Setenv(name, t.TempDir())
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	defer anim.SetReduce(anim.Reduced())

	track := model.Track{VideoID: "demo-track-1", Title: "Stone in the water", Artists: "Kite Assembly"}
	open := map[string]func(*uiShell, *env.Env){
		"menu": func(s *uiShell, e *env.Env) { s.itemMenu.OpenAt(e, env.MenuTarget{Track: &track}, image.Pt(120, 120)) },
		"cardmenu": func(s *uiShell, e *env.Env) {
			card := model.BrowseItem{Kind: "album", ID: "spotify:album:demo01", Title: "Record 1"}
			s.itemMenu.OpenAt(e, env.MenuTarget{Card: &card}, image.Pt(120, 120))
		},
		"share": func(s *uiShell, _ *env.Env) { s.itemMenu.OpenShare(track) },
		"add":   func(s *uiShell, _ *env.Env) { s.itemMenu.OpenAdd(track) },
		"new":   func(s *uiShell, _ *env.Env) { s.sidebar.OpenNewPlaylistDialog() },
		"confirm": func(_ *uiShell, e *env.Env) {
			e.Confirm("Clear the history?", "Saved songs stay on this computer.", "Clear", "", func() {})
		},
		"typed": func(_ *uiShell, e *env.Env) {
			e.Confirm("Delete Night signals?", "This cannot be undone.", "Delete", "Night signals", func() {})
		},
		"toast": func(_ *uiShell, e *env.Env) {
			e.Toast("The daemon is not answering", env.ToastError)
			e.Undoable("Removed from liked songs", func() {})
		},
		"sound": func(s *uiShell, _ *env.Env) { s.nav.OpenSound(image.Rect(400, 700, 440, 740)) },
		"sheet": func(s *uiShell, _ *env.Env) { s.nav.ToggleSidebar() },
	}
	names := []string{"home", "search", "library", "radio", "downloads", "recap", "settings", "diagnostics", "equalizer", "spatial", "artist", "album", "playlist", "list",
		"menu", "cardmenu", "share", "add", "new", "confirm", "typed", "toast", "sound", "sheet"}
	only := os.Getenv("RYOTUNES_ONLY")
	for _, style := range []string{"lithic", "material", "adwaita", "fluent"} {
		t.Setenv("LITHIC_DESIGN", style)
		runtime, err := startRuntime(Options{Demo: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(runtime.Close)
		for deadline := time.Now().Add(5 * time.Second); runtime.store.Snapshot().Provider == ""; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the demo data never came")
			}
		}
		for _, name := range names {
			for _, size := range []image.Point{{X: 1280, Y: 800}, {X: 480, Y: 760}} {
				if only != "" && !strings.Contains(only, name) {
					continue
				}
				if name == "sheet" {
					size.X = 860
				}
				t.Run(fmt.Sprintf("%s/%s/%d", style, name, size.X), func(t *testing.T) {
					layoutOnce(t, runtime, name, open[name], size, shots, style)
				})
			}
		}
	}
}

func layoutOnce(t *testing.T, runtime *clientRuntime, name string, open func(*uiShell, *env.Env), size image.Point, shots, style string) {
	route := name
	if open != nil {
		route = "playlist"
	}
	shell := newShell(runtime, initialRoute("", Options{Route: route}), env.PanelNone, false, size.X, size.Y)
	var operations op.Ops
	var router input.Router
	settle := 12
	if shots != "" {
		settle = 60
	}
	for frame := range settle {
		operations.Reset()
		shell.posts.Drain()
		theme := runtime.applyClientTheme(runtime.store.Snapshot().Client)
		anim.SetReduce(true)
		gtx := layout.Context{
			Ops: &operations, Now: time.Now(), Source: router.Source(),
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size),
		}
		e := shell.environment(gtx.Now, theme)
		act.PendingClipboard(gtx)
		paint.Fill(gtx.Ops, theme.R.Ground)
		shell.layout(gtx, e, float32(size.X))
		shell.layoutOverlays(gtx, e)
		router.Frame(&operations)
		if frame == 3 && open != nil {
			open(shell, e)
		}
		time.Sleep(5 * time.Millisecond)
	}
	var buttons []input.SemanticNode
	var walk func([]input.SemanticNode)
	walk = func(nodes []input.SemanticNode) {
		for _, node := range nodes {
			if node.Desc.Class == semantic.Button && !node.Desc.Bounds.Empty() {
				buttons = append(buttons, node)
				continue
			}
			walk(node.Children)
		}
	}
	walk(router.AppendSemantics(nil)[:1])
	if len(buttons) == 0 {
		t.Fatal("nothing to press")
	}
	called := func(node input.SemanticNode) string { return node.Desc.Label + node.Desc.Description }
	if open == nil {
		// what is scrolled under the player bar is out of sight
		foot := size.Y - 170
		for index, node := range buttons {
			box := node.Desc.Bounds
			if box.Max.Y > foot {
				continue
			}
			// the radio's chips scroll sideways
			if box.Max.X > size.X && box.Min.X < size.X && name != "radio" {
				t.Errorf("%q %v runs out of the window", called(node), box)
			}
			for _, other := range buttons[index+1:] {
				next := other.Desc.Bounds
				// a row may hold a button of its own
				if next.In(box) || box.In(next) || next.Max.Y > foot {
					continue
				}
				if over := box.Intersect(next); over.Dx() > 2 && over.Dy() > 2 {
					t.Errorf("%q %v lies on %q %v", called(node), box, called(other), next)
				}
			}
		}
	}
	if shots == "" {
		return
	}
	window, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Skip(err)
	}
	defer window.Release()
	picture := image.NewRGBA(image.Rectangle{Max: size})
	if err := window.Frame(&operations); err != nil {
		t.Fatal(err)
	}
	if err := window.Screenshot(picture); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(shots, fmt.Sprintf("%s-%s-%d.png", style, name, size.X)))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := png.Encode(file, picture); err != nil {
		t.Fatal(err)
	}
}
