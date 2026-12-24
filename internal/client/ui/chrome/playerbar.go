package chrome

import (
	"image"

	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/tokens"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/widgets"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// The bar's facts line, set as the Hub's masthead sets its facts: the
// smallest mono in spaced capitals with a 3 by 3 square between, the last in
// fg2 and the others in fg3. The masthead's facts stand 12 apart; the bar's
// track zone is a third of its width, so these stand 8 apart, the gap of the
// Hub's tree between a name and its leader.
const (
	factTracking         = 1.2
	factGap      unit.Dp = 8
	factSquare   unit.Dp = 3
)

// PlayerBar owns the persistent and compact playback bars.
type PlayerBar struct {
	barArea    kit.Click
	artClick   kit.Click
	title      textLink
	artist     textLink
	marquee    marqueeText
	art        look.ArtView
	titleSwap  look.Swap
	artistSwap look.Swap
	factsSwap  look.Swap
	facts      playerFacts

	like      likePlaque
	likeTip   look.Tip
	download  kit.IconPlaque
	downGlyph widgets.PressGlyph
	downTip   look.Tip

	transport widgets.Transport
	seek      widgets.Seek
	volume    volumeControl

	lyrics      kit.IconPlaque
	lyricsGlyph widgets.PressGlyph
	lyricsTip   look.Tip
	queue       kit.IconPlaque
	queueGlyph  widgets.PressGlyph
	queueTip    look.Tip
	now         kit.IconPlaque
	nowGlyph    widgets.PressGlyph
	nowTip      look.Tip
	mini        kit.IconPlaque
	miniGlyph   widgets.PressGlyph
	miniTip     look.Tip
	sound       kit.IconPlaque
	soundGlyph  widgets.PressGlyph
	soundTip    look.Tip

	lastToast     uint64
	lastSnapshot  state.State
	lastTrack     model.Track
	lastProvider  model.Provider
	hasPlayback   bool
	frameTop      int
	soundTop      int
	soundAnchor   image.Rectangle
	soundAnchored bool

	compact compactPlayer
}

// playerFacts is the bar's facts line: the provider in capitals and the
// track's place in the queue ("04/12"). Its strings are built only when one
// of them changes, so a bar at rest builds none.
type playerFacts struct {
	provider model.Provider
	index    int
	count    int
	ready    bool
	engraved bool
	key      string
	name     string
	place    string
}

// update rebuilds the facts for provider and the queue's position.
func (f *playerFacts) update(th *look.Theme, provider model.Provider, index, count int) {
	if f.ready && f.engraved == th.Engraved() && provider == f.provider && index == f.index && count == f.count {
		return
	}
	f.ready, f.provider, f.index, f.count = true, provider, index, count
	f.engraved = th.Engraved()
	f.name = look.ProviderName(provider)
	f.place = ""
	if index >= 0 && count > 0 && provider != model.ProviderRadio {
		f.place = queuePlace(th, index+1, count)
	}
	f.key = string(provider) + "\x1e" + f.place
}

// queuePlace writes a track's place in its queue as the Hub writes a page's
// place in its sheet: "04/12", padded to two figures.
func queuePlace(th *look.Theme, at, of int) string {
	if th.Engraved() {
		return kit.Pad2(at) + "/" + kit.Pad2(of)
	}
	return i18n.Tf("%d of %d", at, of)
}

type playerBarFitMetrics struct {
	Plaque      int
	SmallGap    int
	MajorGap    int
	MajorGapMax int
	CompactGap  int
	ScrubberMax int
	MinScrubber int
	// MinLead is air kept before the right cluster so the seek row and the
	// plaques stay apart; the scrubber yields to it before the gap spread.
	MinLead      int
	TransportMin int
	SideMin      int
	CentreMax    int
}

type playerBarFit struct {
	Side       int
	Centre     int
	Scrubber   int
	Gap        int
	ShowNow    bool
	TotalWidth int
	// Slack is what the three zones leave of the bar's interior. It is zero
	// by construction: the sides are solved from the interior, so a bar can
	// never strand a leftover at its right end.
	Slack int
}

// fitPlayerBar plans the bar's three zones from the width between its insets.
// The side zones are equal, so the transport stays on the bar's centre; the
// centre column is capped; whatever the cap leaves over belongs to the sides
// instead of being stranded after the last child.
func fitPlayerBar(interior int, metrics playerBarFitMetrics) playerBarFit {
	interior = max(interior, 0)
	side := max(interior*30/100, metrics.SideMin)
	centre := interior - 2*side
	if metrics.CentreMax > 0 {
		centre = min(centre, metrics.CentreMax)
	}
	centre = max(centre, min(metrics.TransportMin, interior))
	side = (interior - centre) / 2
	centre = interior - 2*side // an odd dp joins the centre, never the sides

	fit := playerBarFit{
		Side: side, Centre: centre,
		Gap: metrics.MajorGap, ShowNow: true,
	}
	// The volume scrubber grows into the room its zone leaves, up to the
	// cap, after reserving MinLead so the seek row and the plaques stay
	// apart. A zone that cannot spare the minimum keeps the minimum and the
	// ladder below takes the room from elsewhere.
	chrome := playerBarChromeWidth(fit, metrics)
	lead := metrics.MinLead
	if spareForLead := fit.Side - chrome - metrics.MinScrubber; spareForLead < lead {
		lead = max(0, spareForLead)
	}
	room := fit.Side - chrome - lead
	fit.Scrubber = min(max(room, metrics.MinScrubber), metrics.ScrubberMax)
	fit.TotalWidth = playerBarTrailingWidth(fit, metrics)
	if fit.TotalWidth > fit.Side {
		fit.ShowNow = false
		fit.TotalWidth = playerBarTrailingWidth(fit, metrics)
	}
	if fit.TotalWidth > fit.Side {
		fit.Gap = metrics.CompactGap
		fit.TotalWidth = playerBarTrailingWidth(fit, metrics)
	}
	if fit.TotalWidth > fit.Side {
		needed := fit.TotalWidth - fit.Side
		available := max(0, (fit.Centre-metrics.TransportMin)/2)
		grow := min(needed, available)
		fit.Side += grow
		fit.Centre -= grow * 2
		fit.TotalWidth = playerBarTrailingWidth(fit, metrics)
	}
	// A wide bar spreads part of its spare room between the cluster's groups,
	// keeping MinLead as air on the cluster's left. A bar with less than
	// MinLead+40 dp spare keeps the tight 13 dp groups.
	if spare := fit.Side - fit.TotalWidth; spare > metrics.MinLead+40 && fit.Gap < metrics.MajorGapMax {
		grow := min(metrics.MajorGapMax-fit.Gap, (spare-metrics.MinLead)/3)
		fit.Gap += grow
		fit.TotalWidth = playerBarTrailingWidth(fit, metrics)
	}
	fit.Slack = interior - 2*fit.Side - fit.Centre
	return fit
}

// playerBarChromeWidth is everything in the trailing cluster but the volume
// scrubber: the plaques, their small gaps, and the three major gaps.
func playerBarChromeWidth(fit playerBarFit, metrics playerBarFitMetrics) int {
	plaques, smallGaps := 6, 3
	if !fit.ShowNow {
		plaques, smallGaps = 5, 2
	}
	return plaques*metrics.Plaque + smallGaps*metrics.SmallGap + 3*fit.Gap
}

func playerBarTrailingWidth(fit playerBarFit, metrics playerBarFitMetrics) int {
	return playerBarChromeWidth(fit, metrics) + fit.Scrubber
}

// Layout renders the 88 dp three-zone player interior: the track and its
// facts at the left, the transport over the seek row in the centre, the
// panel toggles, mini, volume and sound at the right.
func (bar *PlayerBar) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	snapshot, track, provider, ok := bar.playback(e)
	if !ok {
		return layout.Dimensions{}
	}

	barWidth := gtx.Constraints.Max.X
	height := min(gtx.Constraints.Max.Y, gtx.Dp(88))
	if barWidth <= 0 || height <= 0 {
		return layout.Dimensions{}
	}
	gtx.Constraints = layout.Exact(image.Pt(barWidth, height))

	inset := gtx.Dp(21)
	fit := fitPlayerBar(max(0, barWidth-2*inset), playerBarFitMetrics{
		Plaque:       gtx.Dp(32),
		SmallGap:     gtx.Dp(4),
		MajorGap:     gtx.Dp(13),
		MajorGapMax:  gtx.Dp(26),
		CompactGap:   gtx.Dp(8),
		ScrubberMax:  gtx.Dp(volumeScrubberMax),
		MinScrubber:  gtx.Dp(72),
		MinLead:      gtx.Dp(48),
		TransportMin: gtx.Dp(220),
		SideMin:      gtx.Dp(240),
		CentreMax:    gtx.Dp(720),
	})

	dimensions := layout.Inset{Left: unit.Dp(21), Right: unit.Dp(21)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		// the whole interior answers a press, laid out under the three zones so
		// every control inside them keeps its own press: the foreground area
		// takes the pointer first and the bar only sees what reaches its pane
		bar.barArea.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			semantic.Button.Add(gtx.Ops)
			semantic.DescriptionOp(i18n.T("Open queue")).Add(gtx.Ops)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(fixedPlayerWidth(fit.Side, func(gtx layout.Context) layout.Dimensions {
				return bar.layoutTrack(gtx, e, snapshot, track, provider)
			})),
			layout.Rigid(fixedPlayerWidth(fit.Centre, func(gtx layout.Context) layout.Dimensions {
				return bar.layoutCentre(gtx, e, snapshot, track, provider)
			})),
			layout.Rigid(fixedPlayerWidth(fit.Side, func(gtx layout.Context) layout.Dimensions {
				return bar.layoutTrailing(gtx, e, provider, fit)
			})),
		)
	})
	if bar.barArea.Clicked(gtx) {
		e.Nav.OpenNowPlaying(env.PanelQueue)
	}
	return dimensions
}

