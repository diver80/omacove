package omacove

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The launcher (global shortcut, ⌥ Space by default) is one search field over
// everything OmaCove can do from anywhere: switch panels, arrange the active
// window, start apps, open the main window, or describe a new panel for the AI.
// ↑↓ choose, ↵ runs, esc closes.

type launchKind int

const (
	launchPanel launchKind = iota
	launchWindow
	launchOmaCove
	launchApp
	launchAI
)

var launchKindLabels = map[launchKind]string{
	launchPanel:   "Panel",
	launchWindow:  "Fenster",
	launchOmaCove: "OmaCove",
	launchApp:     "App",
	launchAI:      "KI",
}

var launchSectionTitles = map[launchKind]string{
	launchPanel:   "Panels",
	launchWindow:  "Aktives Fenster anordnen",
	launchOmaCove: "OmaCove",
	launchApp:     "Programme",
}

type launchItem struct {
	kind     launchKind
	key      string
	title    string
	subtitle string
	glyph    string     // shown when there is no app icon
	appPath  string     // for the app's own icon
	panel    *PanelSpec // panel items: Enter switches its menu bar entry
	run      func()
}

var windowTiles = []struct {
	title, glyph string
	layout       TileLayout
}{
	{"Links 50 %", "◧", TileLeftHalf},
	{"Rechts 50 %", "◨", TileRightHalf},
	{"Vollbild", "▣", TileMaximize},
	{"Zentriert 80 %", "⊡", TileCenter80},
	{"Unten 50 %", "⬓", TileBottomHalf},
}

// launcherItems lists what matches query: everything grouped by kind while it
// is empty, else the matches by quality, then the AI's offer to build it.
func (a *App) launcherItems(query string) []launchItem {
	var all []launchItem
	for _, p := range a.panels {
		p := p
		all = append(all, launchItem{
			kind: launchPanel, key: "panel-" + p.ID, title: T(p.Title), subtitle: panelStatusText(p),
			glyph: p.Icon, panel: p,
			run: func() {
				p.Enabled = !p.Enabled
				msg := T("„") + p.Title + T("“ aus der Menüleiste genommen")
				if p.Enabled {
					msg = T("„") + p.Title + T("“ in der Menüleiste")
				}
				a.persistPanelToggle(p, msg)
			},
		})
	}
	for _, tl := range windowTiles {
		if goos != "darwin" {
			break // AppleScript moves the windows; Hyprland and the others tile their own
		}
		tl := tl
		all = append(all, launchItem{
			kind: launchWindow, key: "tile-" + string(tl.layout), title: T(tl.title), glyph: tl.glyph,
			run: func() {
				a.hideLauncher()
				disp := mygo.Screen.PrimaryDisplay()
				_ = ApplyWindowTile(tl.layout, disp.WorkArea.X, disp.WorkArea.Y, disp.WorkArea.Width, disp.WorkArea.Height)
			},
		})
	}
	all = append(all,
		launchItem{kind: launchOmaCove, key: "omacove-dashboard", title: "Dashboard", glyph: "▦", run: func() {
			a.setTab(TabDashboard)
			a.showStudio()
		}},
		launchItem{kind: launchOmaCove, key: "omacove-main", title: T("Hauptfenster öffnen"), glyph: "⌘", run: a.showStudio},
		launchItem{kind: launchOmaCove, key: "omacove-new", title: T("Neues Panel …"), glyph: "+", run: func() { a.openCreate("") }},
		launchItem{kind: launchOmaCove, key: "omacove-settings", title: T("Einstellungen"), glyph: "⚙", run: func() {
			a.setTab(TabSettings)
			a.showStudio()
		}},
	)
	for _, app := range a.macApps() {
		app := app
		all = append(all, launchItem{
			kind: launchApp, key: app.ID, title: app.Title, appPath: app.Subtitle, glyph: "◻",
			run: func() {
				a.hideLauncher()
				_ = app.Run()
			},
		})
	}

	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return all
	}

	type scored struct {
		item  launchItem
		score int
	}
	var hits []scored
	for _, it := range all {
		if s := matchScore(strings.ToLower(it.title), q); s >= 0 {
			hits = append(hits, scored{it, s})
		}
	}
	// Better matches first; apps before the rest at the same quality, as they are what is typed most.
	rank := map[launchKind]int{launchApp: 0, launchPanel: 1, launchWindow: 2, launchOmaCove: 3}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score < hits[j].score
		}
		return rank[hits[i].item.kind] < rank[hits[j].item.kind]
	})
	items := make([]launchItem, 0, len(hits)+1)
	for _, h := range hits {
		items = append(items, h.item)
	}
	// As in Omalauncher: what names an app opens it, a sentence goes to the agent.
	ask := a.agentItem(strings.TrimSpace(query))
	if looksLikeSentence(q) || len(hits) == 0 || len(a.launchImages) > 0 {
		return append([]launchItem{ask}, items...)
	}
	return append(items, ask)
}

