// Package recap tells the week of listening the daemon counted locally.
package recap

import (
	"image"
	"math"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/tokens"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/pages/pagesheet"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/sheet"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/widgets"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// weekSource names the queue this page plays, so the plaque knows it.
const weekSource = "Your week"

// Page is the week's story: what the machine heard, counted on the machine.
type Page struct {
	scroll   look.Scroller
	header   widgets.Header
	strip    pagesheet.Strip
	reveal   sheet.Reveal
	retry    kit.Plaque
	play     kit.Plaque
	up       look.CountUp
	recap    model.WeekRecap
	loaded   bool
	loading  bool
	err      string
	request  uint64
	revision uint64
	reel     reel
	rows     map[string]*recapRow
}

// recapRow retains one row's hover and press.
type recapRow struct {
	click kit.Click
	wash  look.RowWash
}

func New(route env.Route) env.Page {
	p := &Page{rows: make(map[string]*recapRow)}
	p.reel.pending = -1
	if route.Params != "" {
		rest := route.Params
		index := 0
		if head, tail, found := strings.Cut(rest, ":"); found {
			rest = head
			index, _ = strconv.Atoi(tail)
		}
		if rest == "reel" {
			p.reel.openAt(time.Now(), index)
		}
	}
	return p
}

// trackByArtist finds the week's loudest song by one artist, for the
// voice-of-the-week page's sound.
func (p *Page) trackByArtist(name string) *model.Track {
	for _, song := range p.recap.Songs {
		if song.Track.Artists == name {
			track := song.Track
			return &track
		}
	}
	return nil
}

func (p *Page) Title() string { return i18n.T("Recap") }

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
			p.revision++
		}
	})
}

func (p *Page) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	p.load(e, false)
	if p.retry.Clicked(gtx) {
		p.load(e, true)
	}
	if p.reel.open && p.loaded {
		p.reel.build(p, e, p.revision)
		dims := p.reel.Layout(gtx, e, p)
		if !p.reel.open {
			return p.Layout(gtx, e)
		}
		return dims
	}
	inset := unit.Dp(21)
	children := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			p.header.Place = sheet.Recap
			p.header.Part = ""
			p.header.Sentence = true
			p.strip.Set(0, i18n.T("Minutes"), int(p.recap.TotalMs/60_000), p.loaded)
			p.strip.Set(1, i18n.T("Plays"), p.recap.Plays, p.loaded)
			p.strip.Set(2, i18n.T("Songs"), p.recap.SongCount, p.loaded)
			p.strip.Set(3, i18n.T("Artists"), p.recap.ArtistCount, p.loaded)
			p.header.Specs = p.strip.Specs(e.Th, p.loaded)
			return p.header.Layout(gtx, e, i18n.T("Recap"), i18n.T("Your week in music, counted on this machine."), nil)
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
		children = append(children, widgets.EmptyState(e, look.Icon.Sparkle, i18n.T("Not enough of a week yet"),
			i18n.T("Five minutes of listening makes a story. The ledger counts what you actually heard, here on this machine; nothing is uploaded.")))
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

// weekShape is the week as the house draws a series: a figure that counts
// up, the delta against last week in one sentence, and the days engraved
// the way Home's readings are. Its head carries the way to play the week.
func (p *Page) weekShape(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		th := e.Th
		fraction := p.up.Fraction(gtx, th, true)
		minutes := int(float32(p.recap.TotalMs/60_000) * fraction)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			// the head, and with it the reel's plaque, keeps clear of the
			// header card above: a rule against a card edge reads crowded
			layout.Rigid(layout.Spacer{Height: th.Sp.S4}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.RuledHead(gtx, e, i18n.T("The week's shape"), dayRange(p.recap.FirstDate), p.playWeek(e))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(th.Sp.S3).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									label := strconv.Itoa(minutes)
									return kit.Label{Style: th.T.Section, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, label)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: th.Sp.S2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return kit.Label{Style: th.T.Caption, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, i18n.T("minutes heard"))
									})
								}),
							)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: th.Sp.S1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return kit.Label{Style: th.T.Detail, Color: th.R.Fg3, MaxLines: 1}.Layout(gtx, th.Theme, p.delta())
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: th.Sp.S3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return kit.EngravedChart{
									Values: dayValues(p.recap.Days),
									Min:    0,
									Max:    math.NaN(),
									Height: tokens.SizeSearchHeight,
									Ticks:  dayTicks(p.recap.FirstDate),
								}.Layout(gtx, th.Theme)
							})
						}),
					)
				})
			}),
		)
	}
}

