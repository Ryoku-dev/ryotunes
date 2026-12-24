package widgets

import (
	"context"
	"errors"
	"image"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/conn"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/share"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// ShareDialog makes a share card of a song: the card playing in a preview
// beside its choices (the look, the shape for the app it goes to, the
// lyric it starts on, the Holo card's finish, its ground, and picture,
// video or GIF), then Copy for pasting into a chat or a post and Save
// into Pictures/Ryotunes.
type ShareDialog struct {
	Open  bool
	Track model.Track

	dialog  kit.Dialog
	style   look.FlowChoice
	format  look.FlowChoice
	finish  look.FlowChoice
	ground  look.FlowChoice
	kind    look.FlowChoice
	earlier kit.IconPlaque
	later   kit.IconPlaque
	// section picks where in the song the card starts; a drag is applied
	// once it rests, so the preview is not redrawn for every step
	section   kit.Slider
	pending   float64
	pendingAt time.Time
	cancel    kit.Plaque
	save      kit.Plaque
	copy      kit.Plaque

	wasOpen bool
	cancelJ context.CancelFunc // the preview's render
	busy    context.CancelFunc // a save or copy in flight

	mu   sync.Mutex
	song look.CardSong
	// line is the lyric line the card starts on, nowLine the one playing
	// when the dialog opened (-1 when none), now where the song was then
	line, nowLine int
	now           float64
	earned        look.CardRarity
	art           *look.CardArt
	design        design.Style
	lyricsIn      bool
	artIn         bool
	frames        []paint.ImageOp
	still         *paint.ImageOp
	shownFor      previewKey
	started       time.Time
	progress      float32
	working       string
}

type previewKey struct {
	look   look.CardLook
	format look.CardFormat
	start  int
	plays  int
	height int
	ready  bool
}

const (
	shareDialogWidth unit.Dp = 860
	sharePreview     unit.Dp = 470
	sharePreviewFPS          = 10
	// shareLeadIn is how long before a chosen line a card starts, so its
	// first word is not cut
	shareLeadIn = .6
)

// OpenFor starts the dialog for track.
func (d *ShareDialog) OpenFor(track model.Track) {
	d.Track = track
	d.Open = true
}

func (d *ShareDialog) begin(e *env.Env) {
	d.style.Labels = i18n.Words(names(look.CardStyles, look.CardStyle.Name))
	d.format.Labels = i18n.Words(names(look.CardFormats, look.CardFormat.Name))
	d.ground.Labels = i18n.Words(names(look.CardGrounds, look.CardGround.Name))
	d.kind.Labels = i18n.Words(names(share.Kinds, share.Kind.Name))
	d.finish.Labels, d.finish.Selected = i18n.Words(names(look.CardRarities[:1], look.CardRarity.Name)), 0
	track := d.Track
	// every card gets its own number, as a printed card would
	title, artists := splitFeature(track.Title, track.Artists)
	song := look.CardSong{Title: title, Artists: artists, Serial: rand.IntN(9999) + 1}
	snapshot := e.Store.Snapshot()
	playing := snapshot.Playback.Now != nil && snapshot.Playback.Now.VideoID == track.VideoID
	position := 0.0
	if playing {
		position = e.Store.PositionAt(time.Now())
		song.Position, song.Duration = position, snapshot.Playback.Duration
	} else if track.Duration != nil {
		song.Duration = parseClock(*track.Duration)
	}
	d.mu.Lock()
	d.design = e.Th.Design
	d.line, d.nowLine, d.now, d.earned = 0, -1, position, look.RarityCommon
	d.song, d.art, d.lyricsIn, d.artIn = song, nil, false, false
	d.frames, d.still, d.shownFor, d.progress, d.working = nil, nil, previewKey{}, 0, ""
	d.mu.Unlock()

	cover := ""
	if track.Thumbnail != nil {
		cover = *track.Thumbnail
	}
	e.Go(func(ctx context.Context) {
		var art *look.CardArt
		if cover != "" && e.Art != nil {
			loadCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			img, err := e.Art.Fetch(loadCtx, cover, 1024)
			cancel()
			if err == nil {
				art = look.NewCardArt(img)
			}
		}
		if art == nil {
			art = look.NewCardArt(nil)
		}
		d.mu.Lock()
		d.art, d.artIn = art, true
		d.mu.Unlock()
	})

	params := protocol.LyricsParams{VideoID: track.VideoID, Title: track.Title, Artists: track.Artists, Album: track.Album}
	if playing && snapshot.Playback.Duration > 0 {
		duration := snapshot.Playback.Duration
		params.Duration = &duration
	}
	act.Call[*model.Lyrics](e, protocol.MethodGetLyrics, params, func(document *model.Lyrics, err error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.lyricsIn = true
		if err != nil || document == nil || document.Instrumental {
			return
		}
		d.song.Lines = cardLines(document, position)
		if playing {
			d.nowLine = nowLine(d.song.Lines, position)
		}
		d.line = max(d.nowLine, 0)
		d.startAt()
	})
	// the rarity is earned by plays in the last 30 days, which is all the
	// play ledger keeps
	act.Call[model.PlayCounts](e, protocol.MethodPlayCounts, protocol.Null{}, func(counts model.PlayCounts, err error) {
		if err != nil {
			return
		}
		plays := counts[track.VideoID]
		d.mu.Lock()
		d.song.Plays, d.earned = plays, look.RarityOf(plays)
		d.mu.Unlock()
		d.finish.Labels = i18n.Words(names(look.CardRarities[:d.earned+1], look.CardRarity.Name))
		d.finish.Selected = int(d.earned)
	})
}

// cardLines are the lyric's lines as a card sings them, in seconds into
// the song. A lyric with no times gets four seconds a line from the
// start, which is the best a card can do without them.
func cardLines(document *model.Lyrics, position float64) []look.CardLine {
	var lines []look.CardLine
	for _, line := range document.Lines {
		text := strings.TrimSpace(line.Text)
		if text == "" || strings.HasPrefix(text, "♪") {
			continue
		}
		card := look.CardLine{Text: text, Start: position + .5 + 4*float64(len(lines))}
		if document.Synced && line.TimeMS != nil {
			card.Start = float64(*line.TimeMS) / 1000
			if line.EndTimeMS != nil {
				card.End = float64(*line.EndTimeMS) / 1000
			}
			for _, word := range line.Words {
				card.Words = append(card.Words, look.CardWord{Text: word.Text, Start: float64(word.StartMS) / 1000, End: float64(word.EndMS) / 1000})
			}
		}
		lines = append(lines, card)
	}
	return lines
}

// nowLine is the line sung at position, or -1 before the first.
func nowLine(lines []look.CardLine, position float64) int {
	at := -1
	for i, line := range lines {
		if line.Start <= position {
			at = i
		}
	}
	return at
}

// startAt sets where the card starts in the song: where it was playing
// when the line chosen is the one playing, else just before the line.
func (d *ShareDialog) startAt() {
	switch {
	case d.line == d.nowLine || len(d.song.Lines) == 0:
		d.song.Position = d.now
	default:
		position := d.song.Lines[d.line].Start - shareLeadIn
		if d.song.Duration > 0 {
			position = min(position, d.song.Duration-look.CardLoop.Seconds())
		}
		d.song.Position = max(position, 0)
	}
}

// featured finds "(feat. X)" in a title.
var featured = regexp.MustCompile(`(?i)\s*[(\[](?:feat\.?|ft\.?|featuring)\s+([^)\]]+)[)\]]`)

// splitFeature moves a featured artist from the title to the artists, so
// a card's title is the song's own name and does not wrap on the credit.
func splitFeature(title, artists string) (string, string) {
	title, artists = strings.TrimSpace(title), strings.TrimSpace(artists)
	match := featured.FindStringSubmatch(title)
	if match == nil {
		return title, artists
	}
	title = strings.TrimSpace(strings.Replace(title, match[0], "", 1))
	if guest := strings.TrimSpace(match[1]); !strings.Contains(strings.ToLower(artists), strings.ToLower(guest)) {
		artists += ", " + guest
	}
	return title, artists
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// setStart starts the card at position, kept so a whole loop fits in the
// song, and quotes the line sung from there.
func (d *ShareDialog) setStart(position float64) {
	if d.song.Duration > 0 {
		position = min(position, d.song.Duration-look.CardLoop.Seconds())
	}
	d.song.Position = max(position, 0)
	d.line = max(nowLine(d.song.Lines, d.song.Position+shareLeadIn), 0)
}

// clockText is seconds as m:ss.
func clockText(seconds float64) string {
	s := max(int(seconds), 0)
	return strconv.Itoa(s/60) + ":" + strconv.Itoa(s%60/10) + strconv.Itoa(s%10)
}

// parseClock reads a track's length as m:ss or h:mm:ss, in seconds.
func parseClock(value string) float64 {
	total := 0.0
	for _, part := range strings.Split(strings.TrimSpace(value), ":") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return 0
		}
		total = total*60 + float64(n)
	}
	return total
}