// agentItem sends prompt (and the pasted images) to the bar's agent.
func (a *App) agentItem(prompt string) launchItem {
	ag := a.currentAgent()
	it := launchItem{kind: launchAI, key: "ai-ask", glyph: "✨", run: func() {
		images := a.launchImages
		a.launchImages = nil
		a.askAgent(prompt, images)
	}}
	if ag.agent == nil {
		it.title = T("Neues Panel mit KI: „") + prompt + T("“")
		it.subtitle = T("Öffnet den Dialog im Hauptfenster")
	} else {
		it.title = fmt.Sprintf(T("%s fragen: „%s“"), ag.Name, prompt)
		it.subtitle = T("Arbeitet im Hintergrund im Panel-Ordner – ohne Terminal")
	}
	if n := len(a.launchImages); n > 0 {
		it.subtitle += fmt.Sprintf(T(" · mit %d Bild(ern)"), n)
	}
	return it
}

// looksLikeSentence tells a sentence for the agent from a name typed to open something.
func looksLikeSentence(q string) bool {
	return len(strings.Fields(q)) >= 3 || strings.ContainsAny(q, "?!")
}

// matchScore rates how title matches q: 0 starts with it, 1 a word starts with
// it, 2 contains it, 3 has its letters in order (from three letters on, as
// shorter queries would match almost everything); -1 no match.
func matchScore(title, q string) int {
	switch {
	case strings.HasPrefix(title, q):
		return 0
	case strings.Contains(title, " "+q) || strings.Contains(title, "-"+q):
		return 1
	case strings.Contains(title, q):
		return 2
	case len(q) < 3:
		return -1
	}
	i := 0
	for _, r := range title {
		if i < len(q) && strings.HasPrefix(q[i:], string(r)) {
			i += len(string(r))
		}
	}
	if i == len(q) {
		return 3
	}
	return -1
}

// launchRow is what a row of the launcher's list shows: the rows of the keys
// whose look stays are kept as the items are made anew.
type launchRow struct {
	key, title, subtitle, glyph, appPath string
	kind                                 launchKind
	header                               string // the section's title above the row (grouped)
	showKind                             bool
	panelID                              string // panel rows: their status and menu bar switch
	status, statusText                   string
	enabled                              bool
}

// launchRowOf is how it shows: under header (if any), with its kind when showKind.
func (a *App) launchRowOf(it launchItem, header string, showKind bool) launchRow {
	r := launchRow{
		key: it.key, title: it.title, subtitle: it.subtitle, glyph: it.glyph, appPath: it.appPath,
		kind: it.kind, header: header, showKind: showKind,
	}
	if p := it.panel; p != nil {
		r.panelID = p.ID
		r.status, r.statusText = a.panelStatusLine(p)
		r.enabled = p.Enabled
	}
	return r
}

// Rows chosen with the keys, and those under the pointer.
var (
	launchRowChosen  = style.Of(style.Background(style.Palette.Accent.Alpha(0.16)))
	launchRowHovered = style.Hover(style.Background(style.Palette.SurfaceHover))
)

