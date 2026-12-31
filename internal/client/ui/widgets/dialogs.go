package widgets

import (
	"image"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/kit"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/act"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// Dialog widths, in dp: the Hub's dialog is 520; an editor takes 640.
const (
	dialogWidth       = 520
	dialogEditorWidth = 640
)

// AddToPlaylistDialog adds one or more tracks to an existing or new playlist.
// The playlists stand as the Hub's ruled list: rows that wash and lean under
// the pointer and press deeper, a mono ordinal and the playlist's name, a
// vein rule between; the wait for them is the Hub's (nothing for a second,
// then the flakes with a word). Create is the dialog's one gold.
type AddToPlaylistDialog struct {
	Open   bool
	Tracks []model.Track

	dialog     kit.Dialog
	newTitle   kit.TextField
	create     kit.Plaque
	cancel     kit.Plaque
	scroll     look.Scroller
	rows       map[string]*playlistRow
	playlists  []model.BrowseItem
	loading    bool
	loaded     bool
	err        string
	createErr  string
	busy       bool
	req        uint
	wasOpen    bool
	createOnly bool
}

// playlistRow is one playlist's retained row in the dialog.
type playlistRow struct {
	click   kit.Click
	wash    look.RowWash
	ordinal string
	at      [2]int
}

func (d *AddToPlaylistDialog) load(e *env.Env) {
	if d.loading || d.loaded {
		return
	}
	if e != nil && len(e.LibraryPlaylists) > 0 {
		d.playlists = append(d.playlists[:0], pickerPlaylists(e.LibraryPlaylists)...)
		d.loaded = true
		return
	}
	d.loading = true
	act.Call[[]model.BrowseItem](e, protocol.MethodGetLibrary, protocol.Null{}, func(items []model.BrowseItem, err error) {
		d.loading = false
		d.loaded = true
		if err != nil {
			d.err = err.Error()
			return
		}
		d.playlists = append(d.playlists[:0], pickerPlaylists(items)...)
	})
}

// pickerPlaylists keeps the playlists the add-to dialog offers: device and
// account playlists, but only Spotify ones the account owns or can edit.
func pickerPlaylists(items []model.BrowseItem) []model.BrowseItem {
	var out []model.BrowseItem
	for _, item := range items {
		if model.IsRyotunesOwn(item.ID) && !strings.HasPrefix(item.ID, model.LocalPlaylistPrefix) {
			continue
		}
		if source := model.ProviderOf(item.ID); (source == model.ProviderSpotify || source == model.ProviderSubsonic) && !item.Editable {
			continue
		}
		if strings.EqualFold(item.Kind, "playlist") || strings.HasPrefix(item.ID, model.LocalPlaylistPrefix) {
			out = append(out, item)
		}
	}
	return out
}

func addTracksToPlaylist(e *env.Env, playlistID string, tracks []model.Track, index int, done func(bool)) {
	if index >= len(tracks) {
		if e.Toast != nil {
			e.Toast(i18n.T("Added to playlist"), env.ToastSuccess)
		}
		done(true)
		return
	}
	finish := func(_ protocol.Null, err error) {
		if err != nil {
			if e.Toast != nil {
				e.Toast(err.Error(), env.ToastError)
			}
			done(false)
			return
		}
		addTracksToPlaylist(e, playlistID, tracks, index+1, done)
	}
	if strings.HasPrefix(playlistID, model.LocalPlaylistPrefix) {
		act.Call[protocol.Null](e, protocol.MethodAddToLocalPlaylist, protocol.AddToLocalPlaylistParams{PlaylistID: playlistID, Item: tracks[index]}, finish)
		return
	}
	act.Call[protocol.Null](e, protocol.MethodAddToPlaylist, protocol.PlaylistTrackParams{PlaylistID: playlistID, VideoID: tracks[index].VideoID}, finish)
}

func (d *AddToPlaylistDialog) add(e *env.Env, playlistID string) {
	if d.busy || playlistID == "" || len(d.Tracks) == 0 {
		return
	}
	d.busy = true
	d.addTracks(e, playlistID, append([]model.Track(nil), d.Tracks...), d.req)
}

// addTracks adds every song even if the window goes; req, taken at the press,
// only says whether this window is still the one to close.
func (d *AddToPlaylistDialog) addTracks(e *env.Env, playlistID string, tracks []model.Track, req uint) {
	addTracksToPlaylist(e, playlistID, tracks, 0, func(ok bool) {
		if d.req != req {
			return
		}
		d.busy = false
		if ok {
			d.close()
		}
	})
}

// close also forgets the opening: menu dialogs are not laid once closed, so
// Layout would not see it and the next opening would keep this one's token.
func (d *AddToPlaylistDialog) close() {
	d.Open, d.dialog.Open, d.wasOpen = false, false, false
}

func (d *AddToPlaylistDialog) createPlaylist(e *env.Env) {
	title := strings.TrimSpace(d.newTitle.Text())
	if title == "" {
		title = i18n.T("New playlist")
	}
	tracks := append([]model.Track(nil), d.Tracks...)
	d.busy = true
	d.createErr = ""
	req := d.req
	act.Call[protocol.PlaylistIDResult](e, protocol.MethodCreatePlaylist, protocol.CreatePlaylistParams{Title: title}, func(id protocol.PlaylistIDResult, err error) {
		if err != nil {
			if d.req == req {
				d.busy = false
				d.createErr = err.Error()
			}
			if e.Toast != nil {
				e.Toast(err.Error(), env.ToastError)
			}
			return
		}
		if len(tracks) > 0 {
			d.addTracks(e, string(id), tracks, req)
			return
		}
		if e.Toast != nil {
			e.Toast(i18n.T("Playlist created"), env.ToastSuccess)
		}
		if d.req != req {
			return
		}
		d.busy = false
		d.close()
		if e.Nav != nil {
			e.Nav.Push(env.Route{Kind: env.RoutePlaylist, ID: string(id), Title: title})
		}
	})
}

func (d *AddToPlaylistDialog) playlistRow(id string) *playlistRow {
	if d.rows == nil {
		d.rows = make(map[string]*playlistRow)
	}
	row := d.rows[id]
	if row == nil {
		row = new(playlistRow)
		d.rows[id] = row
	}
	return row
}

// playlistRowLayout draws one playlist row: the wash with its lean and
// press, the ordinal in mono fg3, the playlist glyph and name, and a vein
// rule under it.
func playlistRowLayout(gtx layout.Context, e *env.Env, row *playlistRow, index, count int, title string) layout.Dimensions {
	th := e.Th
	digits := ordinalDigits(count)
	if row.ordinal == "" || row.at != [2]int{index, digits} {
		row.at = [2]int{index, digits}
		row.ordinal = padOrdinal(index+1, digits)
	}
	row.wash.Update(gtx, th, row.click.Hovered(), row.click.Pressed())
	height := gtx.Dp(44)
	size := image.Pt(gtx.Constraints.Max.X, height)
	rowGTX := gtx
	rowGTX.Constraints = layout.Exact(size)
	return row.click.Layout(rowGTX, func(gtx layout.Context) layout.Dimensions {
		bounds := image.Rectangle{Max: size}
		hair := max(1, gtx.Dp(1))
		if index+1 < count && th.Engraved() {
			paint.FillShape(gtx.Ops, th.R.Line(), clip.Rect(image.Rect(0, height-hair, size.X, height)).Op())
		}
		row.wash.PaintOn(gtx, th, &row.click, image.Rect(0, hair, size.X, height-hair), gtx.Dp(th.Cut.Small))
		lean := op.Offset(image.Pt(row.wash.Lean(gtx)+gtx.Dp(8), 0)).Push(gtx.Ops)
		x := 0
		place := func(w layout.Widget) {
			cell := gtx
			cell.Constraints = layout.Constraints{Max: image.Pt(max(0, size.X-x-gtx.Dp(16)), height)}
			record := op.Record(gtx.Ops)
			dims := w(cell)
			call := record.Stop()
			offset := op.Offset(image.Pt(x, (height-dims.Size.Y)/2)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			offset.Pop()
			x += dims.Size.X
		}
		if th.Engraved() {
			place(func(gtx layout.Context) layout.Dimensions {
				return kit.Label{Style: th.Num(), Color: th.R.Fg3, MaxLines: 1}.Layout(gtx, th.Theme, row.ordinal)
			})
			x += gtx.Dp(13)
		}
		place(func(gtx layout.Context) layout.Dimensions {
			return drawScaledIcon(gtx, th, look.Icon.Playlist, th.R.Fg2, 18, row.wash.GlyphScale())
		})
		x += gtx.Dp(12)
		place(func(gtx layout.Context) layout.Dimensions {
			return kit.Label{Style: th.T.Label, Color: th.R.Fg, MaxLines: 1}.Layout(gtx, th.Theme, title)
		})
		lean.Pop()
		if gtx.Focused(&row.click.Clickable) {
			kit.FocusRing(gtx, th.Theme, bounds, gtx.Dp(th.Cut.Small))
		}
		return layout.Dimensions{Size: size}
	})
}

// loadingPlaylists is the dialog's own wait, apart from any page's.
const loadingPlaylists LoadingShape = 100

func (d *AddToPlaylistDialog) body(gtx layout.Context, e *env.Env) layout.Dimensions {
	if d.create.Clicked(gtx) && !d.busy {
		d.createPlaylist(e)
	}
	d.newTitle.Label = i18n.T("Playlist name")
	d.newTitle.Placeholder = i18n.T("Playlist title")
	d.newTitle.Help = i18n.T("Create a playlist and add these songs.")
	if d.createOnly {
		d.newTitle.Help = i18n.T("Create an empty playlist.")
	}
	d.create.Kind, d.create.Icon, d.create.Label = kit.PlaqueGold, look.Icon.Add, i18n.T("Create playlist")
	d.create.Busy = d.busy
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			look.EditKeys(gtx, &d.newTitle.Editor)
			return d.newTitle.Layout(gtx, e.Th.Theme)
		}),
	}
	if d.createErr != "" {
		children = append(children,
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Detail, e.Th.R.Jasper, d.createErr)))
	}
	if d.createOnly {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Start}.Layout(gtx, children...)
	}
	children = append(children,
		layout.Rigid(layout.Spacer{Height: unit.Dp(21)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			mark := ""
			if d.loaded && len(d.playlists) > 0 {
				mark = look.Count(e.Th, len(d.playlists))
			}
			return RuledHead(gtx, e, i18n.T("Your playlists"), mark, nil)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
	)
	switch {
	case d.loading:
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			elapsed, clock := waitFor(gtx, e, loadingPlaylists)
			height := gtx.Dp(44)
			if elapsed < waitQuiet {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, height)}
			}
			line := workLine(gtx, e, clock, elapsed, i18n.T("Loading your playlists"))
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, max(height, line.Size.Y))}
		}))
	case d.err != "":
		children = append(children, layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Detail, e.Th.R.Jasper, d.err)))
	case len(d.playlists) == 0:
		children = append(children, layout.Rigid(kit.Text(e.Th.Theme, e.Th.T.Body, e.Th.R.Fg2, i18n.T("You have no playlists yet. Create one above."))))
	default:
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(280))
			return d.scroll.Layout(gtx, e.Th, len(d.playlists), func(gtx layout.Context, index int) layout.Dimensions {
				playlist := d.playlists[index]
				row := d.playlistRow(playlist.ID)
				if row.click.Clicked(gtx) {
					d.add(e, playlist.ID)
				}
				return playlistRowLayout(gtx, e, row, index, len(d.playlists), playlist.Title)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.Start}.Layout(gtx, children...)
}