func (bar *PlayerBar) layoutTrack(gtx layout.Context, e *env.Env, snapshot state.State, track model.Track, provider model.Provider) layout.Dimensions {
	canAct := provider != model.ProviderLocal && provider != model.ProviderRadio
	key := track.VideoID
	bar.titleSwap.Ease, bar.artistSwap.Ease, bar.factsSwap.Ease = e.Th.Ease, e.Th.Ease, e.Th.Ease
	bar.facts.update(e.Th, provider, snapshot.Queue.CurrentIndex, len(snapshot.Queue.Items))
	dimensions := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return bar.artClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(gtx.Dp(56), gtx.Dp(56))
				return bar.art.Layout(gtx, e.Th, e.Art, optionalString(track.Thumbnail), size, look.Shape{Cut: 6}, e.Th.Motion.Navigate)
			})
		}),
		layout.Rigid(layout.Spacer{Width: 13}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			// the words stand as one block no taller than the cover and centred
			// on it: title, artists and facts on their own line heights, the
			// facts 2 below; the bar's height reaches the column as a minimum,
			// which would pin the block to the bar's top hairline
			gtx.Constraints.Min.Y = 0
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return bar.titleSwap.Layout(gtx, e.Th, key, 8, e.Th.Motion.Navigate, func(gtx layout.Context, _ string) layout.Dimensions {
						return bar.title.Layout(gtx, e.Th, func(gtx layout.Context) layout.Dimensions {
							line := func(gtx layout.Context) layout.Dimensions {
								return (kit.Label{Style: e.Th.T.Row, Color: e.Th.R.Fg, MaxLines: 1}).Layout(gtx, e.Th.Theme, track.Title)
							}
							// under the pointer the whole name scrolls past; the
							// title link's own hover is current here because
							// the link updated its clickable before drawing
							animate := !anim.Reduced() && (bar.title.Hovered() || bar.barArea.Hovered())
							return bar.marquee.Layout(gtx, track.Title, animate, line)
						})
					})
				}),
				// the artists follow the title's line directly
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return bar.artistSwap.Layout(gtx, e.Th, key, 8, e.Th.Motion.Navigate, func(gtx layout.Context, _ string) layout.Dimensions {
						return bar.artist.Layout(gtx, e.Th, func(gtx layout.Context) layout.Dimensions {
							return (kit.Label{Style: e.Th.T.Caption, Color: e.Th.R.Fg2, MaxLines: 1}).Layout(gtx, e.Th.Theme, track.Artists)
						})
					})
				}),
				layout.Rigid(layout.Spacer{Height: 2}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return bar.factsSwap.Layout(gtx, e.Th, bar.facts.key, 0, e.Th.Motion.Navigate, func(gtx layout.Context, _ string) layout.Dimensions {
						return layoutFacts(gtx, e.Th, provider, bar.facts.name, bar.facts.place)
					})
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !canAct {
				return layout.Dimensions{}
			}
			return layout.Inset{Left: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return bar.layoutLike(gtx, e, snapshot.Rating == model.RatingLike)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !canAct {
				return layout.Dimensions{}
			}
			return layout.Inset{Left: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return bar.layoutDownload(gtx, e, currentDownload(snapshot.Downloads, track.VideoID))
			})
		}),
	)

	if bar.artClick.Clicked(gtx) {
		e.Nav.OpenNowPlaying(env.PanelQueue)
	}
	if bar.title.Clicked(gtx) {
		if track.AlbumID != nil && *track.AlbumID != "" {
			act.OpenAlbum(e, *track.AlbumID, optionalString(track.Album))
		} else {
			e.Nav.OpenNowPlaying(env.PanelQueue)
		}
	}
	if bar.artist.Clicked(gtx) {
		if id, name := firstTrackArtist(track); id != "" {
			act.OpenArtist(e, id, name)
		}
	}
	if bar.like.Clicked(gtx) {
		widgets.ToggleLike(e, track, snapshot.Rating == model.RatingLike)
	}
	if bar.download.Clicked(gtx) {
		job := currentDownload(snapshot.Downloads, track.VideoID)
		switch {
		case job == nil:
			act.Download(e, track)
		case job.Status == model.DownloadStatusFailed || job.Status == model.DownloadStatusCancelled:
			callVoid(e, protocol.MethodRetryDownload, protocol.DownloadIDParams{ID: job.ID})
		default:
			e.Nav.Push(env.Route{Kind: env.RouteDownloads, Title: "Downloads"})
		}
	}
	return dimensions
}