func names[T any](values []T, name func(T) string) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = name(value)
	}
	return out
}

func (d *ShareDialog) card() (share.Card, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.artIn || !d.lyricsIn {
		return share.Card{}, false
	}
	return share.Card{
		Look: look.CardLook{
			Style:  look.CardStyles[d.style.Selected],
			Rarity: look.CardRarities[min(d.finish.Selected, int(d.earned))],
			Ground: look.CardGrounds[d.ground.Selected],
		},
		Format: look.CardFormats[d.format.Selected],
		Song:   d.song,
		Art:    d.art,
		Design: d.design,
	}, true
}

// preview keeps a render of the chosen card going at the preview's size:
// a still first, so the choice answers at once, then the moving loop.
func (d *ShareDialog) preview(gtx layout.Context, e *env.Env, height int) {
	card, ready := d.card()
	key := previewKey{height: height, ready: ready}
	if ready {
		key.look, key.format = card.Look, card.Format
		d.mu.Lock()
		key.start, key.plays = int(d.song.Position*1000), d.song.Plays
		d.mu.Unlock()
	}
	d.mu.Lock()
	same := d.shownFor == key
	d.mu.Unlock()
	if same || !ready {
		return
	}
	if d.cancelJ != nil {
		d.cancelJ()
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancelJ = cancel
	d.mu.Lock()
	d.shownFor, d.frames, d.still = key, nil, nil
	d.mu.Unlock()
	scale := float32(height) / float32(card.Format.Size().Y)
	e.Go(func(context.Context) {
		_ = share.Frames(ctx, card, scale, 1, true, func(img *image.RGBA) error {
			still := paint.NewImageOp(img)
			d.mu.Lock()
			if ctx.Err() == nil {
				d.still = &still
			}
			d.mu.Unlock()
			return nil
		})
		e.Go(func(context.Context) {
			var frames []paint.ImageOp
			err := share.Frames(ctx, card, scale, sharePreviewFPS, false, func(img *image.RGBA) error {
				frames = append(frames, paint.NewImageOp(img))
				return nil
			})
			d.mu.Lock()
			if err == nil && ctx.Err() == nil {
				d.frames, d.started = frames, time.Now()
			}
			d.mu.Unlock()
		})
	})
}

func (d *ShareDialog) close() {
	if d.cancelJ != nil {
		d.cancelJ()
		d.cancelJ = nil
	}
	d.mu.Lock()
	d.frames, d.still = nil, nil
	d.mu.Unlock()
}

// run saves the card as chosen, then copies it when asked.
func (d *ShareDialog) run(e *env.Env, copyIt bool) {
	card, ready := d.card()
	if !ready || d.busy != nil {
		return
	}
	kind := share.Kinds[d.kind.Selected]
	path := share.Path(kind, card)
	ctx, cancel := context.WithCancel(context.Background())
	d.busy = cancel
	verb := map[share.Kind]string{share.Picture: i18n.T("Drawing the picture"), share.Video: i18n.T("Making the video"), share.GIF: i18n.T("Making the GIF")}[kind]
	d.mu.Lock()
	d.working, d.progress = verb, 0
	d.mu.Unlock()
	track := d.Track
	e.Go(func(context.Context) {
		noStream := false
		if kind == share.Video && e.Conn != nil {
			// the sound comes from the stream playback would use; a source
			// that gives none still saves, silent, and says so below
			params := protocol.PrefetchStreamParams{VideoID: track.VideoID}
			if track.IsUpload {
				upload := true
				params.IsUpload = &upload
			}
			streamCtx, cancelStream := context.WithTimeout(ctx, 20*time.Second)
			stream, err := conn.Do[protocol.PrefetchStreamParams, model.Stream](streamCtx, e.Conn, protocol.MethodGetStream, params)
			cancelStream()
			if err == nil && stream.URL != "" && !stream.IsLive {
				card.Audio = &share.Audio{URL: stream.URL, Headers: stream.Headers, UserAgent: stream.UserAgent, Start: card.Song.Position}
			} else {
				noStream = true
			}
		}
		err := share.Save(ctx, path, kind, card, func(p float32) {
			d.mu.Lock()
			d.progress = p
			d.mu.Unlock()
		})
		silent := noStream || errors.Is(err, share.ErrSilent)
		if silent {
			err = nil
		}
		message, toastKind := "", env.ToastSuccess
		switch {
		case ctx.Err() != nil:
		case err != nil:
			message, toastKind = i18n.Tf("Could not make the card: %s", err.Error()), env.ToastError
		case copyIt:
			if copyErr := share.Copy(path, kind); copyErr != nil {
				message = i18n.Tf("Saved to %s. %s to copy it.", shortPath(path), copyErr.Error())
			} else if kind == share.Picture {
				message = i18n.T("Copied the card. Paste it into a chat or a post.")
			} else {
				message = copied(kind)
			}
		default:
			message = i18n.Tf("Saved to %s", shortPath(path))
		}
		if silent && message != "" {
			if !strings.HasSuffix(message, ".") {
				message += "."
			}
			message += " It has no sound: this song's audio could not be read."
		}
		d.mu.Lock()
		d.working = ""
		d.mu.Unlock()
		act.Dispatch(func() {
			d.busy = nil
			if message != "" && e.Toast != nil {
				e.Toast(message, toastKind)
			}
			if err == nil && ctx.Err() == nil {
				d.Open = false
			}
		})
	})
}

func shortPath(path string) string {
	if at := strings.Index(path, "/Pictures/"); at >= 0 {
		return path[at+1:]
	}
	return path
}

// Layout draws the dialog and runs its actions.
func (d *ShareDialog) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	if d.Open && !d.wasOpen {
		d.begin(e)
	}
	d.wasOpen = d.Open
	th := e.Th
	if d.cancel.Clicked(gtx) {
		if d.busy != nil {
			d.busy()
			d.busy = nil
		}
		d.Open = false
	}
	if d.save.Clicked(gtx) {
		d.run(e, false)
	}
	if d.copy.Clicked(gtx) {
		d.run(e, true)
	}
	if step := btoi(d.later.Clicked(gtx)) - btoi(d.earlier.Clicked(gtx)); step != 0 {
		d.mu.Lock()
		if next := d.line + step; next >= 0 && next < len(d.song.Lines) {
			d.line = next
			d.startAt()
		}
		d.mu.Unlock()
		d.pendingAt = time.Time{}
	}
	if d.section.Changed() {
		d.pending, d.pendingAt = float64(d.section.Value), gtx.Now
	}
	if !d.pendingAt.IsZero() {
		if rest := d.pendingAt.Add(300 * time.Millisecond); gtx.Now.Before(rest) {
			gtx.Execute(op.InvalidateCmd{At: rest})
		} else {
			d.mu.Lock()
			d.setStart(d.pending)
			d.mu.Unlock()
			d.pendingAt = time.Time{}
		}
	}
	d.mu.Lock()
	working := d.working
	d.mu.Unlock()
	_, ready := d.card()
	d.cancel.Kind, d.cancel.Label = kit.PlaqueQuiet, i18n.T("Cancel")
	d.save.Kind, d.save.Label, d.save.Busy = kit.PlaqueQuiet, i18n.T("Save"), working != "" || !ready
	d.copy.Kind, d.copy.Label, d.copy.Busy = kit.PlaqueGold, i18n.T("Copy"), working != "" || !ready
	d.copy.Icon = look.Icon.Share
	if working != "" {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	}

	d.dialog.Open = d.Open
	d.dialog.Width = shareDialogWidth
	dims := d.dialog.Layout(gtx, th.Theme, i18n.T("Share card"), func(gtx layout.Context) layout.Dimensions {
		return d.body(gtx, e)
	}, look.DialogActions(
		func(gtx layout.Context) layout.Dimensions { return d.cancel.Layout(gtx, th.Theme) },
		func(gtx layout.Context) layout.Dimensions { return d.save.Layout(gtx, th.Theme) },
		func(gtx layout.Context) layout.Dimensions { return d.copy.Layout(gtx, th.Theme) },
	))
	if d.dialog.Closed() {
		d.Open = false
	}
	if !d.Open && d.wasOpen {
		d.close()
		d.wasOpen = false
	}
	return dims
}

