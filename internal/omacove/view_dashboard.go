package omacove

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The dashboard is OmaCove's home screen, as Omalauncher's is: the panels as tiles in a
// grid, and the launcher's bar at the bottom. It is the main window's first view; full
// screen it is a Space of its own, a swipe away. Real macOS desktop widgets would need a
// WidgetKit extension in Swift; the floating widgets stay for single panels.

const dashColumns = 6 // a tile is 2 (small), 3 (medium) or 6 (wide) of them wide

// dashSize is how big a tile is.
type dashSize struct {
	ID, Label string
	Cols      int
	Height    float32
}

var dashSizes = []dashSize{
	{"small", "Klein", 2, 250},
	{"medium", "Mittel", 3, 330},
	{"tall", "Hoch", 3, 520},
	{"wide", "Breit", 6, 400},
}

// tileSize is the size of p's tile: the one chosen, else wide for the week board and
// medium for the rest.
func tileSize(p *PanelSpec) dashSize {
	id := p.DashboardSize
	if id == "" {
		id = "medium"
		switch p.BuiltinKind {
		case BuiltinJiraWeek:
			id = "wide"
		case BuiltinAgentUsage:
			id = "small"
			if antigravityInstalled() {
				id = "tall"
			}
		}
	}
	for _, s := range dashSizes {
		if s.ID == id {
			return s
		}
	}
	return dashSizes[1]
}

// dashDrag is a tile being dragged by its header, to put it elsewhere.
type dashDrag struct{ id string }

// dashboardPanels are the panels on the dashboard, in the order the user put them.
func (a *App) dashboardPanels() []*PanelSpec {
	var out []*PanelSpec
	seen := map[string]bool{}
	for _, id := range a.Config.DashboardOrder {
		if p := a.findPanel(id); p != nil && !seen[id] {
			seen[id] = true
			if !p.DashboardOff {
				out = append(out, p)
			}
		}
	}
	for _, p := range a.panels {
		if !seen[p.ID] && !p.DashboardOff {
			out = append(out, p)
		}
	}
	return out
}

// moveTile puts the tile of panel id where the tile of panel before is, and saves the order.
func (a *App) moveTile(id, before string) {
	if id == before {
		return
	}
	var order []string
	for _, p := range a.dashboardPanels() {
		if p.ID != id {
			order = append(order, p.ID)
		}
	}
	at := len(order)
	for i, other := range order {
		if other == before {
			at = i
		}
	}
	order = append(order[:at], append([]string{id}, order[at:]...)...)
	a.Config.DashboardOrder = order
	_ = SaveConfig(a.ConfigPath, a.Config)
}

// setTileSize gives p's tile another size.
func (a *App) setTileSize(p *PanelSpec, size string) {
	p.DashboardSize = size
	_ = SavePanel(a.Config.PanelsDir, p)
}

// dashboardShown reports whether the dashboard is on screen: its panels then refresh too.
func (a *App) dashboardShown() bool {
	return a.desktop && a.activeTab.Peek() == TabDashboard && a.studioWin != nil && !a.studioWin.IsDestroyed() && a.studioWin.IsVisible()
}

// setTab shows another view of the main window.
func (a *App) setTab(tab StudioTab) {
	if a.activeTab.Peek() == tab {
		return
	}
	a.activeTab.Set(tab)
	a.mobileDetailOpen.Set(false)
	switch tab {
	case TabSettings:
		a.AgyStatus = InspectAntigravityAuth(a.Config)
	case TabDashboard:
		if a.desktop {
			go a.refreshDuePanels(false) // tiles only on the dashboard have not refreshed meanwhile
		}
	}
	a.touch()
}

// toggleFullScreen puts the main window on a Space of its own, or back.
func (a *App) toggleFullScreen() {
	if a.studioWin == nil || a.studioWin.IsDestroyed() {
		return
	}
	a.studioWin.SetFullScreen(!a.studioWin.IsFullScreen())
}