// delta compares the week with the one before, or says there was none.
func (p *Page) delta() string {
	switch {
	case p.recap.Plays == 1:
		return i18n.T("One play so far.")
	case p.recap.PreviousMs < 0:
		return i18n.T("The ledger began with this week.")
	case p.recap.PreviousMs == 0:
		return i18n.T("A new week: nothing counted before it.")
	default:
		percent := int(float64(p.recap.TotalMs-p.recap.PreviousMs) / float64(p.recap.PreviousMs) * 100)
		switch {
		case percent == 0:
			return i18n.T("As much as last week.")
		case percent > 0:
			return i18n.Tf("+%d%% than last week", percent)
		default:
			return i18n.Tf("%d%% than last week", percent)
		}
	}
}

func dayValues(days []int64) []float64 {
	out := make([]float64, len(days))
	for index, ms := range days {
		out[index] = float64(ms) / 60_000
	}
	return out
}

func dayTicks(first string) []string {
	out := make([]string, 7)
	for day := range out {
		out[day] = weekdayOf(first, day)
	}
	return out
}

// playWeek is the plaque in the head: gold while the week waits, pause
// while it plays, the house's own play bar for a collection.
func (p *Page) playWeek(e *env.Env) layout.Widget {
	if len(p.recap.Songs) == 0 {
		return nil
	}
	p.play.Kind, p.play.Icon, p.play.Label = kit.PlaqueGold, look.Icon.Play, i18n.T("Play my week")
	p.play.Small = true
	return func(gtx layout.Context) layout.Dimensions {
		size := p.play.Layout(gtx, e.Th.Theme)
		if p.play.Clicked(gtx) {
			p.reel.begin(p, e, gtx.Now)
		}
		return size
	}
}

func (p *Page) weekTracks() []model.Track {
	var out []model.Track
	for _, song := range p.recap.Songs {
		out = append(out, song.Track)
	}
	return out
}