func itoa(n int) string {
	if n <= 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

func (d *ShareDialog) body(gtx layout.Context, e *env.Env) layout.Dimensions {
	th := e.Th
	return layout.Flex{Alignment: layout.Start}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.previewBox(gtx, e)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(28)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			group := func(title string, choice *look.FlowChoice, hint string) layout.Widget {
				return func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return kit.Label{Style: th.T.Label, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, title)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return choice.Layout(gtx, th) }),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if hint == "" {
								return layout.Dimensions{}
							}
							return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return kit.Label{Style: th.T.Detail, Color: th.R.Fg3, MaxLines: 2}.Layout(gtx, th.Theme, hint)
							})
						}),
					)
				}
			}
			kindHint := map[share.Kind]string{
				share.Picture: i18n.T("A still, sharp at full size."),
				share.Video:   i18n.T("Twelve seconds with the song's sound. Stories, Reels and X play it."),
				share.GIF:     i18n.T("Loops anywhere, smaller, without sound. Discord and Telegram play it."),
			}[share.Kinds[d.kind.Selected]]
			gap := layout.Spacer{Height: unit.Dp(18)}.Layout
			children := []layout.FlexChild{
				layout.Rigid(group(i18n.T("Look"), &d.style, "")),
				layout.Rigid(gap),
				layout.Rigid(group(i18n.T("Shape"), &d.format, i18n.Word(look.CardFormats[d.format.Selected].Hint()))),
				layout.Rigid(gap),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.sectionChoice(gtx, e) }),
			}
			if look.CardStyles[d.style.Selected] == look.CardHolo {
				children = append(children, layout.Rigid(gap), layout.Rigid(group(i18n.T("Finish\u0004surface"), &d.finish, d.finishHint())))
			}
			children = append(children,
				layout.Rigid(gap),
				layout.Rigid(group(i18n.T("Background"), &d.ground, "")),
				layout.Rigid(gap),
				layout.Rigid(group(i18n.T("Save as"), &d.kind, kindHint)),
			)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}),
	)
}