// renderTabDashboard is the dashboard: the tiles, and the launcher's bar below them.
func (a *App) renderTabDashboard() {
	c := ui.Current()
	a.iconCache.follow()
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(14, 16, 6, 16), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text("Dashboard").Style(style.FontSize(18), style.FontWeight(style.Bold))
			ui.Text(func() string {
				a.rev.Get()
				n := len(a.dashboardPanels())
				if isNarrow(c) {
					return fmt.Sprintf("%d Widgets", n)
				}
				return fmt.Sprintf(T("%d Widgets · Kopf ziehen zum Sortieren, Rechtsklick für die Größe"), n)
			}).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			if !isMobile() {
				ui.Button(func() string {
					a.rev.Get()
					c.Size().Get() // the window changes its size as it enters or leaves full screen
					if a.studioWin != nil && !a.studioWin.IsDestroyed() && a.studioWin.IsFullScreen() {
						return "⛶ " + T("Vollbild beenden")
					}
					return "⛶ " + T("Vollbild")
				}).Key("dash-full").Tooltip(T("Das Dashboard als eigener Space – mit drei Fingern hin- und herwischen")).OnClick(a.do(a.toggleFullScreen))
			}
		})
		ui.ScrollView().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(6, 16, 16, 16), style.Gap(12)).Children(func() {
				// The tiles are laid out anew only as they change; what a tile shows
				// follows the app's state in it.
				ui.DynamicOn(func() string {
					a.rev.Get()
					return fmt.Sprintf("%t|%s", isNarrow(c), a.dashLayoutKey())
				}, func(string) { a.renderTiles(isNarrow(c)) })
			})
		})
		if !isMobile() {
			ui.Divider()
			a.renderDashboardBar()
		}
	})
}

// dashLayoutKey changes whenever the tiles are laid out otherwise: other panels,
// another order or size, another page of an HTML tile, another theme of the widgets.
func (a *App) dashLayoutKey() string {
	var b strings.Builder
	b.WriteString(a.Config.Theme)
	for _, p := range a.dashboardPanels() {
		fmt.Fprintf(&b, "|%s:%p:%s:%s:%s", p.ID, p, tileSize(p).ID, p.Type, p.BuiltinKind)
		if p.Type == PanelTypeHTML || p.Type == PanelTypeJSX {
			b.WriteString(":" + windowKey(p))
		}
	}
	return b.String()
}

// renderTiles lays the tiles out in rows (single column on narrow/mobile screens).
func (a *App) renderTiles(singleCol bool) {
	panels := a.dashboardPanels()
	if len(panels) == 0 {
		ui.Column().Style(style.Width(style.Fill), style.Padding(40), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Text(T("Noch keine Widgets auf dem Dashboard.")).Style(style.TextColor(style.Palette.TextMuted))
			ui.Button(T("Widgets verwalten")).Key("dash-manage").OnClick(func() {
				a.setTab(TabOverview)
			})
		})
		return
	}
	if singleCol {
		for _, p := range panels {
			h := tileSize(p).Height
			ui.Row().Style(style.Width(style.Fill), style.Height(h)).Children(func() {
				a.renderTile(p)
			})
		}
		return
	}
	for _, row := range packTiles(panels) {
		height := float32(0)
		cols := 0
		for _, p := range row {
			s := tileSize(p)
			height = max(height, s.Height)
			cols += s.Cols
		}
		ui.Row().Style(style.Width(style.Fill), style.Height(height), style.Gap(14)).Children(func() {
			for _, p := range row {
				a.renderTile(p)
			}
			if cols < dashColumns {
				ui.Row().Style(style.Grow(float32(dashColumns-cols)), style.Basis(0))
			}
		})
	}
}

