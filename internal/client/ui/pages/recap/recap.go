// Package recap tells the week of listening the daemon counted locally.
package recap

import (
	"image"
	"strconv"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/pages/pagesheet"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/sheet"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/widgets"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// Page is the week's story: what the machine heard, counted on the machine.
type Page struct {
	scroll  look.Scroller
	header  widgets.Header
	strip   pagesheet.Strip
	reveal  sheet.Reveal
	retry   kit.Plaque
	bars    [7]anim.Spring
	recap   model.WeekRecap
	loaded  bool
	loading bool
	err     string
	request uint64
	rows    map[string]*recapRow
}

// recapRow retains one top song's hover and press.
type recapRow struct {
	click kit.Click
	wash  look.RowWash
}

func New(route env.Route) env.Page {
	return &Page{rows: make(map[string]*recapRow)}
}

func (p *Page) Title() string { return "Recap" }

// Refresh re-reads the ledger (Ctrl R).
func (p *Page) Refresh(e *env.Env) { p.load(e, true) }

func (p *Page) load(e *env.Env, force bool) {
	if p.loading || (p.loaded && !force) {
		return
	}
	p.loading = true
	p.err = ""
	p.request++
	request := p.request
	act.Call[model.WeekRecap](e, protocol.MethodWeekRecap, protocol.Null{}, func(recap model.WeekRecap, err error) {
		if err != nil {
			p.err = err.Error()
		} else {
			p.recap = recap
		}
		if request == p.request {
			p.loading = false
			p.loaded = true
			p.armBars()
		}
	})
}

// armBars points the seven day bars at their fractions once, when the
// story lands: they spring up on arrival and then stand still.
func (p *Page) armBars() {
	if !p.recap.Have {
		return
	}
	maxMs := int64(1)
	for _, ms := range p.recap.Days {
		if ms > maxMs {
			maxMs = ms
		}
	}
	for day, ms := range p.recap.Days {
		p.bars[day].Omega = 12
		p.bars[day].Snap(0)
		fraction := float32(ms) / float32(maxMs)
		if ms > 0 {
			fraction = max(fraction, .04)
		}
		p.bars[day].Set(fraction)
	}
}

func (p *Page) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.load(e, false)
	if p.retry.Clicked(gtx) {
		p.load(e, true)
	}
	inset := unit.Dp(21)
	children := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			p.header.Place = sheet.Recap
			p.header.Part = ""
			p.header.Sentence = true
			p.strip.Set(0, "Minutes", int(p.recap.TotalMs/60_000), p.loaded)
			p.strip.Set(1, "Plays", p.recap.Plays, p.loaded)
			p.strip.Set(2, "Songs", p.recap.SongCount, p.loaded)
			p.strip.Set(3, "Artists", p.recap.ArtistCount, p.loaded)
			p.header.Specs = p.strip.Specs(p.loaded)
			return p.header.Layout(gtx, e, "Recap", "Your week in music, counted on this machine.", nil)
		},
	}
	stateIndex := -1
	switch {
	case p.loading && !p.loaded:
		children = append(children, widgets.Skeleton(e, widgets.LoadingTable))
	case p.err != "" && !p.loaded:
		stateIndex = len(children)
		children = append(children, widgets.Failed(e, p.err, &p.retry))
	case !p.recap.Have:
		stateIndex = len(children)
		children = append(children, widgets.EmptyState(e, look.Icon.Sparkle, "Not enough of a week yet",
			"Five minutes of listening makes a story. The ledger counts what you actually heard, here on this machine; nothing is uploaded."))
	default:
		children = append(children,
			p.weekShape(e),
			p.songs(e),
			p.artists(e),
			p.firstHeard(e),
			p.hours(e),
			p.footnote(e),
		)
	}
	return widgets.InsidePaneStroke(gtx, e.Th, func(gtx layout.Context) layout.Dimensions {
		return p.scroll.Layout(gtx, e.Th, len(children), func(gtx layout.Context, index int) layout.Dimensions {
			return p.reveal.Group(gtx, e.Th, index, func(gtx layout.Context) layout.Dimensions {
				if index == 0 || index == stateIndex {
					return children[index](gtx)
				}
				return layout.Inset{Right: inset, Bottom: 21, Left: inset}.Layout(gtx, children[index])
			})
		})
	})
}