// finishHint says what rarity the song has earned and what the next needs.
func (d *ShareDialog) finishHint() string {
	d.mu.Lock()
	plays, earned := d.song.Plays, d.earned
	d.mu.Unlock()
	hint := i18n.Tf("Played %d times in 30 days.", plays)
	if plays == 1 {
		hint = i18n.T("Played once in 30 days.")
	}
	if earned < look.RarityMythic {
		next := earned + 1
		hint += " " + i18n.Tf("%s at %d plays.", next.Name(), next.Plays())
	}
	return hint
}

// sectionChoice picks the part of the song the card holds: a slider over
// the whole song for where its 12 seconds start, and the lyric line sung
// there with steps to the line before and after. The video's sound, the
// GIF's words and the picture's moment all come from here.
func (d *ShareDialog) sectionChoice(gtx layout.Context, e *env.Env) layout.Dimensions {
	th := e.Th
	d.mu.Lock()
	line, lines := d.line, d.song.Lines
	start, duration, now := d.song.Position, d.song.Duration, d.now
	d.mu.Unlock()
	if !d.pendingAt.IsZero() {
		start = d.pending
	} else {
		d.section.Value = float32(start)
	}
	loop := look.CardLoop.Seconds()
	slide := duration > loop+1
	if !slide && len(lines) == 0 {
		return layout.Dimensions{}
	}
	span := i18n.Tf("%s to %s", clockText(start), clockText(start+loop))
	if duration > 0 {
		span = i18n.Tf("%s to %s of %s", clockText(start), clockText(min(start+loop, duration)), clockText(duration))
	}
	hint := i18n.T("Drag to choose the 12 seconds the card plays.")
	if start == now && now > 0 {
		hint = i18n.T("Starts where the song is playing now. Drag to choose another part.")
	}
	button := gtx.Dp(36)
	d.earlier.Kind, d.earlier.Small, d.earlier.Icon, d.earlier.Description = kit.PlaqueQuiet, true, look.Icon.Back, i18n.T("Earlier line")
	d.later.Kind, d.later.Small, d.later.Icon, d.later.Description = kit.PlaqueQuiet, true, look.Icon.Forward, i18n.T("Later line")
	step := func(plaque *kit.IconPlaque, enabled bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(button, button))
			if !enabled {
				gtx = gtx.Disabled()
			}
			return plaque.Layout(gtx, th.Theme)
		}
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Label, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, i18n.T("Section"))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return kit.Label{Style: th.T.Mono, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, span)
				}),
			)
		}),
	}
	if slide {
		d.section.Min, d.section.Max, d.section.Step, d.section.Label = 0, float32(duration-loop), 1, i18n.T("Where the card starts")
		children = append(children,
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.section.Layout(gtx, th.Theme) }),
		)
	}
	if len(lines) > 0 {
		text := lines[min(line, len(lines)-1)].Text
		children = append(children,
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(step(&d.earlier, line > 0)),
					layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return kit.Label{Style: th.T.Body, Color: th.R.Fg, MaxLines: 2}.Layout(gtx, th.Theme, text)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
					layout.Rigid(step(&d.later, line < len(lines)-1)),
				)
			}),
		)
	}
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return kit.Label{Style: th.T.Detail, Color: th.R.Fg3, MaxLines: 2}.Layout(gtx, th.Theme, hint)
		})
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// previewBox fits the card's shape into the preview square and plays it.
func (d *ShareDialog) previewBox(gtx layout.Context, e *env.Env) layout.Dimensions {
	box := gtx.Dp(sharePreview)
	size := look.CardFormats[d.format.Selected].Size()
	height := box
	width := box * size.X / size.Y
	if width > box {
		width, height = box, box*size.Y/size.X
	}
	d.preview(gtx, e, height)
	area := image.Pt(box*3/4, box)
	if size.X > size.Y {
		area.X = box
	}
	outer := layout.Dimensions{Size: area}
	at := image.Pt((area.X-width)/2, (area.Y-height)/2)
	rect := image.Rectangle{Min: at, Max: at.Add(image.Pt(width, height))}
	cut := gtx.Dp(e.Th.Cut.Token)

	d.mu.Lock()
	frames, still, started := d.frames, d.still, d.started
	d.mu.Unlock()
	var frame *paint.ImageOp
	switch {
	case len(frames) > 0:
		elapsed := gtx.Now.Sub(started)
		index := int(elapsed*sharePreviewFPS/time.Second) % len(frames)
		frame = &frames[index]
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / sharePreviewFPS)})
	case still != nil:
		frame = still
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	default:
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	}
	shape := clip.Outline{Path: look.PartPath(gtx, e.Th, rect, cut, e.Th.Spec().Corner.Card)}.Op().Push(gtx.Ops)
	if frame == nil {
		paint.Fill(gtx.Ops, e.Th.R.Stone2)
	} else {
		stack := op.Offset(rect.Min).Push(gtx.Ops)
		cell := gtx
		cell.Constraints = layout.Exact(rect.Size())
		widget.Image{Src: *frame, Fit: widget.Fill, Scale: 1 / gtx.Metric.PxPerDp}.Layout(cell)
		stack.Pop()
	}
	d.mu.Lock()
	working, progress := d.working, d.progress
	d.mu.Unlock()
	if working != "" {
		d.progressOver(gtx, e, rect, working, progress)
	}
	shape.Pop()
	return outer
}