// layoutFacts draws the facts line: the provider's glyph in its brand ink,
// its name in spaced capitals, then the track's place in the queue, as the
// masthead draws its facts. A narrow bar drops the place before the name,
// and the line never draws past its width.
func layoutFacts(gtx layout.Context, th *look.Theme, provider model.Provider, name, place string) layout.Dimensions {
	width := gtx.Constraints.Max.X
	gtx.Constraints.Min = image.Point{}
	free := gtx
	free.Constraints.Max.X = 1 << 20
	glyph := gtx.Dp(12)
	line := gtx.Sp(th.NumSm().Line)
	height := max(glyph, line)
	gap, square := gtx.Dp(factGap), gtx.Dp(factSquare)
	defer clip.Rect(image.Rect(0, 0, width, height)).Push(gtx.Ops).Pop()

	offset := op.Offset(image.Pt(0, (height-glyph)/2)).Push(gtx.Ops)
	glyphGTX := gtx
	glyphGTX.Constraints = layout.Exact(image.Pt(glyph, glyph))
	look.ProviderGlyph(th, provider, 12, look.BrandInk(provider, th.R))(glyphGTX)
	offset.Pop()
	x := glyph + gtx.Dp(6)

	record := op.Record(gtx.Ops)
	placeDims := look.Caps(free, th, th.NumSm(), th.R.Fg2, factTracking, place)
	placeCall := record.Stop()
	record = op.Record(gtx.Ops)
	nameInk := th.R.Fg2
	if place != "" {
		nameInk = th.R.Fg3
	}
	nameDims := look.Caps(free, th, th.NumSm(), nameInk, factTracking, name)
	nameCall := record.Stop()
	showPlace := place != "" && x+nameDims.Size.X+2*gap+square+placeDims.Size.X <= width
	if place != "" && !showPlace {
		// the name stands alone, as the last fact, in fg2
		record = op.Record(gtx.Ops)
		nameDims = look.Caps(free, th, th.NumSm(), th.R.Fg2, factTracking, name)
		nameCall = record.Stop()
	}

	offset = op.Offset(image.Pt(x, (height-line)/2)).Push(gtx.Ops)
	nameCall.Add(gtx.Ops)
	offset.Pop()
	x += nameDims.Size.X
	if showPlace {
		x += gap
		top := (height - square) / 2
		paint.FillShape(gtx.Ops, th.R.Fg3, clip.Rect(image.Rect(x, top, x+square, top+square)).Op())
		x += square + gap
		offset = op.Offset(image.Pt(x, (height-line)/2)).Push(gtx.Ops)
		placeCall.Add(gtx.Ops)
		offset.Pop()
		x += placeDims.Size.X
	}
	return layout.Dimensions{Size: image.Pt(min(x, width), height)}
}