// weekShape draws the seven day bars: the week's silhouette, busiest day lit.
func (p *Page) weekShape(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.RuledHead(gtx, e, "The week's shape", dayRange(p.recap.FirstDate), nil)
			}),
			layout.Rigid(p.barsRow(e)),
		)
	}
}

func (p *Page) barsRow(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		th := e.Th
		lane := gtx.Dp(88)
		height := lane + gtx.Dp(20)
		size := image.Pt(gtx.Constraints.Max.X, height)
		gtx.Constraints = layout.Exact(size)
		width := size.X / 7
		peak := 0
		for day, ms := range p.recap.Days {
			if ms > p.recap.Days[peak] {
				peak = day
			}
		}
		for day := range 7 {
			stack := op.Offset(image.Pt(day*width, 0)).Push(gtx.Ops)
			cell := gtx
			cell.Constraints = layout.Exact(image.Pt(width, height))
			p.drawBar(cell, th, day, width, lane, peak)
			stack.Pop()
		}
		return layout.Dimensions{Size: size}
	}
}

func (p *Page) drawBar(gtx layout.Context, th *look.Theme, day, width, lane, peak int) {
	fraction := p.bars[day].Value(gtx)
	tall := int(float32(lane) * fraction)
	if tall < 2 && p.recap.Days[day] > 0 {
		tall = 2
	}
	barWidth := max(width-gtx.Dp(14), gtx.Dp(6))
	x := (width - barWidth) / 2
	ink := palette.WithAlpha(th.R.Fg3, .55)
	if day == peak && p.recap.Days[day] > 0 {
		ink = th.Accent.Ink
	}
	bounds := image.Rect(x, lane-tall, x+barWidth, lane)
	cut := gtx.Dp(th.Cut.Token)
	path := kit.Shape(gtx, th.Theme, bounds, cut, cut, cut, cut)
	paint.FillShape(gtx.Ops, ink, clip.Outline{Path: path}.Op())
	label := weekdayOf(p.recap.FirstDate, day)
	cell := gtx
	cell.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(28), gtx.Dp(16))}
	stack := op.Offset(image.Pt((width-gtx.Dp(28))/2, lane+gtx.Dp(4))).Push(gtx.Ops)
	kit.Label{Style: th.T.MonoSm, Color: th.R.Fg3, MaxLines: 1}.Layout(cell, th.Theme, label)
	stack.Pop()
}

// songs lists what the week kept playing; a row plays its song.
func (p *Page) songs(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if len(p.recap.Songs) == 0 {
			return layout.Dimensions{}
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.RuledHead(gtx, e, "Songs that stayed", strconv.Itoa(len(p.recap.Songs)), nil)
			}),
		}
		for index, song := range p.recap.Songs {
			row := p.rowFor(song.Track.VideoID)
			ordinal := index + 1
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.drawSong(gtx, e, row, ordinal, song)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
}

func (p *Page) rowFor(id string) *recapRow {
	if p.rows[id] == nil {
		p.rows[id] = &recapRow{}
	}
	return p.rows[id]
}

