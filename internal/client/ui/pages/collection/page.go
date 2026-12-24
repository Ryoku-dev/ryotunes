// Package collection is the page of the share cards made so far: every
// picture, video and GIF saved in Pictures/Ryotunes, newest first.
package collection

import (
	"bytes"
	"context"
	"image"
	_ "image/gif" // a GIF's first frame is its thumbnail
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"golang.org/x/image/draw"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/share"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/sheet"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/widgets"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
)

// Page lists the saved cards. It looks at the folder at most once a second
// and reads it again only when the folder changed.
type Page struct {
	route  env.Route
	scroll look.Scroller
	header widgets.Header
	reveal sheet.Reveal
	folder kit.Plaque
	cards  []*card
	byPath map[string]*card
	looked time.Time
	seen   time.Time
	// loads is how many thumbnails are being made, two at most
	loads int
}

// New makes the page.
func New(r env.Route) env.Page { return &Page{route: r, byPath: map[string]*card{}} }

// Title returns the page title.
func (p *Page) Title() string { return i18n.T("Collection") }

// Refresh reads the folder again (Ctrl R).
func (p *Page) Refresh(*env.Env) { p.looked, p.seen = time.Time{}, time.Time{} }

// Masthead says how far the grid is read.
func (p *Page) Masthead() (part, partGloss string, progress float32) {
	return "", "", p.scroll.Progress()
}

type card struct {
	saved
	thumb   paint.ImageOp
	size    image.Point
	loading bool
	failed  bool
	open    kit.Click
	copy    kit.IconPlaque
	remove  kit.IconPlaque
}

// saved is a card file: its song, shape and kind read from the name share
// gives it, "<artists> - <title> (<shape>).<ext>".
type saved struct {
	path, title, artists, shape string
	kind                        share.Kind
	when                        time.Time
}

func parseSaved(path string) (saved, bool) {
	name := filepath.Base(path)
	kind, ok := share.KindOf(name)
	if !ok || strings.HasPrefix(name, ".") {
		return saved{}, false
	}
	name = strings.TrimSuffix(name, filepath.Ext(name))
	s := saved{path: path, kind: kind, title: name}
	if at := strings.LastIndex(name, " ("); at > 0 && strings.HasSuffix(name, ")") {
		s.shape, s.title = name[at+2:len(name)-1], name[:at]
	}
	if artists, title, found := strings.Cut(s.title, " - "); found {
		s.artists, s.title = artists, title
	}
	return s, true
}

// scan is the folder's cards, newest first.
func scan(dir string) []saved {
	entries, _ := os.ReadDir(dir)
	out := make([]saved, 0, len(entries))
	for _, entry := range entries {
		s, ok := parseSaved(filepath.Join(dir, entry.Name()))
		if !ok || entry.IsDir() {
			continue
		}
		if info, err := entry.Info(); err == nil {
			s.when = info.ModTime()
		}
		out = append(out, s)
	}
	slices.SortStableFunc(out, func(a, b saved) int { return b.when.Compare(a.when) })
	return out
}

func (p *Page) rescan(gtx layout.Context) {
	if gtx.Now.Sub(p.looked) < time.Second {
		return
	}
	p.looked = gtx.Now
	dir := share.Dir()
	info, err := os.Stat(dir)
	if err != nil {
		p.cards, p.seen = nil, time.Time{}
		return
	}
	if info.ModTime().Equal(p.seen) {
		return
	}
	p.seen = info.ModTime()
	found := scan(dir)
	p.cards = p.cards[:0]
	kept := make(map[string]*card, len(found))
	for _, s := range found {
		c := p.byPath[s.path]
		if c == nil || !c.when.Equal(s.when) {
			c = &card{saved: s}
		}
		kept[s.path] = c
		p.cards = append(p.cards, c)
	}
	p.byPath = kept
}

// thumbWidth is a thumbnail's width in pixels, sharp on a tile at 2x.
// ponytail: every thumbnail stays in memory, about 1 MB each; load them by
// row if collections reach the hundreds.
const thumbWidth = 360