// Layout draws the Add to playlist dialog and dispatches its actions.
func (d *AddToPlaylistDialog) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	if d.Open && !d.wasOpen {
		d.loaded, d.loading, d.err = false, false, ""
		d.playlists = nil
		d.rows = nil
		d.createErr = ""
		d.busy = false
		d.req++
		d.newTitle.SetText("New playlist")
	}
	d.wasOpen = d.Open
	if d.Open && !d.createOnly {
		d.load(e)
	}
	if d.cancel.Clicked(gtx) {
		d.Open = false
	}
	d.cancel.Kind, d.cancel.Label = kit.PlaqueQuiet, i18n.T("Cancel")
	d.dialog.Open = d.Open
	d.dialog.Width = dialogWidth
	title := i18n.T("Add to playlist")
	if d.createOnly {
		title = i18n.T("New playlist")
	}
	dims := d.dialog.Layout(gtx, e.Th.Theme, title,
		func(gtx layout.Context) layout.Dimensions { return d.body(gtx, e) },
		look.DialogActions(func(gtx layout.Context) layout.Dimensions { return d.cancel.Layout(gtx, e.Th.Theme) }, func(gtx layout.Context) layout.Dimensions { return d.create.Layout(gtx, e.Th.Theme) }))
	if d.dialog.Closed() {
		d.Open = false
	}
	d.Open = d.dialog.Open
	if !d.Open {
		d.wasOpen = false
	}
	return dims
}