func (p *Page) drawSong(gtx layout.Context, e *env.Env, row *recapRow, ordinal int, song model.RecapTrack) layout.Dimensions {
	th := e.Th
	height := gtx.Dp(56)
	size := image.Pt(gtx.Constraints.Max.X, height)
	row.wash.Update(gtx, th, row.click.Hovered(), row.click.Pressed())
	dims := row.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bounds := image.Rectangle{Max: size}
		row.wash.Paint(gtx, th, bounds, gtx.Dp(th.Cut.Small))
		lean := op.Offset(image.Pt(int(row.wash.Lean(gtx)), 0)).Push(gtx.Ops)
		defer lean.Pop()
		ordinalCell := gtx
		ordinalCell.Constraints = layout.Exact(image.Pt(gtx.Dp(24), gtx.Dp(16)))
		stack := op.Offset(image.Pt(gtx.Dp(13), (height-gtx.Dp(16))/2)).Push(gtx.Ops)
		kit.Label{Style: th.T.MonoSm, Color: th.R.Fg3, MaxLines: 1}.Layout(ordinalCell, th.Theme, strconv.Itoa(ordinal))
		stack.Pop()
		artStack := op.Offset(image.Pt(gtx.Dp(47), (height-gtx.Dp(40))/2)).Push(gtx.Ops)
		look.Art(gtx, th, e.Art, thumbnailURL(song.Track), image.Pt(gtx.Dp(40), gtx.Dp(40)), look.Shape{Cut: 6})
		artStack.Pop()
		textX := gtx.Dp(99)
		timeWidth := gtx.Dp(110)
		textCell := gtx
		textCell.Constraints = layout.Constraints{Max: image.Pt(max(0, size.X-textX-timeWidth-gtx.Dp(13)), height)}
		textStack := op.Offset(image.Pt(textX, 0)).Push(gtx.Ops)
		layout.Center.Layout(textCell, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Row, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, song.Track.Title)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Detail, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, song.Track.Artists)
				}),
			)
		})
		textStack.Pop()
		timeCell := gtx
		timeCell.Constraints = layout.Exact(image.Pt(timeWidth, height))
		timeStack := op.Offset(image.Pt(size.X-timeWidth-gtx.Dp(13), 0)).Push(gtx.Ops)
		layout.Center.Layout(timeCell, func(gtx layout.Context) layout.Dimensions {
			return kit.Label{Style: th.T.Mono, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, listenTime(song.Ms))
		})
		timeStack.Pop()
		if gtx.Focused(&row.click.Clickable) {
			kit.FocusRing(gtx, th.Theme, bounds, gtx.Dp(th.Cut.Small))
		}
		return layout.Dimensions{Size: size}
	})
	if row.click.Clicked(gtx) {
		act.Play(e, song.Track)
	}
	return dims
}

// artists lists the week's voices, by time heard.
func (p *Page) artists(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if len(p.recap.Artists) == 0 {
			return layout.Dimensions{}
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.RuledHead(gtx, e, "Your hands were on", strconv.Itoa(len(p.recap.Artists)), nil)
			}),
		}
		for _, artist := range p.recap.Artists {
			line := artist
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				th := e.Th
				height := gtx.Dp(34)
				size := image.Pt(gtx.Constraints.Max.X, height)
				gtx.Constraints = layout.Exact(size)
				nameCell := gtx
				nameCell.Constraints = layout.Constraints{Max: image.Pt(size.X/2, height)}
				nameStack := op.Offset(image.Pt(gtx.Dp(13), 0)).Push(gtx.Ops)
				layout.Center.Layout(nameCell, func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Label, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, line.Name)
				})
				nameStack.Pop()
				trailing := listenTime(line.Ms) + " · " + strconv.Itoa(line.Songs) + " songs"
				timeCell := gtx
				timeCell.Constraints = layout.Constraints{Max: image.Pt(size.X/2, height)}
				timeStack := op.Offset(image.Pt(size.X/2, 0)).Push(gtx.Ops)
				layout.E.Layout(timeCell, func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Mono, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, trailing)
				})
				timeStack.Pop()
				return layout.Dimensions{Size: size}
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
}

// firstHeard names the songs the week introduced.
func (p *Page) firstHeard(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if p.recap.NewSongs == 0 {
			return layout.Dimensions{}
		}
		var fresh []model.RecapTrack
		for _, song := range p.recap.Songs {
			if song.New {
				fresh = append(fresh, song)
			}
		}
		if len(fresh) == 0 {
			return layout.Dimensions{}
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.RuledHead(gtx, e, "First heard this week", strconv.Itoa(p.recap.NewSongs), nil)
			}),
		}
		for _, song := range fresh {
			line := song
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				th := e.Th
				height := gtx.Dp(34)
				size := image.Pt(gtx.Constraints.Max.X, height)
				gtx.Constraints = layout.Exact(size)
				nameCell := gtx
				nameCell.Constraints = layout.Constraints{Max: image.Pt(size.X/2, height)}
				nameStack := op.Offset(image.Pt(gtx.Dp(13), 0)).Push(gtx.Ops)
				layout.Center.Layout(nameCell, func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Label, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, line.Track.Title)
				})
				nameStack.Pop()
				artistCell := gtx
				artistCell.Constraints = layout.Constraints{Max: image.Pt(size.X/2, height)}
				artistStack := op.Offset(image.Pt(size.X/2, 0)).Push(gtx.Ops)
				layout.E.Layout(artistCell, func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Detail, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, line.Track.Artists)
				})
				artistStack.Pop()
				return layout.Dimensions{Size: size}
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
}