// thumbnail is the card's first look: the picture itself, a GIF's first
// frame, a video's frame at three seconds, when its lyric is on.
func thumbnail(path string, kind share.Kind) (image.Image, error) {
	if kind == share.Video {
		out, err := exec.Command("ffmpeg", "-v", "error", "-ss", "3", "-i", path, "-frames:v", "1",
			"-vf", "scale=360:-2", "-f", "image2pipe", "-c:v", "png", "-").Output()
		if err != nil {
			return nil, err
		}
		return png.Decode(bytes.NewReader(out))
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	src, _, err := image.Decode(file)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, thumbWidth, max(1, b.Dy()*thumbWidth/max(1, b.Dx()))))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst, nil
}

func (p *Page) load(e *env.Env, c *card) {
	if c.loading || c.failed || c.size != (image.Point{}) || p.loads >= 2 {
		return
	}
	c.loading, p.loads = true, p.loads+1
	path, kind := c.path, c.kind
	e.Go(func(context.Context) {
		img, err := thumbnail(path, kind)
		act.Dispatch(func() {
			c.loading, p.loads = false, p.loads-1
			if err != nil {
				c.failed = true
				return
			}
			c.thumb, c.size = paint.NewImageOp(img), img.Bounds().Size()
		})
	})
}

// Layout draws the head and the grid of cards.
func (p *Page) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.rescan(gtx)
	if p.folder.Clicked(gtx) {
		_ = os.MkdirAll(share.Dir(), 0o755)
		start(e, "xdg-open", share.Dir())
	}
	inset := look.ContentInset(e.Th.Class)
	width := gtx.Constraints.Max.X - 2*gtx.Dp(inset)
	gap := gtx.Dp(21)
	columns := max(1, (width+gap)/(gtx.Dp(200)+gap))
	rows := (len(p.cards) + columns - 1) / columns
	count := 1 + max(1, rows)
	return p.scroll.Layout(gtx, e.Th, count, func(gtx layout.Context, index int) layout.Dimensions {
		return p.reveal.Group(gtx, e.Th, index, func(gtx layout.Context) layout.Dimensions {
			if index == 0 {
				return layout.Inset{Top: e.Th.Sp.S2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return p.layoutHeader(gtx, e)
				})
			}
			if len(p.cards) == 0 {
				return widgets.EmptyState(e, look.Icon.Share, i18n.T("No cards yet"),
					i18n.T("Choose Share card on a song, or on the player, and save it. Your cards show here."))(gtx)
			}
			bottom := unit.Dp(21)
			if index == count-1 {
				bottom = inset
			}
			return layout.Inset{Left: inset, Right: inset, Bottom: bottom}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				row := p.cards[(index-1)*columns : min(len(p.cards), index*columns)]
				return p.layoutRow(gtx, e, row, columns, gap)
			})
		})
	})
}

func (p *Page) layoutHeader(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.header.Place = sheet.Collection
	p.folder.Kind, p.folder.Icon, p.folder.Label = kit.PlaqueQuiet, look.Icon.Folder, i18n.T("Open folder")
	return p.header.Layout(gtx, e, i18n.T("Collection"), i18n.T("The cards you made of your songs, ready to post again."),
		func(gtx layout.Context) layout.Dimensions { return p.folder.Layout(gtx, e.Th.Theme) })
}

func (p *Page) layoutRow(gtx layout.Context, e *env.Env, row []*card, columns, gap int) layout.Dimensions {
	width := (gtx.Constraints.Max.X - gap*(columns-1)) / columns
	height := 0
	for i, c := range row {
		cell := gtx
		cell.Constraints = layout.Exact(image.Pt(width, gtx.Constraints.Max.Y))
		cell.Constraints.Min.Y = 0
		offset := op.Offset(image.Pt(i*(width+gap), 0)).Push(gtx.Ops)
		dims := p.layoutCard(cell, e, c)
		offset.Pop()
		height = max(height, dims.Size.Y)
	}
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, height)}
}