// packTiles fills rows of dashColumns with the tiles in order; a gap a tile leaves at the
// end of a row takes the next tile that fits, so a wide tile doesn't leave a hole.
func packTiles(panels []*PanelSpec) [][]*PanelSpec {
	var rows [][]*PanelSpec
	placed := make([]bool, len(panels))
	for start := 0; start < len(panels); start++ {
		if placed[start] {
			continue
		}
		row := []*PanelSpec{panels[start]}
		placed[start] = true
		used := tileSize(panels[start]).Cols
		for i := start + 1; i < len(panels) && used < dashColumns; i++ {
			if cols := tileSize(panels[i]).Cols; !placed[i] && used+cols <= dashColumns {
				row = append(row, panels[i])
				placed[i] = true
				used += cols
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// renderTile is one panel on the dashboard, as its popover shows it. It is made
// anew as the tiles' layout changes (renderTabDashboard).
func (a *App) renderTile(p *PanelSpec) {
	s := tileSize(p)
	bg, border := style.Palette.Surface, style.Palette.Border
	if p.Type == PanelTypeJSX {
		pal := currentPalette(a.Config.Theme)
		bg, border = style.Hex(pal.BG), style.Hex(pal.Border)
	}
	dragOver := ui.NewSignal(false) // another tile is dragged over this one
	tile := ui.Column().Key("tile-"+p.ID).Style(style.Grow(float32(s.Cols)), style.Basis(0), style.MinWidth(0), style.Height(style.Fill), style.Radius(12),
		style.BorderWidth(1), style.BorderColor(border), style.Background(bg), style.Overflow(style.Clip),
		style.When(dragOver, style.BorderWidth(2), style.BorderColor(style.Palette.Accent)))
	tile.OnDrop(func(d dashDrag, _ ui.Point) {
		dragOver.Set(false)
		a.moveTile(d.id, p.ID)
		a.touch()
	})
	tile.OnDragOver(func(d dashDrag, over bool) {
		dragOver.Set(over && d.id != p.ID)
	})
	tile.ContextMenu(func(m *ui.Menu) {
		cur := tileSize(p)
		for _, size := range dashSizes {
			label := T(size.Label)
			if size.ID == cur.ID {
				label = "✓ " + label
			}
			m.Item(label).OnClick(a.do(func() {
				a.setTileSize(p, size.ID)
			}))
		}
		m.Separator()
		m.Item(T("Jetzt aktualisieren")).OnClick(a.do(func() {
			a.refreshPanelAsync(p, "")
		}))
		m.Item(T("Bearbeiten …")).OnClick(func() {
			a.selectPanel(p.ID)
			a.setTab(TabOverview)
		})
		m.Item(T("Vom Dashboard nehmen")).OnClick(a.do(func() {
			p.DashboardOff = true
			a.persistPanelToggle(p, fmt.Sprintf(T("„%s“ vom Dashboard genommen – zurück über den Schalter „Dashboard“"), p.Title))
		}))
	})
	tile.Children(func() {
		a.tileRender = true // the header drags the tile, not the window
		defer func() { a.tileRender = false }()
		if p.Type == PanelTypeHTML || p.Type == PanelTypeJSX {
			a.renderHTMLTile(p)
			return
		}
		a.renderNativePanelPopover(p, a.runtimes[p.ID], nil)
	})
}

// panelHeader makes a panel's header move what the panel is in: its window (popover,
// desktop widget), or on the dashboard its tile. The panels' live sections call it
// again as they are made anew, so it tells the dashboard by its window and view too.
func (a *App) panelHeader(row ui.Element, p *PanelSpec) ui.Element {
	if a.inDashboard() {
		return row.Drag(dashDrag{p.ID}).Style(style.Cursor(style.CursorGrab))
	}
	return row.DragWindow()
}

// inDashboard reports whether what is being made is in a dashboard tile.
func (a *App) inDashboard() bool {
	if a.tileRender {
		return true
	}
	return a.studioCtx != nil && ui.Current() == a.studioCtx && a.activeTab.Peek() == TabDashboard
}

// renderHTMLTile shows an HTML panel's page in its tile; outside the app (tests, the
// screenshots) its data, as natively drawn panels show it.
func (a *App) renderHTMLTile(p *PanelSpec) {
	wv := a.htmlTileView(p)
	if p.Type == PanelTypeJSX {
		// A widget's tile is the widget, in the theme's colors, under a slim header that drags it.
		pal := currentPalette(a.Config.Theme)
		header := ui.Row().Style(style.Width(style.Fill), style.Padding(8, 14, 4, 14), style.Align(style.Center), style.Gap(8), style.Background(style.Hex(pal.BG)))
		a.panelHeader(header, p).Children(func() {
			a.live(func() {
				ui.Text(p.Icon+" "+T(p.Title)).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.TextColor(style.Hex(pal.Muted)))
				if a.isHeld(p) || p.LastRunError != "" || p.Status == "crit" || p.Status == "warn" {
					status, _ := a.panelStatusLine(p)
					statusDot(status)
				}
			})
		})
		if wv == nil {
			a.renderWidgetFallback(p)
			return
		}
		ui.WebView(wv).Style(style.Grow(1))
		return
	}
	if wv == nil {
		a.renderNativePanelPopover(p, a.runtimes[p.ID], nil)
		return
	}
	header := ui.Row().Style(style.Width(style.Fill), style.Padding(10, 14, 6, 14), style.Align(style.Center), style.Gap(8))
	a.panelHeader(header, p).Children(func() {
		a.live(func() {
			status, text := a.panelStatusLine(p)
			ui.Text(p.Icon+" "+T(p.Title)).Style(style.FontSize(13), style.FontWeight(style.Bold), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			statusDot(status)
			ui.Text(text).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
	})
	ui.WebView(wv).Style(style.Grow(1))
}

// dashWeb is the web view an HTML panel's tile shows, for the HTML it was made for.
type dashWeb struct {
	view *mygo.WebView
	key  string
}

// htmlTileView returns the web view of an HTML panel's tile; nil outside the app.
func (a *App) htmlTileView(p *PanelSpec) *mygo.WebView {
	if !a.desktop || a.studioWin == nil || a.studioWin.IsDestroyed() {
		return nil
	}
	key := windowKey(p)
	if w, ok := a.dashWebs[p.ID]; ok {
		if w.key == key {
			return w.view
		}
		w.view.Destroy()
		delete(a.dashWebs, p.ID)
	}
	if p.Type == PanelTypeJSX {
		wv, err := a.studioWin.NewWebView(mygo.WebViewOptions{Transparent: true, URL: a.widgetURL(p.ID, "tile", shortKey(key))})
		if err != nil {
			logf("app", "%s: no web view for the dashboard: %v", p.ID, err)
			return nil
		}
		if a.dashWebs == nil {
			a.dashWebs = map[string]*dashWeb{}
		}
		a.dashWebs[p.ID] = &dashWeb{view: wv, key: key}
		return wv
	}
	wv, err := a.studioWin.NewWebView(mygo.WebViewOptions{Transparent: true})
	if err != nil {
		logf("app", "%s: no web view for the dashboard: %v", p.ID, err)
		return nil
	}
	doc := p.HTML
	if strings.TrimSpace(doc) == "" {
		doc = synthesizeHTMLForPanel(p)
	}
	id := p.ID
	wv.Page().LoadHTML(doc, "https://omacove.local/")
	wv.Page().OnDOMReady(func() {
		if rt := a.runtimes[id]; rt != nil {
			a.pushHTMLPanelUpdate(rt)
		}
	})
	if a.dashWebs == nil {
		a.dashWebs = map[string]*dashWeb{}
	}
	a.dashWebs[p.ID] = &dashWeb{view: wv, key: key}
	return wv
}

// dropDashWebs closes the web views of tiles that are gone.
func (a *App) dropDashWebs() {
	for id, w := range a.dashWebs {
		if p := a.findPanel(id); p == nil || p.DashboardOff || (p.Type != PanelTypeHTML && p.Type != PanelTypeJSX) {
			w.view.Destroy()
			delete(a.dashWebs, id)
		}
	}
}

// dashItems are the best matches of the dashboard's bar, while it holds a query.
func (a *App) dashItems() []launchItem {
	var items []launchItem
	if q := a.dashQuery.Peek(); strings.TrimSpace(q) != "" {
		items = a.launcherItems(q)
		if len(items) > 6 {
			items = items[:6]
		}
	}
	return items
}

// renderDashboardBar is the launcher's bar under the tiles: a name opens an app, a
// sentence goes to the agent; the best matches show above it while typing.
func (a *App) renderDashboardBar() {
	run := func(it launchItem) {
		a.dashQuery.Set("")
		a.dashSel = 0
		it.run()
		a.touch()
	}
	dragOver := ui.NewSignal(false)
	ui.Column().
		Style(style.Width(style.Fill), style.Padding(10, 20, 12, 20), style.Gap(6), style.Background(style.Palette.Surface),
			style.When(dragOver, style.BorderWidth(2), style.BorderColor(style.Palette.Accent))).
		OnFileDrop(func(files []string) {
			a.addImages(&a.launchImages, files)
			a.touch()
		}).
		OnFileDragOver(func(over bool) { dragOver.Set(over) }).
		Children(func() {
			liveOn(a, a.dashQuery.Get, func(string) {
				items := a.dashItems()
				if a.dashSel >= len(items) {
					a.dashSel = max(len(items)-1, 0)
				}
				for i, it := range items {
					selected := i == a.dashSel
					a.renderLaunchRow(a.launchRowOf(it, "", true), func() bool { return selected }, func() { run(it) })
				}
				if len(a.launchImages) > 0 {
					a.renderImageAttachments("dash-images", &a.launchImages)
				}
			})
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.SearchField(a.dashQuery).
					Placeholder(T("App öffnen oder die KI fragen …")).
					OnPaste(func(text string) bool {
						if text == "" && a.pasteImage(&a.launchImages) {
							a.touch()
							return true
						}
						return false
					}).
					OnChange(a.do(func() { a.dashSel = 0 })).
					OnSubmit(func() {
						if items := a.dashItems(); a.dashSel < len(items) {
							run(items[a.dashSel])
						}
					}).
					Key("dash-q").
					Style(style.FontSize(14), style.Grow(1)).
					OnKey(func(k ui.KeyEvent) bool {
						if k.Mods != 0 {
							return false
						}
						switch k.Key {
						case ui.KeyDown:
							if a.dashSel < len(a.dashItems())-1 {
								a.dashSel++
							}
						case ui.KeyUp:
							if a.dashSel > 0 {
								a.dashSel--
							}
						case ui.KeyTab:
							a.nextAgent()
						default:
							return false
						}
						a.touch()
						return true
					})
				a.renderAgentPill("dash-agent")
			})
		})
}