func (bar *PlayerBar) layoutLike(gtx layout.Context, e *env.Env, liked bool) layout.Dimensions {
	tip := i18n.T("Like")
	if liked {
		tip = i18n.T("Remove like")
	}
	return bar.likeTip.Layout(gtx, e.Th, e.Overlays, tip, func(gtx layout.Context) layout.Dimensions {
		return bar.like.Layout(gtx, e.Th, liked, true)
	})
}

func (bar *PlayerBar) layoutDownload(gtx layout.Context, e *env.Env, job *model.DownloadEntry) layout.Dimensions {
	icon := look.Icon.Download
	ink := e.Th.R.Fg2
	tip := i18n.T("Download")
	progress := -1
	if job != nil {
		switch job.Status {
		case model.DownloadStatusQueued:
			progress = max(job.Progress, 1)
			tip = i18n.Tf("Downloading %s%%", widgets.Count(progress))
		case model.DownloadStatusDownloading:
			progress = max(0, min(100, job.Progress))
			tip = i18n.Tf("Downloading %s%%", widgets.Count(progress))
		case model.DownloadStatusCompleted:
			icon = look.Icon.DownloadDone
			ink = e.Th.R.Jade
			tip = i18n.T("Saved")
		case model.DownloadStatusFailed:
			tip = i18n.T("Download failed. Retry")
		case model.DownloadStatusCancelled:
			tip = i18n.T("Download cancelled. Retry")
		}
	}
	bar.download.Small = true
	bar.download.Kind = kit.PlaqueQuiet
	bar.download.Icon = nil
	bar.download.Description = tip
	return bar.downTip.Layout(gtx, e.Th, e.Overlays, tip, func(gtx layout.Context) layout.Dimensions {
		dims := bar.download.Layout(gtx, e.Th.Theme)
		pressed := bar.downGlyph.Value(gtx, e.Th, bar.download.Pressed())
		side := gtx.Dp(unit.Dp(tokens.SizeIconPlaqueIconSmall))
		widgets.DrawPressedGlyph(gtx, dims.Size, pressed, func(gtx layout.Context) layout.Dimensions {
			return kit.IconIn(e.Th.Theme, icon).Layout(gtx, ink)
		}, side)
		if progress >= 0 {
			if e.Th.Engraved() {
				drawProgressRule(gtx, e.Th, dims.Size, float32(progress)/100)
			} else {
				widgets.ProgressRing(gtx, e.Th, dims.Size, float32(progress)/100)
			}
		}
		return dims
	})
}