// NewPlaylistDialog creates an empty playlist and opens it.
type NewPlaylistDialog struct {
	Open bool

	add    AddToPlaylistDialog
	handed bool
}

// Layout draws the new playlist dialog and dispatches its actions.
func (d *NewPlaylistDialog) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	// hand Open over on the opening edge only: rewriting it every frame
	// would undo the answer that closes the dialog between two frames
	if d.Open && !d.handed {
		d.add.Open = true
	}
	d.add.Tracks = nil
	d.add.createOnly = true
	dimensions := d.add.Layout(gtx, e)
	d.Open = d.add.Open
	d.handed = d.Open
	return dimensions
}

// EditPlaylistDialog edits owned playlist metadata and protected deletion.
type EditPlaylistDialog struct {
	Open bool
	Page *model.PlaylistPage

	dialog      kit.Dialog
	title       kit.TextField
	description kit.TextField
	public      kit.Toggle
	save        kit.Plaque
	cover       kit.Plaque
	delete      kit.Plaque
	cancel      kit.Plaque
	initialized *model.PlaylistPage
	saveBusy    bool
	coverBusy   bool
	deleteBusy  bool
	req         uint
	wasOpen     bool
}

// close forgets the opening too, as AddToPlaylistDialog.close does.
func (d *EditPlaylistDialog) close() {
	d.Open, d.dialog.Open, d.wasOpen = false, false, false
}

