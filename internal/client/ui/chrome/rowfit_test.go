package chrome

import (
	"fmt"
	"image"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/anim"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/design"
	"github.com/ryoku-dev/ryoku/docs/lithic/library/go/palette"
	"github.com/ryoku-dev/ryotunes/internal/client/state"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/env"
	"github.com/ryoku-dev/ryotunes/internal/client/ui/look"
	"github.com/ryoku-dev/ryotunes/internal/i18n"
	"github.com/ryoku-dev/ryotunes/internal/model"
	"github.com/ryoku-dev/ryotunes/internal/protocol"
)

// rowfitKeys are the side bar's words; a language's row follows their order, and
// an empty word shows in English, as Japanese does (the catalog has none).
var rowfitKeys = []string{"Home", "Library", "Radio", "Downloads", "Recap", "Collection", "Playlists", "Settings", "New playlist", "Liked songs", "%s songs", "%s song", "No songs yet", "Playlist · ", "Album · %s", "Playlist", "Album", "Artist", "Account", "Playback", "Sound", "Lyrics", "Local music", "Appearance", "Integrations", "Data and storage", "Diagnostics", "About"}

var rowfitWords = map[string][]string{
	"en":    {},
	"de":    {"Start", "Bibliothek", "Radio", "Downloads", "Rückblick", "Sammlung", "Wiedergabelisten", "Einstellungen", "Neue Playlist", "Lieblingssongs", "%s Songs", "%s Song", "Noch keine Songs", "Wiedergabeliste · ", "Album · %s", "Wiedergabeliste", "Album", "Künstler", "Konto", "Wiedergabe", "Ton", "Liedtext", "Lokale Musik", "Aussehen", "Integrationen", "Daten und Speicher", "Diagnose", "Über"},
	"es":    {"Inicio", "Biblioteca", "Radio", "Descargas", "Resumen", "Colección", "Listas de reproducción", "Ajustes", "Lista de reproducción nueva", "Canciones que te gustan", "%s canciones", "%s canción", "Aún no hay canciones", "Lista · ", "Álbum · %s", "Lista de reproducción", "Álbum", "Artista", "Cuenta", "Reproducción", "Sonido", "Letras", "Música local", "Apariencia", "Integraciones", "Datos y almacenamiento", "Diagnóstico", "Acerca de"},
	"fr":    {"Accueil", "Bibliothèque", "Radio", "Téléchargements", "Récap", "Collection", "Listes de lecture", "Paramètres", "Nouvelle liste de lecture", "Titres likés", "%s titres", "%s titre", "Aucun titre pour l'instant", "Playlist · ", "Album · %s", "Liste de lecture", "Album", "Artiste", "Compte", "Lecture", "Son", "Paroles", "Musique locale", "Apparence", "Intégrations", "Données et stockage", "Diagnostic", "À propos"},
	"hi":    {"होम", "लाइब्रेरी", "रेडियो", "डाउनलोड", "सार", "संग्रह", "प्लेलिस्ट", "सेटिंग्स", "नई प्लेलिस्ट", "पसंद किए गए गाने", "%s गाने", "%s गाना", "अभी कोई गाना नहीं", "प्लेलिस्ट · ", "एल्बम · %s", "प्लेलिस्ट", "एल्बम", "कलाकार", "खाता", "प्लेबैक", "ध्वनि", "बोल", "लोकल संगीत", "दिखावट", "एकीकरण", "डेटा और स्टोरेज", "डायग्नोस्टिक्स", "जानकारी"},
	"ja":    {},
	"it":    {"Home", "Libreria", "Radio", "Download", "Riepilogo", "Raccolta", "Playlist", "Impostazioni", "Nuova playlist", "Brani che ti piacciono", "%s canzoni", "%s canzone", "Ancora nessun brano", "Playlist ·", "Album · %s", "Playlist", "Album", "Artista", "Account", "Riproduzione", "Suono", "Testi", "Musica locale", "Aspetto", "Integrazioni", "Dati e archiviazione", "Diagnostica", "Info"},
	"pt_BR": {"Início", "Biblioteca", "Rádio", "Downloads", "Retrospectiva", "Coleção", "Listas de reprodução", "Configurações", "Nova playlist", "Músicas Curtidas", "%s músicas", "%s música", "Nenhuma música ainda", "Playlist · ", "Álbum · %s", "Playlist", "Álbum", "Artista", "Conta", "Reprodução", "Som", "Letras", "Música local", "Aparência", "Integrações", "Dados e armazenamento", "Diagnóstico", "Sobre"},
	"ru":    {"Главная", "Библиотека", "Радио", "Загрузки", "Итоги", "Коллекция", "Плейлисты", "Настройки", "Новый плейлист", "Любимые треки", "Песен: %s", "%s песня", "Песен пока нет", "Плейлист · ", "Альбом · %s", "Плейлист", "Альбом", "Исполнитель", "Учётная запись", "Воспроизведение", "Звук", "Текст песни", "Локальная музыка", "Внешний вид", "Интеграции", "Данные и хранилище", "Диагностика", "Сведения"},
}