// hours draws when the week listened, once enough was counted to tell.
func (p *Page) hours(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if p.recap.Hours == nil {
			return layout.Dimensions{}
		}
		maxMs := int64(1)
		for _, ms := range p.recap.Hours {
			if ms > maxMs {
				maxMs = ms
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.RuledHead(gtx, e, "When you listened", hourLabel(p.recap.PeakHour), nil)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				th := e.Th
				lane := gtx.Dp(34)
				height := lane + gtx.Dp(16)
				size := image.Pt(gtx.Constraints.Max.X, height)
				gtx.Constraints = layout.Exact(size)
				width := size.X / 24
				for hour := range 24 {
					fraction := float32(p.recap.Hours[hour]) / float32(maxMs)
					tall := max(int(float32(lane)*fraction), boolHeight(p.recap.Hours[hour] > 0))
					barWidth := max(width-gtx.Dp(3), 1)
					x := hour*width + (width-barWidth)/2
					ink := palette.WithAlpha(th.R.Fg3, .5)
					if hour == p.recap.PeakHour {
						ink = th.Accent.Ink
					}
					bounds := image.Rect(x, lane-tall, x+barWidth, lane)
					paint.FillShape(gtx.Ops, ink, clip.RRect{Rect: bounds, NW: 1, NE: 1, SE: 1, SW: 1}.Op(gtx.Ops))
				}
				mark := func(hour int) {
					cell := gtx
					cell.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(30), gtx.Dp(14))}
					stack := op.Offset(image.Pt(hour*width, lane+gtx.Dp(2))).Push(gtx.Ops)
					kit.Label{Style: th.T.MonoSm, Color: th.R.Fg3, MaxLines: 1}.Layout(cell, th.Theme, strconv.Itoa(hour))
					stack.Pop()
				}
				mark(0)
				mark(6)
				mark(12)
				mark(18)
				return layout.Dimensions{Size: size}
			}),
		)
	}
}

func boolHeight(on bool) int {
	if on {
		return 1
	}
	return 0
}

// footnote says where the numbers come from, because it matters.
func (p *Page) footnote(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 13}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return kit.Label{Style: e.Th.T.Detail, Color: e.Th.R.Fg3, MaxLines: 2}.Layout(gtx, e.Th.Theme,
				"Everything here was counted on this machine, from what the player actually heard. Nothing was uploaded.")
		})
	}
}

func thumbnailURL(track model.Track) string {
	if track.Thumbnail != nil {
		return *track.Thumbnail
	}
	return ""
}

func dayRange(first string) string {
	start, err := time.Parse(time.DateOnly, first)
	if err != nil {
		return ""
	}
	return start.Format("Jan 2") + " - " + start.AddDate(0, 0, 6).Format("Jan 2")
}

func weekdayOf(first string, offset int) string {
	start, err := time.Parse(time.DateOnly, first)
	if err != nil {
		return ""
	}
	return start.AddDate(0, 0, offset).Format("Mon")[:1]
}

func hourLabel(hour int) string {
	if hour < 0 {
		return ""
	}
	return "mostly " + strconv.Itoa(hour) + ":00"
}

// listenTime says a duration the way a person would: hours when there are
// hours, minutes when there are minutes, seconds for a shy first week.
func listenTime(ms int64) string {
	minutes := ms / 60_000
	if minutes >= 60 {
		return strconv.FormatInt(minutes/60, 10) + " h " + pad2(int(minutes%60)) + " min"
	}
	if minutes >= 1 {
		return strconv.FormatInt(minutes, 10) + " min"
	}
	return strconv.FormatInt(ms/1000, 10) + " s"
}

func pad2(v int) string {
	if v < 10 {
		return "0" + strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}