func (bar *PlayerBar) layoutCentre(gtx layout.Context, e *env.Env, snapshot state.State, track model.Track, provider model.Provider) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return bar.transport.Layout(gtx, e, snapshot) }),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return bar.seek.Layout(gtx, e, snapshot, track)
			}),
		)
	})
}

// toggle sets a panel toggle's plaque: on while its panel shows, as the
// Hub's toggles and segments mark an on state with sel.
func toggle(plaque *kit.IconPlaque, description string, on bool) {
	plaque.Small, plaque.Description = true, description
	plaque.Kind = kit.PlaqueQuiet
	if on {
		plaque.Kind = kit.PlaqueOn
	}
}

func (bar *PlayerBar) layoutTrailing(gtx layout.Context, e *env.Env, provider model.Provider, fit playerBarFit) layout.Dimensions {
	panel := e.Nav.Panel()
	toggle(&bar.lyrics, i18n.T("Lyrics"), panel == env.PanelLyrics)
	toggle(&bar.queue, i18n.T("Queue"), panel == env.PanelQueue)
	toggle(&bar.now, i18n.T("Now playing"), e.Nav.NowPlaying())
	toggle(&bar.mini, i18n.T("Mini player"), false)
	toggle(&bar.sound, i18n.T("Sound"), false)

	volumeWidth := fit.Scrubber
	plaque := func(tip *look.Tip, glyph *widgets.PressGlyph, plaque *kit.IconPlaque, icon *widget.Icon, size *image.Point) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			dims := tip.Layout(gtx, e.Th, e.Overlays, plaque.Description, func(gtx layout.Context) layout.Dimensions {
				return glyph.Layout(gtx, e.Th, plaque, icon)
			})
			if size != nil {
				*size = dims.Size
			}
			return dims
		}
	}

	children := []layout.FlexChild{
		// the cluster stands against the bar's right inset: what the zone has
		// left over belongs on its left, not after its last child
		layout.Flexed(1, layout.Spacer{}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if provider == model.ProviderRadio {
				gtx = gtx.Disabled()
			}
			return plaque(&bar.lyricsTip, &bar.lyricsGlyph, &bar.lyrics, look.Icon.Lyrics, nil)(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 4}.Layout),
		layout.Rigid(plaque(&bar.queueTip, &bar.queueGlyph, &bar.queue, look.Icon.Queue, nil)),
	}
	if fit.ShowNow {
		children = append(children,
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(plaque(&bar.nowTip, &bar.nowGlyph, &bar.now, look.Icon.NowPlaying, nil)),
		)
	}
	var soundSize image.Point
	children = append(children,
		layout.Rigid(fixedPlayerWidth(fit.Gap, layout.Spacer{}.Layout)),
		layout.Rigid(plaque(&bar.miniTip, &bar.miniGlyph, &bar.mini, look.Icon.Mini, nil)),
		layout.Rigid(fixedPlayerWidth(fit.Gap, layout.Spacer{}.Layout)),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return bar.volume.Layout(gtx, e, volumeWidth) }),
		layout.Rigid(fixedPlayerWidth(fit.Gap, layout.Spacer{}.Layout)),
		layout.Rigid(plaque(&bar.soundTip, &bar.soundGlyph, &bar.sound, look.Icon.Tune, &soundSize)),
	)
	dimensions := layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)

	if provider != model.ProviderRadio && bar.lyrics.Clicked(gtx) {
		e.Nav.TogglePanel(env.PanelLyrics)
	}
	if bar.queue.Clicked(gtx) {
		e.Nav.TogglePanel(env.PanelQueue)
	}
	if fit.ShowNow && bar.now.Clicked(gtx) {
		e.Nav.ToggleNowPlaying()
	}
	if bar.mini.Clicked(gtx) {
		e.Nav.ToggleMini()
	}
	if bar.sound.Clicked(gtx) && e.Overlays != nil {
		bar.soundAnchor = e.Overlays.AnchorOf(&bar.sound.Clickable, soundSize)
		bar.soundTop = bar.frameTop
		bar.soundAnchored = !bar.soundAnchor.Empty()
		e.Nav.OpenSound(bar.soundAnchor)
	}
	return dimensions
}