// RenderWalPanelView renders the launcher window.
func (a *App) RenderWalPanelView() {
	a.iconCache.follow()
	// What the query finds, made anew as it or the app's state changes.
	items := ui.NewMemoFunc(func() []launchItem {
		a.rev.Get()
		return a.launcherItems(a.launcherQuery.Get())
	}, func(x, y []launchItem) bool { return false })
	runs := map[string]func(){} // the rows' actions, by key, of the items shown
	rows := func() []launchRow {
		its := items.Get()
		grouped := strings.TrimSpace(a.launcherQuery.Peek()) == ""
		if a.launchSel >= len(its) {
			a.launchSel = len(its) - 1
		}
		if a.launchSel < 0 {
			a.launchSel = 0
		}
		out := make([]launchRow, len(its))
		clear(runs)
		for i, it := range its {
			header := ""
			if grouped && (i == 0 || its[i-1].kind != it.kind) {
				header = T(launchSectionTitles[it.kind])
			}
			out[i] = a.launchRowOf(it, header, !grouped)
			runs[it.key] = it.run
		}
		return out
	}
	var list *ui.ListElement[launchRow, string]
	scrollTop := func() {
		if list != nil {
			list.ScrollTo(0, style.Start)
		}
	}
	a.launchReset = scrollTop

	dragOver := ui.NewSignal(false)
	ui.Column().
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12, 12, 8, 12), style.Gap(8),
			style.When(dragOver, style.BorderWidth(2), style.BorderColor(style.Palette.Accent), style.Radius(12))).
		OnFileDrop(func(files []string) {
			a.addImages(&a.launchImages, files)
			a.touch()
		}).
		OnFileDragOver(func(over bool) { dragOver.Set(over) }).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).DragWindow().Children(func() {
				ui.SearchField(a.launcherQuery).
					Placeholder(T("Programme, Panels, Fenster – oder ein Satz an die KI")).
					OnPaste(func(text string) bool {
						if text == "" && a.pasteImage(&a.launchImages) {
							a.touch()
							return true
						}
						return false
					}).
					OnChange(func() {
						a.launchSel = 0
						scrollTop()
						a.touch()
					}).
					OnSubmit(func() {
						its := a.launcherItems(a.launcherQuery.Peek())
						if a.launchSel < len(its) {
							its[a.launchSel].run()
						}
						a.touch()
					}).
					Key("wal-q").AutoFocus().
					Style(style.FontSize(15), style.Grow(1)).
					OnKey(func(k ui.KeyEvent) bool {
						if k.Mods != 0 {
							return false
						}
						switch k.Key {
						case ui.KeyTab:
							a.nextAgent()
						case ui.KeyDown:
							if a.launchSel < len(items.Peek())-1 {
								a.launchSel++
								list.ScrollTo(a.launchSel, 0)
							}
						case ui.KeyUp:
							if a.launchSel > 0 {
								a.launchSel--
								list.ScrollTo(a.launchSel, 0)
							}
						default:
							return false
						}
						a.touch()
						return true
					})
				a.renderAgentPill("wal-agent")
			})
			ui.Shortcut(0, ui.KeyEscape, a.hideLauncher)
			a.live(func() {
				if len(a.launchImages) > 0 {
					a.renderImageAttachments("wal-images", &a.launchImages)
				}
				if a.busy {
					ui.Row().Style(style.Width(style.Fill), style.Padding(0, 6), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Spinner().Style(style.Width(12), style.Height(12))
						ui.Text(a.busyLabel).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
					})
				}
			})

			list = ui.List(rows, func(r launchRow) string { return r.key }, func(it launchRow, r ui.ListRow) {
				a.renderLaunchRow(it, func() bool {
					a.rev.Get()
					return r.Index() == a.launchSel
				}, func() {
					if run := runs[it.key]; run != nil {
						run()
					}
					a.touch()
				})
			})
			list.Key("wal-list").Style(style.Grow(1), style.Width(style.Fill))

			// What the keys do, for the row chosen
			ui.Row().Style(style.Width(style.Fill), style.Padding(4, 6, 0, 6), style.Gap(14), style.Align(style.Center)).Children(func() {
				a.live(func() {
					pin := T("📌 Als Leiste auf den Desktop")
					if a.Config.LauncherWidget {
						pin = T("Leiste vom Desktop nehmen")
					}
					textButton("wal-pin", pin, a.do(func() {
						a.setLauncherWidget(!a.Config.LauncherWidget)
					}))
					action := T("öffnen")
					if its := items.Peek(); a.launchSel < len(its) {
						switch its[a.launchSel].kind {
						case launchPanel:
							action = T("Menüleiste an/aus")
						case launchWindow:
							action = T("anordnen")
						case launchApp:
							action = T("starten")
						case launchAI:
							action = T("senden")
						}
					}
					ui.Spacer()
					for _, hint := range []string{T("⇥ Agent"), T("⌘V Bild"), T("↑↓ auswählen"), "↵ " + action, T("esc schließen")} {
						ui.Text(hint).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					}
				})
			})
		})
}

