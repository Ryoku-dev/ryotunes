package search

import (
	"context"
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	libtheme "github.com/ryoku-dev/ryoku/docs/lithic/library/go/theme"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// A search that matches songs and no artist or album by name has no top result;
// the All tab still shows the songs.
func TestAllShowsSongsWithoutATopResult(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	e := &env.Env{
		Th: look.NewTheme(palette.Signature(true), libtheme.Comfortable), Overlays: new(look.Overlays),
		Store: state.New(protocol.Snapshot{}), Go: func(run func(context.Context)) { run(context.Background()) },
	}
	p := New(env.Route{Kind: env.RouteSearch, Query: "love"}).(*page)
	height := func() int {
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(900, 900)}}
		return p.mixedLayout(e)(gtx).Size.Y
	}
	empty := height()
	p.mixed.result.Songs = []model.BrowseItem{{Kind: "song", ID: "1", Title: "Love"}}
	if with := height(); with <= empty {
		t.Fatalf("the songs are not drawn: %d high, %d without them", with, empty)
	}
}