func (bar *PlayerBar) playback(e *env.Env) (state.State, model.Track, model.Provider, bool) {
	snapshot := e.Store.Snapshot()
	bar.forwardToast(e, snapshot.Toast)
	if snapshot.Playback.Now == nil {
		return bar.lastSnapshot, bar.lastTrack, bar.lastProvider, bar.hasPlayback
	}
	track := trackFromPlayback(snapshot.Playback.Now, e.Store.CurrentTrack())
	provider := model.ProviderOf(track.VideoID)
	bar.lastSnapshot, bar.lastTrack, bar.lastProvider = snapshot, track, provider
	bar.hasPlayback = true
	return snapshot, track, provider, true
}

func (bar *PlayerBar) SetTop(top int) { bar.frameTop = top }

func (bar *PlayerBar) SoundAnchor() (image.Rectangle, bool) {
	if !bar.soundAnchored {
		return image.Rectangle{}, false
	}
	return bar.soundAnchor.Add(image.Pt(0, bar.frameTop-bar.soundTop)), true
}

func (bar *PlayerBar) ResetSoundAnchor() { bar.soundAnchored = false }

func (bar *PlayerBar) forwardToast(e *env.Env, toast *state.Toast) {
	if toast == nil || toast.Serial == bar.lastToast || e.Toast == nil {
		return
	}
	bar.lastToast = toast.Serial
	kind := env.ToastInfo
	if toast.Kind == state.ToastError {
		kind = env.ToastError
	} else if toast.Kind == state.ToastSuccess {
		kind = env.ToastSuccess
	}
	e.Toast(toast.Message, kind)
}

func fixedPlayerWidth(width int, widget layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		width = max(0, min(width, gtx.Constraints.Max.X))
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = width, width
		return widget(gtx)
	}
}

func firstTrackArtist(track model.Track) (string, string) {
	for _, artist := range track.ArtistRuns {
		if artist.ID != nil && *artist.ID != "" {
			return *artist.ID, artist.Text
		}
	}
	if track.ArtistID != nil {
		return *track.ArtistID, track.Artists
	}
	return "", ""
}

// drawProgressRule draws a download's progress along the foot of its plaque
// of size: a 2 dp rule from 6 in on each side, the guide wash under it and
// lapis over the share done.
func drawProgressRule(gtx layout.Context, th *look.Theme, size image.Point, fraction float32) {
	fraction = min(max(fraction, 0), 1)
	inset, tall := gtx.Dp(6), max(1, gtx.Dp(2))
	left, right := inset, size.X-inset
	bottom := size.Y - gtx.Dp(4)
	if right <= left {
		return
	}
	paint.FillShape(gtx.Ops, th.R.Guide(), clip.Rect(image.Rect(left, bottom-tall, right, bottom)).Op())
	done := left + int(float32(right-left)*fraction+.5)
	if done > left {
		paint.FillShape(gtx.Ops, th.R.Lapis, clip.Rect(image.Rect(left, bottom-tall, done, bottom)).Op())
	}
}