// songs lists what the week kept playing; a row plays its song.
func (p *Page) songs(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if len(p.recap.Songs) == 0 {
			return layout.Dimensions{}
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.RuledHead(gtx, e, i18n.T("Songs that stayed"), strconv.Itoa(len(p.recap.Songs)), nil)
			}),
		}
		for index, song := range p.recap.Songs {
			row := p.rowFor(song.Track.VideoID)
			ordinal := index + 1
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.drawSong(gtx, e, row, ordinal, ordinal == len(p.recap.Songs), song)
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

func (p *Page) drawSong(gtx layout.Context, e *env.Env, row *recapRow, ordinal int, last bool, song model.RecapTrack) layout.Dimensions {
	th := e.Th
	height := gtx.Dp(56) + th.RowGap(gtx)
	size := image.Pt(gtx.Constraints.Max.X, height)
	row.wash.Update(gtx, th, row.click.Hovered(), row.click.Pressed())
	dims := row.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bounds := image.Rectangle{Max: size}
		row.wash.PaintRow(gtx, th, &row.click, bounds, gtx.Dp(th.Cut.Small), ordinal == 1, last, false)
		lean := op.Offset(image.Pt(int(row.wash.Lean(gtx)), 0)).Push(gtx.Ops)
		defer lean.Pop()
		ordinalCell := gtx
		ordinalCell.Constraints = layout.Exact(image.Pt(gtx.Dp(24), gtx.Dp(16)))
		stack := op.Offset(image.Pt(gtx.Dp(13), (height-gtx.Dp(16))/2)).Push(gtx.Ops)
		kit.Label{Style: th.NumSm(), Color: th.R.Fg3, MaxLines: 1}.Layout(ordinalCell, th.Theme, strconv.Itoa(ordinal))
		stack.Pop()
		artStack := op.Offset(image.Pt(gtx.Dp(47), (height-gtx.Dp(40))/2)).Push(gtx.Ops)
		look.Art(gtx, th, e.Art, thumbnailURL(song.Track), image.Pt(gtx.Dp(40), gtx.Dp(40)), look.Shape{Cut: 6})
		artStack.Pop()
		textX := gtx.Dp(99)
		timeWidth := gtx.Dp(110)
		textCell := gtx
		textCell.Constraints = layout.Exact(image.Pt(max(0, size.X-textX-timeWidth-gtx.Dp(13)), height))
		textStack := op.Offset(image.Pt(textX, 0)).Push(gtx.Ops)
		layout.W.Layout(textCell, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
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
		layout.E.Layout(timeCell, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			return kit.Label{Style: th.Num(), Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, listenTime(song.Ms))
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

// artists lists the week's voices; a row opens the artist.
func (p *Page) artists(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if len(p.recap.Artists) == 0 {
			return layout.Dimensions{}
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.RuledHead(gtx, e, i18n.T("Your hands were on"), strconv.Itoa(len(p.recap.Artists)), nil)
			}),
		}
		for index, artist := range p.recap.Artists {
			line := artist
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.drawArtist(gtx, e, line, index == 0, index == len(p.recap.Artists)-1)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
}

func (p *Page) drawArtist(gtx layout.Context, e *env.Env, line model.RecapArtist, first, last bool) layout.Dimensions {
	th := e.Th
	row := p.rowFor("artist:" + line.Name)
	height := shortRow(gtx, th) + th.RowGap(gtx)
	size := image.Pt(gtx.Constraints.Max.X, height)
	row.wash.Update(gtx, th, row.click.Hovered(), row.click.Pressed())
	dims := row.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bounds := image.Rectangle{Max: size}
		row.wash.PaintRow(gtx, th, &row.click, bounds, gtx.Dp(th.Cut.Small), first, last, false)
		lean := op.Offset(image.Pt(int(row.wash.Lean(gtx)), 0)).Push(gtx.Ops)
		defer lean.Pop()
		nameCell := gtx
		nameCell.Constraints = layout.Exact(image.Pt(size.X/2-gtx.Dp(13), height))
		nameStack := op.Offset(image.Pt(gtx.Dp(13), 0)).Push(gtx.Ops)
		layout.W.Layout(nameCell, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			return kit.Label{Style: th.T.Row, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, line.Name)
		})
		nameStack.Pop()
		trailing := listenTime(line.Ms) + " · " + songCount(line.Songs)
		timeCell := gtx
		timeCell.Constraints = layout.Exact(image.Pt(size.X/2, height))
		timeStack := op.Offset(image.Pt(size.X/2, 0)).Push(gtx.Ops)
		layout.E.Layout(timeCell, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			return layout.Inset{Right: th.Sp.S3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return kit.Label{Style: th.Num(), Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, trailing)
			})
		})
		timeStack.Pop()
		if gtx.Focused(&row.click.Clickable) {
			kit.FocusRing(gtx, th.Theme, bounds, gtx.Dp(th.Cut.Small))
		}
		return layout.Dimensions{Size: size}
	})
	if row.click.Clicked(gtx) && line.ArtistID != "" {
		act.OpenArtist(e, line.ArtistID, line.Name)
	}
	return dims
}

// shortRow is the height of Recap's artist and first-heard rows: 44, or where the style groups
// its rows (Material) a list row's 56, as tall as the page's song rows.
func shortRow(gtx layout.Context, th *look.Theme) int {
	if th.Segmented() {
		return gtx.Dp(56)
	}
	return gtx.Dp(44)
}