var rowfitLangs = []string{"en", "de", "es", "fr", "hi", "it", "ja", "pt_BR", "ru"}

var rowfitStyles = []struct {
	name   string
	design design.Style
}{{"lithic", design.Lithic}, {"material", design.Material}, {"adwaita", design.Adwaita}, {"fluent", design.Fluent}}

// rowfitSpeak puts a language in force until the test ends.
func rowfitSpeak(t *testing.T, lang string) {
	t.Helper()
	table := i18n.Table()
	saved := maps.Clone(table)
	t.Cleanup(func() { clear(table); maps.Copy(table, saved) })
	clear(table)
	for i, word := range rowfitWords[lang] {
		table[strings.TrimSpace(rowfitKeys[i])] = strings.TrimSpace(word)
	}
}

// The names a person or a provider gave; they are cut in any language.
const (
	userName   = "Songs for a very long drive home at night"
	userArtist = "The Extraordinarily Long Orchestra of the Northern Hills"
)

// rowfitSidebar is a side bar with every kind of line: long user names, a playing
// list, a running download and the Settings outline.
func rowfitSidebar(t *testing.T, d design.Style) *treeHarness {
	t.Helper()
	h := newTreeHarness(t)
	h.e.Th.SetDesktop(palette.Desktop{Design: d, Gloss: true, Roles: palette.Signature(true)})
	anim.SetReduce(true)
	playing := userName
	snapshot := protocol.Snapshot{Provider: model.ProviderYouTube}
	snapshot.Queue.SourceName = &playing
	snapshot.Downloads.ActiveCount = 3
	h.e.Store = state.New(snapshot)
	count, artist := "256 songs", userArtist
	sidebar := &h.sidebar
	sidebar.loaded, sidebar.loadedProvider, sidebar.likedCount = true, snapshot.Provider, 256
	sidebar.loadedSignedIn = providerSignedIn(h.e.Store.Snapshot(), snapshot.Provider)
	sidebar.playlists = []model.BrowseItem{
		{Kind: "playlist", ID: "PL1", Title: playing, Subtitle: &count},
		{Kind: "playlist", ID: "PL2", Title: "Mix"},
		{Kind: "album", ID: "AL1", Title: "Mineral lines", Subtitle: &artist},
		{Kind: "artist", ID: "AR1", Title: "Kite"},
	}
	sidebar.tree.initialize()
	sidebar.SetOutline(&fakeOutline{names: twelveSections, went: -1})
	h.nav.current = env.Route{Kind: env.RouteSettings}
	return h
}

type rowfitPartDrawn struct {
	kind, text string
	box        image.Rectangle
}

// rowfitDraw lays the side bar out width dp wide and returns every line's parts.
func rowfitDraw(h *treeHarness, width int) map[*treeRow][]rowfitPartDrawn {
	h.size = image.Pt(int(float32(width)*h.metric().PxPerDp), int(1400*h.metric().PxPerDp))
	got := map[*treeRow][]rowfitPartDrawn{}
	reportPart = func(row *treeRow, kind, text string, box image.Rectangle) {
		got[row] = append(got[row], rowfitPartDrawn{kind, text, box})
	}
	defer func() { reportPart = nil }()
	h.frame(time.Millisecond)
	clear(got)
	h.frame(time.Millisecond)
	return got
}