// progressOver dims the playing preview while a card is made and says how
// far along it is, with a bar along the preview's foot.
func (d *ShareDialog) progressOver(gtx layout.Context, e *env.Env, rect image.Rectangle, working string, progress float32) {
	th := e.Th
	paint.FillShape(gtx.Ops, palette.WithAlpha(th.R.Ground, .74), clip.Rect(rect).Op())
	cell := gtx
	cell.Constraints = layout.Constraints{Max: rect.Size()}
	big := record(cell, func(gtx layout.Context) layout.Dimensions {
		return kit.Label{Style: th.T.Title, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, itoa(int(progress*100))+"%")
	})
	small := record(cell, func(gtx layout.Context) layout.Dimensions {
		return kit.Label{Style: th.T.Detail, Color: th.R.Fg2, MaxLines: 1}.Layout(gtx, th.Theme, working)
	})
	y := rect.Min.Y + (rect.Dy()-big.dims.Size.Y-small.dims.Size.Y)/2
	for _, line := range []recorded{big, small} {
		stack := op.Offset(image.Pt(rect.Min.X+(rect.Dx()-line.dims.Size.X)/2, y)).Push(gtx.Ops)
		line.call.Add(gtx.Ops)
		stack.Pop()
		y += line.dims.Size.Y
	}
	bar := gtx.Dp(4)
	track := image.Rect(rect.Min.X, rect.Max.Y-bar, rect.Max.X, rect.Max.Y)
	paint.FillShape(gtx.Ops, th.R.Edge, clip.Rect(track).Op())
	track.Max.X = track.Min.X + int(float32(track.Dx())*min(max(progress, 0), 1))
	paint.FillShape(gtx.Ops, th.Accent.Fill, clip.Rect(track).Op())
}

type recorded struct {
	call op.CallOp
	dims layout.Dimensions
}

func record(gtx layout.Context, w layout.Widget) recorded {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	return recorded{macro.Stop(), dims}
}

func copied(kind share.Kind) string {
	if kind == share.GIF {
		return i18n.T("Copied the gif. Paste it into a chat or a post.")
	}
	if kind == share.Video {
		return i18n.T("Copied the video. Paste it into a chat or a post.")
	}
	return i18n.T("Copied the picture. Paste it into a chat or a post.")
}