func playlistTitle(page *model.PlaylistPage) string {
	if page != nil && page.Title != nil && strings.TrimSpace(*page.Title) != "" {
		return strings.TrimSpace(*page.Title)
	}
	return i18n.T("Playlist")
}

func (d *EditPlaylistDialog) initialize() {
	if d.Page == nil || d.initialized == d.Page {
		return
	}
	d.initialized = d.Page
	d.title.SetText(playlistTitle(d.Page))
	d.description.SetText(textValue(d.Page.Description))
	d.public.Value = d.Page.Privacy != nil && strings.EqualFold(*d.Page.Privacy, "PUBLIC")
}

func currentPlaylistID(e *env.Env) string {
	if e.Nav == nil {
		return ""
	}
	return e.Nav.Current().ID
}

func (d *EditPlaylistDialog) savePlaylist(e *env.Env) {
	id := currentPlaylistID(e)
	name := strings.TrimSpace(d.title.Text())
	if name == "" {
		d.title.Error = i18n.T("Name this playlist")
		return
	}
	d.title.Error = ""
	description := strings.TrimSpace(d.description.Text())
	public := d.public.Value
	d.saveBusy = true
	page, req := d.Page, d.req
	act.Call[protocol.Null](e, protocol.MethodEditPlaylistDetails, protocol.EditPlaylistDetailsParams{
		PlaylistID: id, Name: &name, Description: &description, Public: &public,
	}, func(_ protocol.Null, err error) {
		if d.req == req {
			d.saveBusy = false
		}
		if err != nil {
			if e.Toast != nil {
				e.Toast(err.Error(), env.ToastError)
			}
			return
		}
		if page != nil {
			page.Title = &name
			page.Description = &description
			privacy := "PRIVATE"
			if public {
				privacy = "PUBLIC"
			}
			page.Privacy = &privacy
		}
		if e.Toast != nil {
			e.Toast(i18n.T("Playlist saved"), env.ToastSuccess)
		}
		if d.req == req {
			d.close()
		}
	})
}

func (d *EditPlaylistDialog) changeCover(e *env.Env) {
	d.coverBusy = true
	page, req := d.Page, d.req
	act.Call[protocol.SetPlaylistCoverResult](e, protocol.MethodSetPlaylistCover, protocol.SetPlaylistCoverParams{
		PlaylistID: currentPlaylistID(e), Pick: true,
	}, func(result protocol.SetPlaylistCoverResult, err error) {
		if d.req == req {
			d.coverBusy = false
		}
		if err != nil {
			if e.Toast != nil {
				e.Toast(err.Error(), env.ToastError)
			}
			return
		}
		if page != nil {
			page.Cover = result.Cover
			page.Thumbnail = result.Thumbnail
		}
		if e.Toast != nil {
			e.Toast(i18n.T("Playlist cover changed"), env.ToastSuccess)
		}
	})
}