// rowfitCheck: parts apart and inside their line; a cut name ends in "…", has its
// hover text and no count or kanji beside it; a name that fits is whole.
func rowfitCheck(t *testing.T, ctx string, rail bool, parts, natural []rowfitPartDrawn) (cuts []rowfitPartDrawn) {
	t.Helper()
	var line image.Rectangle
	have, tips := map[string]bool{}, map[string]bool{}
	for _, p := range parts {
		have[p.kind] = true
		switch p.kind {
		case "row":
			line = p.box
		case "tip":
			tips[p.text] = true
		}
	}
	for i, p := range parts {
		if p.kind == "row" || p.kind == "tip" {
			continue
		}
		if !p.box.In(line) {
			t.Errorf("%s: %s %q at %v, outside the line %v", ctx, p.kind, p.text, p.box, line)
		}
		for _, q := range parts[i+1:] {
			if q.kind != "row" && q.kind != "tip" && p.box.Overlaps(q.box) {
				t.Errorf("%s: %s %q %v overlaps %s %v", ctx, p.kind, p.text, p.box, q.kind, q.box)
			}
		}
		if p.kind != "name" && p.kind != "caption" {
			continue
		}
		var full rowfitPartDrawn
		for _, n := range natural {
			if n.kind == p.kind {
				full = n
			}
		}
		if p.box.Dx() >= full.box.Dx() {
			if p.text != full.text || tips[full.text] {
				t.Errorf("%s: %q fits and is drawn %q (hover text %v)", ctx, full.text, p.text, tips[full.text])
			}
			continue
		}
		cuts = append(cuts, rowfitPartDrawn{p.kind, full.text, image.Rect(0, 0, full.box.Dx(), p.box.Dx())})
		// a label's own ellipsis is not readable back; the text drawn by hand is
		if p.text != "" && p.text != full.text && !strings.HasSuffix(p.text, "…") {
			t.Errorf("%s: %q is cut to %q, with no ellipsis", ctx, full.text, p.text)
		}
		// the folded rail hangs its hover text on the whole line
		if !rail && !tips[p.text] && !tips[full.text] {
			t.Errorf("%s: %s %q is cut (%d of %d px) with no hover text", ctx, p.kind, full.text, p.box.Dx(), full.box.Dx())
		}
		if p.kind == "name" && (have["count"] || have["gloss"]) {
			t.Errorf("%s: %q is cut with its count or kanji still there", ctx, full.text)
		}
	}
	if !rail && !have["name"] {
		t.Errorf("%s: the line draws no name", ctx)
	}
	return cuts
}

// TestSidebarLinesGiveWayToNames measures every line, open and folded, in every
// language and style. The side bar is 272 dp; 240 and 320 guard the arithmetic.
func TestSidebarLinesGiveWayToNames(t *testing.T) {
	for _, style := range rowfitStyles {
		for _, lang := range rowfitLangs {
			t.Run(style.name+"/"+lang, func(t *testing.T) {
				rowfitSpeak(t, lang)
				h := rowfitSidebar(t, style.design)
				for _, scale := range []float32{1, 1.5} {
					h.scale = scale
					// open with the outline, then the folder shut and the outline folded away
					for _, folded := range []bool{false, true} {
						tree := &h.sidebar.tree
						tree.open, tree.outlineOpen, tree.outlineFoldSet = !folded, !folded, true
						tree.unfoldSet, tree.outlineSet = false, false
						for _, rail := range []float32{0, 1} {
							h.rail = rail
							widths := []int{240, 272, 320}
							if rail == 1 {
								widths = []int{int(h.e.Th.Spec().Size.RailMedium)}
							}
							natural := rowfitDraw(h, 4000)
							want := 8 // six places, the folder and Settings
							if !folded {
								want += 6 // New playlist and five collections
								if rail == 0 {
									want += len(twelveSections)
								}
							}
							for _, width := range widths {
								lines := rowfitDraw(h, width)
								ctx := fmt.Sprintf("%ddp x%v rail %v shut %v", width, scale, rail, folded)
								if len(lines) < want {
									t.Fatalf("%s: %d lines measured, want %d or more", ctx, len(lines), want)
								}
								for row, parts := range lines {
									for _, cut := range rowfitCheck(t, ctx, rail == 1, parts, natural[row]) {
										// the report's list: our words at the usual width
										if (width == 272 || rail == 1) && scale == 1 && !folded && !strings.Contains(cut.text, userName) && !strings.Contains(cut.text, userArtist) {
											t.Logf("CUT | %s | %s | %v | %s | %d | %d", lang, style.name, rail == 1, cut.text, cut.box.Max.X, cut.box.Max.Y)
										}
									}
								}
							}
						}
					}
				}
			})
		}
	}
}