// layoutCard is one card: its picture in a 3:4 plate, then the song, the
// artists and the shape, and its copy and delete actions.
func (p *Page) layoutCard(gtx layout.Context, e *env.Env, c *card) layout.Dimensions {
	th := e.Th
	if c.open.Clicked(gtx) {
		start(e, "xdg-open", c.path)
	}
	if c.copy.Clicked(gtx) {
		path, kind := c.path, c.kind
		e.Go(func(context.Context) {
			if err := share.Copy(path, kind); err != nil {
				e.Toast(err.Error(), env.ToastError)
				return
			}
			e.Toast(i18n.T("Copied. Paste it in a chat or a post."), env.ToastSuccess)
		})
	}
	if c.remove.Clicked(gtx) && e.Confirm != nil {
		path := c.path
		e.Confirm(i18n.T("Delete this card?"), i18n.T("Its file goes from Pictures/Ryotunes. The song stays in your library."), i18n.T("Delete"), "", func() {
			if err := os.Remove(path); err != nil {
				e.Toast(err.Error(), env.ToastError)
			}
			p.looked = time.Time{}
		})
	}
	p.load(e, c)
	width := gtx.Constraints.Max.X
	plate := image.Rect(0, 0, width, width*4/3)
	c.open.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		p.layoutPlate(gtx, e, c, plate)
		return layout.Dimensions{Size: plate.Size()}
	})
	words := op.Offset(image.Pt(0, plate.Dy()+gtx.Dp(13))).Push(gtx.Ops)
	text := gtx
	text.Constraints = layout.Constraints{Max: image.Pt(width, gtx.Constraints.Max.Y)}
	c.copy.Kind, c.copy.Icon, c.copy.Description, c.copy.Small = kit.PlaqueQuiet, look.Icon.Share, i18n.T("Copy"), true
	c.remove.Kind, c.remove.Icon, c.remove.Description, c.remove.Small = kit.PlaqueQuiet, look.Icon.Close, i18n.T("Delete"), true
	meta := c.kind.Name()
	if c.shape != "" && c.kind != share.GIF {
		meta = strings.ToLower(meta)
	}
	if c.shape != "" {
		meta = strings.ToUpper(c.shape[:1]) + c.shape[1:] + " " + meta
	}
	dims := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(text,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Label, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, c.title)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Detail, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, c.artists)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.NumSm(), Color: th.R.Fg3, MaxLines: 1}.Layout(gtx, th.Theme, meta)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.copy.Layout(gtx, th.Theme) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return c.remove.Layout(gtx, th.Theme) }),
	)
	words.Pop()
	return layout.Dimensions{Size: image.Pt(width, plate.Dy()+gtx.Dp(13)+dims.Size.Y)}
}

// layoutPlate sets the card's picture whole in the plate, on the card plane,
// with the hover wash over it.
func (p *Page) layoutPlate(gtx layout.Context, e *env.Env, c *card, plate image.Rectangle) {
	th := e.Th
	planes := th.Planes()
	if th.Engraved() {
		kit.Fill(gtx, th.Theme, plate, 0, planes.Card)
	} else {
		kit.FillPart(gtx, th.Theme, plate, th.Spec().Corner.Card, planes.Card)
	}
	if c.size != (image.Point{}) {
		pad := gtx.Dp(8)
		room := plate.Inset(pad)
		scale := min(float32(room.Dx())/float32(c.size.X), float32(room.Dy())/float32(c.size.Y))
		w, h := int(float32(c.size.X)*scale), int(float32(c.size.Y)*scale)
		at := image.Pt(room.Min.X+(room.Dx()-w)/2, room.Min.Y+(room.Dy()-h)/2)
		area := clip.Rect(image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}).Push(gtx.Ops)
		t := op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale)).Offset(f32.Pt(float32(at.X), float32(at.Y)))).Push(gtx.Ops)
		c.thumb.Filter = paint.FilterLinear
		c.thumb.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		t.Pop()
		area.Pop()
	}
	if c.open.Hovered() {
		kit.FillPart(gtx, th.Theme, plate, th.Spec().Corner.Card, palette.WithAlpha(th.R.Hover(), .6))
	}
}

// start runs a desktop opener and lets it go.
func start(e *env.Env, name string, args ...string) {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		e.Toast(i18n.Tf("Opening needs %s.", name), env.ToastError)
		return
	}
	go func() { _ = cmd.Wait() }()
}