func deleteConfirmCopy(id, name string) (title, body, proof string) {
	if !strings.HasPrefix(id, model.LocalPlaylistPrefix) {
		return i18n.T("Delete this playlist?"), i18n.T("This removes it from your account. It can't be undone."), ""
	}
	return i18n.T("Delete playlist"), i18n.Tf("This deletes %s and removes it from your library.", name), name
}

func (d *EditPlaylistDialog) deletePlaylist(e *env.Env) {
	if e.Confirm == nil {
		return
	}
	name := playlistTitle(d.Page)
	id := currentPlaylistID(e)
	title, body, proof := deleteConfirmCopy(id, name)
	e.Confirm(title, body, i18n.T("Delete"), proof, func() {
		d.deleteBusy = true
		req := d.req
		act.Call[protocol.Null](e, protocol.MethodDeletePlaylist, protocol.PlaylistIDParams{PlaylistID: id}, func(_ protocol.Null, err error) {
			if d.req == req {
				d.deleteBusy = false
			}
			if err != nil {
				if e.Toast != nil {
					e.Toast(err.Error(), env.ToastError)
				}
				return
			}
			if e.Toast != nil {
				e.Toast(i18n.Tf("%s deleted", name), env.ToastSuccess)
			}
			if d.req == req {
				d.close()
			}
			// leave only the page of the playlist that is gone
			if e.Nav != nil && currentPlaylistID(e) == id {
				e.Nav.Back()
			}
		})
	})
}

func (d *EditPlaylistDialog) body(gtx layout.Context, e *env.Env) layout.Dimensions {
	d.title.Label, d.title.Placeholder = i18n.T("Title"), i18n.T("Playlist title")
	d.description.Label, d.description.Placeholder = i18n.T("Description"), i18n.T("Describe this playlist")
	d.public.Label = i18n.T("Public playlist")
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			look.EditKeys(gtx, &d.title.Editor)
			return d.title.Layout(gtx, e.Th.Theme)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(21)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			look.EditKeys(gtx, &d.description.Editor)
			return d.description.Layout(gtx, e.Th.Theme)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(21)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.public.Layout(gtx, e.Th.Theme) }),
	)
}

// Layout draws the owned-playlist editor and its actions.
func (d *EditPlaylistDialog) Layout(gtx layout.Context, e *env.Env) layout.Dimensions {
	if d.Open && !d.wasOpen {
		d.req++
		d.saveBusy, d.coverBusy, d.deleteBusy = false, false, false
	}
	d.wasOpen = d.Open
	if d.Open {
		d.initialize()
	}
	if d.save.Clicked(gtx) && !d.saveBusy {
		d.savePlaylist(e)
	}
	if d.cover.Clicked(gtx) && !d.coverBusy {
		d.changeCover(e)
	}
	if d.delete.Clicked(gtx) && !d.deleteBusy {
		d.deletePlaylist(e)
	}
	if d.cancel.Clicked(gtx) {
		d.Open = false
	}
	d.delete.Kind, d.delete.Icon, d.delete.Label, d.delete.Busy = kit.PlaqueDangerLine, look.Icon.Remove, i18n.T("Delete"), d.deleteBusy
	d.cover.Kind, d.cover.Icon, d.cover.Label, d.cover.Busy = kit.PlaqueQuiet, look.Icon.Album, i18n.T("Change cover"), d.coverBusy
	d.cancel.Kind, d.cancel.Label = kit.PlaqueQuiet, i18n.T("Cancel")
	d.save.Kind, d.save.Label, d.save.Busy = kit.PlaqueGold, i18n.T("Save"), d.saveBusy
	d.dialog.Open = d.Open
	d.dialog.Width = dialogEditorWidth
	dims := d.dialog.Layout(gtx, e.Th.Theme, i18n.T("Edit playlist"),
		func(gtx layout.Context) layout.Dimensions { return d.body(gtx, e) },
		look.DialogActions(func(gtx layout.Context) layout.Dimensions { return d.delete.Layout(gtx, e.Th.Theme) }, func(gtx layout.Context) layout.Dimensions { return d.cover.Layout(gtx, e.Th.Theme) }, func(gtx layout.Context) layout.Dimensions { return d.cancel.Layout(gtx, e.Th.Theme) }, func(gtx layout.Context) layout.Dimensions { return d.save.Layout(gtx, e.Th.Theme) }))
	if d.dialog.Closed() {
		d.Open = false
	}
	d.Open = d.dialog.Open
	if !d.Open {
		d.initialized = nil
		d.wasOpen = false
	}
	return dims
}