// A cut name really shows its full text under the pointer.
func TestSidebarCutNameShowsItsTextOnHover(t *testing.T) {
	rowfitSpeak(t, "es")
	h := rowfitSidebar(t, design.Adwaita)
	lines := rowfitDraw(h, 272)
	h.e.Th.Motion.TooltipDelay = 0
	var at f32.Point
	for _, parts := range lines {
		// the first leaf is New playlist, too long in Spanish
		for i, p := range parts {
			if p.kind == "tip" && p.text == "Lista de reproducción nueva" {
				// its name is reported right after
				name := parts[i+1].box
				top := h.sidebar.tree.bodyRect.Min.Y + h.sidebar.tree.leafTops[0]
				at = f32.Pt(float32(h.sidebar.tree.bodyRect.Min.X+name.Min.X+4), float32(top+(name.Min.Y+name.Max.Y)/2))
			}
		}
	}
	if at == (f32.Point{}) {
		t.Fatal("New playlist was not cut in Spanish")
	}
	// the window's overlay host draws the tip and follows the pointer
	open := func() int { return reflect.ValueOf(h.e.Overlays).Elem().FieldByName("items").Len() }
	frame := func() {
		h.now = h.now.Add(time.Millisecond)
		h.operations.Reset()
		gtx := layout.Context{Ops: &h.operations, Now: h.now, Source: h.router.Source(), Metric: h.metric(), Constraints: layout.Exact(h.size)}
		h.sidebar.Layout(gtx, h.e, look.Expanded, 0)
		h.e.Overlays.Layout(gtx, h.e.Th)
		h.router.Frame(&h.operations)
	}
	frame()
	if open() != 0 {
		t.Fatal("the hover text stood open with no pointer")
	}
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 1, Position: at})
	for range 4 {
		frame()
	}
	if open() == 0 {
		t.Fatal("hovering the cut name showed no text")
	}
}

// A hovered line leans aside; it must keep the kanji and the count it has at rest.
func TestSidebarHoverKeepsTheCount(t *testing.T) {
	rowfitSpeak(t, "pt_BR") // "Listas de reprodução" leaves its count next to no room
	h := rowfitSidebar(t, design.Lithic)
	said := func(parts []rowfitPartDrawn) (s string) {
		for _, p := range parts {
			if p.kind != "row" {
				s += p.kind + "=" + p.text + " "
			}
		}
		return s
	}
	rest, hovered := rowfitDraw(h, 272), map[*treeRow]bool{}
	for y := 4; y < h.size.Y; y += 12 {
		h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 1, Position: f32.Pt(120, float32(y))})
		rowfitDraw(h, 272)
		for row, parts := range rowfitDraw(h, 272) {
			if row.click.Hovered() {
				hovered[row] = true
			}
			if got, want := said(parts), said(rest[row]); got != want {
				t.Fatalf("with the pointer at %d the line reads %q, at rest %q", y, got, want)
			}
		}
	}
	if len(hovered) < 14 {
		t.Fatalf("the pointer met %d lines, want 14 or more", len(hovered))
	}
}