// renderLaunchRow is a row of the launcher's list, or of the dashboard's bar:
// highlighted while selected reports true, running onClick when clicked.
func (a *App) renderLaunchRow(it launchRow, selected func() bool, onClick func()) {
	if it.header != "" {
		ui.Text(it.header).Style(style.FontSize(10.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Padding(10, 10, 4, 10))
	}
	ui.Row().Key("launch-"+it.key).
		Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(8), style.Align(style.Center), style.Gap(10), style.Cursor(style.CursorPointer),
			style.Dynamic(func() style.Attr {
				if selected() {
					return launchRowChosen
				}
				return launchRowHovered
			})).
		OnClick(onClick).
		Children(func() {
			path := it.appPath
			ui.Show(func() bool { return a.appIconLoaded(path) }, func() {
				ui.Image(func() ui.ImageSource { return a.appIcon(path) }).Style(style.Width(24), style.Height(24))
			}, func() {
				ui.Row().Style(style.Width(24), style.Height(24), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
					ui.Text(it.glyph).Style(style.FontSize(16), style.TextColor(style.Palette.TextMuted))
				})
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(it.title).Style(style.FontSize(13.5), style.SingleLine(true))
				if it.panelID != "" {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						statusDot(it.status)
						ui.Text(it.statusText).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
				} else if it.subtitle != "" {
					ui.Text(it.subtitle).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				}
			})
			if it.showKind {
				ui.Text(T(launchKindLabels[it.kind])).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			}
			if id := it.panelID; id != "" {
				on := ui.NewSignal(it.enabled)
				ui.Switch(on, T("Menüleiste")).Key("launch-sw-" + id).OnChange(func() {
					p := a.findPanel(id)
					if p == nil {
						return
					}
					p.Enabled = on.Peek()
					msg := T("„") + p.Title + T("“ aus der Menüleiste genommen")
					if p.Enabled {
						msg = T("„") + p.Title + T("“ in der Menüleiste")
					}
					a.persistPanelToggle(p, msg)
					a.touch()
				})
			}
		})
}

// appIconCache holds the apps' icons, loaded from the system as their rows first show.
type appIconCache struct {
	mu      sync.Mutex
	icons   map[string]ui.ImageSource
	loading map[string]bool
	loaded  *ui.Signal[int] // counts the icons loaded, for the rows waiting for theirs
}

// follow makes the signal the rows follow the icons with (the launcher's view, main thread).
func (ic *appIconCache) follow() {
	if ic.loaded == nil {
		ic.loaded = ui.NewSignal(0)
	}
}

// appIconLoaded reports whether the icon of the app at path is there; a
// binding reading it follows the icons as they load.
func (a *App) appIconLoaded(path string) bool {
	if sig := a.iconCache.loaded; sig != nil {
		sig.Get()
	}
	return a.appIcon(path) != nil
}

// appIcon returns the icon of the app at path, nil until it has loaded (or
// outside the running app, as in tests).
func (a *App) appIcon(path string) ui.ImageSource {
	if path == "" || a.walWin == nil {
		return nil
	}
	ic := &a.iconCache
	ic.mu.Lock()
	defer ic.mu.Unlock()
	if src, ok := ic.icons[path]; ok {
		return src
	}
	if ic.loading == nil {
		ic.loading = map[string]bool{}
		ic.icons = map[string]ui.ImageSource{}
	}
	if !ic.loading[path] {
		ic.loading[path] = true
		go func() {
			var src ui.ImageSource
			if png, err := mygo.Shell.FileIcon(path, 64); err == nil {
				src, _ = ui.DecodeImage(png)
			}
			ic.mu.Lock()
			ic.icons[path] = src // nil when it failed: the glyph stays
			ic.mu.Unlock()
			if src != nil {
				mygo.RunOnMain(func() {
					if ic.loaded != nil {
						ic.loaded.Set(ic.loaded.Peek() + 1)
					}
				})
			}
		}()
	}
	return nil
}

// renderAgentPill shows where sentences go, and switches it.
func (a *App) renderAgentPill(key string) {
	ui.Button(func() string {
		a.rev.Get()
		return "✨ " + a.currentAgent().Name
	}).Key(key).Tooltip(T("Wohin Sätze gehen – ⇥ wechselt")).Menu(func(m *ui.Menu) {
		cur := a.currentAgent()
		for _, ch := range a.agentChoices() {
			label := ch.Name
			if ch.agent == nil {
				label += T(" – Panels im Dialog, mit Bildern")
			} else {
				label += T(" – im Hintergrund")
			}
			if ch.ID == cur.ID {
				label = "✓ " + label
			}
			id := ch.ID
			m.Item(label).OnClick(a.do(func() {
				a.setAgent(id)
			}))
		}
		m.Separator()
		m.Item(T("Einstellungen …")).OnClick(func() {
			a.setTab(TabSettings)
			a.showStudio()
		})
	})
}

func (a *App) hideLauncher() {
	if a.walWin != nil {
		a.walWin.Hide()
	}
}

func (a *App) showStudio() {
	a.hideLauncher()
	if a.studioWin != nil {
		a.studioWin.Show()
		a.studioWin.Focus()
	}
}