// firstHeard names the songs the week introduced; a row plays its song.
func (p *Page) firstHeard(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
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
				return widgets.RuledHead(gtx, e, i18n.T("First heard this week"), strconv.Itoa(p.recap.NewSongs), nil)
			}),
		}
		for index, song := range fresh {
			line := song
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.drawHeard(gtx, e, line, index == 0, index == len(fresh)-1)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
}

func (p *Page) drawHeard(gtx layout.Context, e *env.Env, song model.RecapTrack, first, last bool) layout.Dimensions {
	th := e.Th
	row := p.rowFor("heard:" + song.Track.VideoID)
	height := shortRow(gtx, th) + th.RowGap(gtx)
	size := image.Pt(gtx.Constraints.Max.X, height)
	row.wash.Update(gtx, th, row.click.Hovered(), row.click.Pressed())
	dims := row.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bounds := image.Rectangle{Max: size}
		row.wash.PaintRow(gtx, th, &row.click, bounds, gtx.Dp(th.Cut.Small), first, last, false)
		lean := op.Offset(image.Pt(int(row.wash.Lean(gtx)), 0)).Push(gtx.Ops)
		defer lean.Pop()
		// the art grows with a Material row to the song rows' 40
		art := gtx.Dp(32)
		if th.Segmented() {
			art = gtx.Dp(40)
		}
		artStack := op.Offset(image.Pt(gtx.Dp(13), (height-art)/2)).Push(gtx.Ops)
		look.Art(gtx, th, e.Art, thumbnailURL(song.Track), image.Pt(art, art), look.Shape{Cut: 5})
		artStack.Pop()
		textX := gtx.Dp(13) + art + gtx.Dp(13)
		textCell := gtx
		textCell.Constraints = layout.Exact(image.Pt(max(0, size.X-textX-gtx.Dp(13)), height))
		textStack := op.Offset(image.Pt(textX, 0)).Push(gtx.Ops)
		layout.W.Layout(textCell, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Label, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, song.Track.Title)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Detail, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, song.Track.Artists)
				}),
			)
		})
		textStack.Pop()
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

// hours draws when the week listened, engraved like the days.
func (p *Page) hours(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if p.recap.Hours == nil {
			return layout.Dimensions{}
		}
		th := e.Th
		values := make([]float64, len(p.recap.Hours))
		for hour, ms := range p.recap.Hours {
			values[hour] = float64(ms) / 60_000
		}
		ticks := make([]string, len(p.recap.Hours))
		for hour := range ticks {
			if hour%6 == 0 {
				ticks[hour] = pad2(hour)
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.RuledHead(gtx, e, i18n.T("When you listened"), hourLabel(p.recap.PeakHour), nil)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(th.Sp.S3).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return kit.EngravedChart{Values: values, Min: 0, Max: math.NaN(), Height: tokens.SizeSearchHeight, Ticks: ticks}.Layout(gtx, th.Theme)
				})
			}),
		)
	}
}

// footnote says where the numbers come from, because it matters.
func (p *Page) footnote(e *env.Env) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: 13}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return kit.Label{Style: e.Th.T.Detail, Color: e.Th.R.Fg3, MaxLines: 2}.Layout(gtx, e.Th.Theme,
				i18n.T("Everything here was counted on this machine, from what the player actually heard. Nothing was uploaded."))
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
	return i18n.Tf("mostly %s:00", pad2(hour))
}

// listenTime says a duration the way a person would: hours when there are
// hours, minutes when there are minutes, seconds for a shy first week.
func listenTime(ms int64) string {
	minutes := ms / 60_000
	if minutes >= 60 {
		return i18n.Tf("%d h %s min", minutes/60, pad2(int(minutes%60)))
	}
	if minutes >= 1 {
		return i18n.Tf("%d min", minutes)
	}
	return i18n.Tf("%d s", ms/1000)
}

func pad2(v int) string {
	if v < 10 {
		return "0" + strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}
