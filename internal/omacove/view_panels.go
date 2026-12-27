package omacove

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	trayColWidth   = 50
	widgetColWidth = 50
	dashColWidth   = 44
	sideColWidth   = 44
)

// renderTabOverview is the main view: the panels on the left, one line each with
// its two switches, and the chosen panel's preview and actions on the right.
func (a *App) renderTabOverview() {
	c := ui.Current()
	renderListCol := func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Gap(14)).Children(func() {
			// pageHeader's look, with the counts following the panels.
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
					ui.Text("Widgets").Style(s.FontSize(19), s.FontWeight(s.Bold), s.SingleLine(true))
					ui.Text(func() string {
						a.rev.Get()
						if isMobile() {
							return fmt.Sprintf(T("%d auf dem Dashboard"), len(a.dashboardPanels()))
						}
						enabledCnt, floatingCnt := a.countEnabledPanels()
						return fmt.Sprintf(T("%d in der Seitenleiste · %d auf dem Desktop · %d in der Menüleiste · %d auf dem Dashboard"), len(a.sidebarPanels()), floatingCnt, enabledCnt, len(a.dashboardPanels()))
					}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
				ui.Button("⋯").Key("ov-more").Tooltip(T("Weitere Aktionen")).Menu(func(m *ui.Menu) {
					if goos == "darwin" {
						m.Item(T("Desktop-Widgets zeigen")).OnClick(func() {
							a.toggleDesktopPeek()
						})
						m.Item(T("Desktop-Widgets anordnen")).OnClick(func() {
							a.setDesktopMode(true, true)
						})
						m.Separator()
					}
					if !isMobile() {
						m.Item(T("Alle in der Menüleiste zeigen")).OnClick(a.do(func() {
							a.setAllPanelsEnabled(true)
						}))
						m.Item(T("Alle aus der Menüleiste nehmen")).OnClick(a.do(func() {
							a.setAllPanelsEnabled(false)
						}))
						m.Separator()
					}
					m.Item(T("Alle jetzt aktualisieren")).OnClick(func() {
						a.refreshAllNow()
					})
					if !isMobile() {
						m.Separator()
						m.Item(T("Widget-Ordner im Finder zeigen")).OnClick(func() {
							openPath(a.Config.PanelsDir, false)
						})
					}
					m.Separator()
					m.Item(T("Eigene Widgets teilen …")).OnClick(a.do(func() {
						a.openExport(a.panels)
					}))
					m.Item(T("Widgets importieren …")).OnClick(func() {
						a.pickImportFile()
					})
					m.Item(T("Aus Zwischenablage importieren")).OnClick(a.do(func() {
						a.importFromClipboard()
					}))
				})
			})
			a.renderPanelList("ov", true)
		})
	}
	type ovLayout struct{ narrow, detail bool }
	ui.DynamicOn(func() ovLayout {
		n := isNarrow(c)
		return ovLayout{narrow: n, detail: n && a.mobileDetailOpen.Get()}
	}, func(l ovLayout) {
		if !l.narrow {
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(20), s.Gap(20)).Children(func() {
				renderListCol()
				a.renderPanelDetail(false)
			})
			return
		}
		if !l.detail {
			ui.Row().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(12)).Children(renderListCol)
			return
		}
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				ui.Button(T("← Zurück")).Key("ov-back").OnClick(func() {
					a.mobileDetailOpen.Set(false)
				})
			})
			a.renderPanelDetail(true)
		})
	})
	// ⌘⌫ deletes the chosen panel (a focused text field keeps the keys for itself).
	ui.Shortcut(ui.Cmd, ui.KeyBackspace, func() {
		a.askDeletePanel(a.findPanel(a.selectedPanelID.Peek()))
	})
	a.renderDeleteConfirm()
	a.renderRenameDialog()
	a.renderEditCommandDialog()
	a.renderExportDialog()
	a.renderImportDialog()
}

func (a *App) filteredPanels() []*PanelSpec {
	q := strings.ToLower(strings.TrimSpace(a.panelFilter.Peek()))
	if q == "" {
		return a.panels
	}
	var out []*PanelSpec
	for _, p := range a.panels {
		if strings.Contains(strings.ToLower(p.Title), q) ||
			strings.Contains(strings.ToLower(T(p.Title)), q) ||
			strings.Contains(strings.ToLower(p.Subtitle), q) ||
			strings.Contains(strings.ToLower(p.BadgeText), q) ||
			strings.Contains(strings.ToLower(p.ID), q) {
			out = append(out, p)
		}
	}
	return out
}

// renderPanelList shows every panel in one line with compact toggles for menu bar,
// widget and dashboard. selectable rows choose the panel for the detail column.
// The rows are made anew only when the panels listed change; each follows its
// panel's state by itself.
func (a *App) renderPanelList(prefix string, selectable bool) {
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Gap(6)).Children(func() {
		if selectable {
			ui.Show(func() bool { a.rev.Get(); return len(a.panels) > 4 }, func() {
				ui.SearchField(a.panelFilter).
					Placeholder(T("Widgets filtern …")).Key(prefix + "-filter").
					Style(s.Width(s.Fill))
			})
		}
		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 12), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Grow(1))
			if !isMobile() {
				fixedCell(sideColWidth, func() {
					ui.Text(T("Seite")).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted)).Tooltip(T("Seitenleiste am rechten Bildschirmrand"))
				})
				fixedCell(widgetColWidth, func() {
					ui.Text("Desktop").Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				})
				fixedCell(trayColWidth, func() {
					ui.Text(T("Menü")).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted)).Tooltip(T("Menüleiste"))
				})
			}
			fixedCell(dashColWidth, func() {
				ui.Text("Dash").Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted)).Tooltip("Dashboard")
			})
		})
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				// Which panels show, in their order (the same panel read anew from
				// its file is another one).
				listed := func() string {
					a.rev.Get()
					filter := strings.TrimSpace(a.panelFilter.Get())
					var b strings.Builder
					b.WriteString(strconv.FormatBool(filter != ""))
					for _, p := range a.filteredPanels() {
						fmt.Fprintf(&b, "|%s@%p", p.ID, p)
					}
					return b.String()
				}
				ui.DynamicOn(listed, func(string) {
					panels := a.filteredPanels()
					if len(panels) == 0 && strings.TrimSpace(a.panelFilter.Peek()) != "" {
						ui.Column().Style(s.Width(s.Fill), s.Padding(24), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text(T("Kein Widget passt zum Filter.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
							ui.Button(T("Filter zurücksetzen")).Key(prefix + "-filter-reset").OnClick(func() {
								a.panelFilter.Set("")
							})
						})
						return
					}
					for _, p := range panels {
						a.renderPanelRow(prefix, p, selectable)
					}
				})
			})
		})
	})
}

// compactTogglePill is a small switch of a list line: its glyph while on (or
// hovered), a dot while off. active follows the state it shows.
func compactTogglePill(key string, active func() bool, glyph, tooltip string, onClick func()) ui.Element {
	hovered := ui.NewSignal(false)
	return ui.ButtonBase().Key(key).
		Style(s.Width(34), s.Height(22), s.Radius(6), s.Cursor(s.CursorPointer), s.Justify(s.Center), s.Align(s.Center), s.BorderWidth(1),
			s.Background(func() s.Color {
				switch {
				case active():
					return s.Palette.Accent.Alpha(0.18)
				case hovered.Get():
					return s.Palette.SurfaceHover
				}
				return s.Palette.Background
			}),
			s.BorderColor(func() s.Color {
				if active() {
					return s.Palette.Accent.Alpha(0.5)
				}
				return s.Palette.Border
			})).
		Tooltip(tooltip).
		OnHover(func(in bool) { hovered.Set(in) }).
		OnClick(onClick).
		Children(func() {
			ui.Text(func() string {
				if active() || hovered.Get() {
					return glyph
				}
				return "·"
			}).Style(s.FontSize(11), s.FontWeight(s.Bold), s.TextColor(func() s.Color {
				if active() {
					return s.Palette.Accent
				}
				return s.Palette.TextMuted.Alpha(0.6)
			}))
		})
}

func (a *App) renderPanelRow(prefix string, p *PanelSpec, selectable bool) {
	// on reads one of p's fields, following the app's state.
	on := func(field func() bool) func() bool {
		return func() bool { a.rev.Get(); return field() }
	}
	hovered := ui.NewSignal(false)
	row := ui.Row().Key(prefix+"-row-"+p.ID).Style(s.Width(s.Fill), s.Padding(8, 12), s.Radius(8), s.Align(s.Center), s.Gap(6),
		s.Background(func() s.Color {
			switch {
			case selectable && a.selectedPanelID.Get() == p.ID:
				return s.Palette.Accent.Alpha(0.14)
			case hovered.Get():
				return s.Palette.SurfaceHover
			}
			return s.Transparent
		})).
		OnHover(func(in bool) { hovered.Set(in) })
	if selectable {
		row.Style(s.Cursor(s.CursorPointer)).OnClick(func() {
			a.selectPanel(p.ID)
			a.mobileDetailOpen.Set(true)
		})
		row.ContextMenu(func(m *ui.Menu) { a.panelMenuItems(m, p) })
	}
	row.Children(func() {
		ui.Text(func() string { a.rev.Get(); return p.Icon }).Style(s.FontSize(17), s.Width(26))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			// delivered panels keep their German default name on disk
			ui.Text(func() string { a.rev.Get(); return T(p.Title) }).Style(s.FontSize(13), s.FontWeight(s.Bold), s.SingleLine(true),
				s.TextColor(func() s.Color {
					a.rev.Get()
					if !p.Enabled && !p.PinnedFloating {
						return s.Palette.TextMuted
					}
					return s.Palette.Text
				}))
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.DynamicOn(func() string {
					a.rev.Get()
					status, _ := a.panelStatusLine(p)
					return status
				}, statusDot)
				ui.Text(func() string {
					a.rev.Get()
					_, text := a.panelStatusLine(p)
					return text
				}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				ui.Show(on(func() bool { return p.NotifyOnStatusChange }), func() {
					ui.Text("🔔").Style(s.FontSize(10)).Tooltip(T("Benachrichtigung bei Statuswechsel aktiv"))
				})
			})
		})
		if !isMobile() {
			fixedCell(sideColWidth, func() {
				compactTogglePill(prefix+"-sw-side-"+p.ID, on(func() bool { return inSidebar(p) }), "▐", T("In der Seitenleiste anzeigen"), a.do(func() {
					next := !inSidebar(p)
					p.Sidebar = &next
					msg := fmt.Sprintf(T("„%s“ aus der Seitenleiste genommen"), p.Title)
					if next {
						msg = fmt.Sprintf(T("„%s“ in der Seitenleiste"), p.Title)
					}
					a.persistPanelToggle(p, msg)
				}))
			})
			fixedCell(widgetColWidth, func() {
				compactTogglePill(prefix+"-sw-float-"+p.ID, on(func() bool { return p.PinnedFloating }), "❐", T("Auf dem Desktop anzeigen"), a.do(func() {
					p.PinnedFloating = !p.PinnedFloating
					msg := fmt.Sprintf(T("„%s“ vom Desktop genommen"), p.Title)
					if p.PinnedFloating {
						msg = fmt.Sprintf(T("„%s“ auf dem Desktop"), p.Title)
					}
					a.persistPanelToggle(p, msg)
				}))
			})
			fixedCell(trayColWidth, func() {
				compactTogglePill(prefix+"-sw-tray-"+p.ID, on(func() bool { return p.Enabled }), "⌃", T("In der Menüleiste anzeigen"), a.do(func() {
					p.Enabled = !p.Enabled
					msg := T("„") + p.Title + T("“ aus der Menüleiste genommen")
					if p.Enabled {
						msg = T("„") + p.Title + T("“ in der Menüleiste")
					}
					a.persistPanelToggle(p, msg)
				}))
			})
		}
		fixedCell(dashColWidth, func() {
			compactTogglePill(prefix+"-sw-dash-"+p.ID, on(func() bool { return !p.DashboardOff }), "▦", T("Auf dem Dashboard anzeigen"), a.do(func() {
				p.DashboardOff = !p.DashboardOff
				msg := fmt.Sprintf(T("„%s“ vom Dashboard genommen"), p.Title)
				if !p.DashboardOff {
					msg = fmt.Sprintf(T("„%s“ auf dem Dashboard"), p.Title)
				}
				a.persistPanelToggle(p, msg)
			}))
		})
	})
}

func (a *App) dropPreviewWeb() {
	if a.previewWeb != nil {
		if a.previewWeb.view != nil {
			a.previewWeb.view.Destroy()
		}
		a.previewWeb = nil
		a.previewWebID = ""
	}
}

func (a *App) htmlPreviewView(p *PanelSpec) *mygo.WebView {
	if !a.desktop || a.studioWin == nil || a.studioWin.IsDestroyed() || p == nil {
		return nil
	}
	key := windowKey(p)
	if a.previewWeb != nil && a.previewWebID == p.ID && a.previewWeb.key == key {
		return a.previewWeb.view
	}
	a.dropPreviewWeb()
	if p.Type == PanelTypeJSX {
		wv, err := a.studioWin.NewWebView(mygo.WebViewOptions{Transparent: true, URL: a.widgetURL(p.ID, "preview", shortKey(key))})
		if err != nil {
			logf("app", "%s: no preview web view: %v", p.ID, err)
			return nil
		}
		a.previewWeb = &dashWeb{view: wv, key: key}
		a.previewWebID = p.ID
		return wv
	}
	wv, err := a.studioWin.NewWebView(mygo.WebViewOptions{Transparent: true})
	if err != nil {
		logf("app", "%s: no preview web view: %v", p.ID, err)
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
	a.previewWeb = &dashWeb{view: wv, key: key}
	a.previewWebID = p.ID
	return wv
}

// detailKey is what the detail column is made from: the chosen panel and its kind.
type detailKey struct {
	p   *PanelSpec
	typ PanelType
}

// renderPanelDetail is the right column: the live preview of the chosen panel and what can be done with it.
// It is made anew when another panel is chosen (or the chosen one changes its kind);
// its parts follow the panel's state by themselves.
func (a *App) renderPanelDetail(fullWidth bool) {
	chosen := func() detailKey {
		a.rev.Get()
		p := a.findPanel(a.selectedPanelID.Get())
		if p == nil {
			return detailKey{}
		}
		return detailKey{p, p.Type}
	}
	col := ui.Column().Style(s.Height(s.Fill), s.Gap(10))
	if fullWidth {
		col.Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0))
	} else {
		col.Style(s.Width(420))
	}
	col.Children(func() {
		ui.DynamicOn(chosen, func(k detailKey) {
			sel := k.p
			if sel == nil {
				a.dropPreviewWeb()
				ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Radius(10), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
					ui.Text(T("Wähle links ein Widget aus.")).Style(s.TextColor(s.Palette.TextMuted))
				})
				return
			}
			if sel.Type != PanelTypeHTML && sel.Type != PanelTypeJSX {
				a.dropPreviewWeb()
			}
			a.renderPanelDetailOf(sel)
		})
	})
}

// renderPanelDetailOf is the detail column of sel.
func (a *App) renderPanelDetailOf(sel *PanelSpec) {
	ui.ScrollView().Key("detail-scroll").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			a.live(func() {
				if a.isHeld(sel) {
					a.renderReviewBox(sel)
				}
			})

			// The preview shows the panel as it opens from the menu bar (or its HTML WebView).
			previewH := float32(300)
			if isMobile() {
				previewH = 210
			}
			ui.Column().Key("detail-preview").Style(s.Width(s.Fill), s.Height(previewH), s.Radius(10), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface), s.Overflow(s.Clip)).Children(func() {
				a.renderDetailPreview(sel)
			})

			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Text(func() string { a.rev.Get(); return panelMetaLine(sel) }).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(120), s.SingleLine(true))
				ui.Button("✎").Key("detail-rename").Tooltip(T("Name, Symbol und Menüleisten-Text ändern")).OnClick(func() {
					a.openRename(sel)
				})
				if sel.BuiltinKind == BuiltinJiraQuickAccess && !isMobile() {
					ui.Button(T("Board öffnen")).Key("detail-jira-board").OnClick(func() {
						a.OpenFullJiraBoardWindow(sel)
					})
				}
				if sel.Type == PanelTypeJSX && !isMobile() {
					ui.Button(T("Code öffnen")).Key("detail-code").Tooltip(T("Öffnet die .jsx-Datei im Editor – gespeichert wird sofort neu geladen")).OnClick(func() {
						a.openWidgetCode(sel)
					})
				}
				if !isMobile() {
					ui.Show(func() bool { a.rev.Get(); return sel.Enabled }, func() {
						ui.Button(T("Popover öffnen")).Key("detail-popover").Tooltip(T("Öffnet es wie aus der Menüleiste")).OnClick(a.do(func() {
							a.togglePanelFlyout(sel.ID)
						}))
					})
				}
				a.renderPanelMoreMenu(sel)
			})

			ui.Show(func() bool { a.rev.Get(); return sel.LastRunError != "" && !a.isHeld(sel) }, func() {
				ui.Text(func() string { a.rev.Get(); return T("Skript fehlgeschlagen: ") + sel.LastRunError }).Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger), s.Width(s.Fill))
			})

			a.renderPanelRefine(sel)
			a.live(func() { a.renderPanelRuns(sel) })
		})
	})

	if sel.Deletable() {
		ui.Row().Style(s.Width(s.Fill)).Children(func() {
			ui.Spacer()
			hovered := ui.NewSignal(false)
			delTip := T("Löscht es nach einer Rückfrage (⌘⌫)")
			if isMobile() {
				delTip = T("Löscht es nach einer Rückfrage")
			}
			ui.ButtonBase().Key("detail-delete-"+sel.ID).Style(s.Cursor(s.CursorPointer), s.Padding(2, 4)).
				OnHover(func(in bool) { hovered.Set(in) }).
				Tooltip(delTip).
				OnClick(func() { a.askDeletePanel(sel) }).
				Children(func() {
					ui.Text(T("Löschen …")).Style(s.FontSize(11.5), s.TextColor(func() s.Color {
						if hovered.Get() {
							return s.Palette.Danger
						}
						return s.Palette.Danger.Alpha(0.8)
					}))
				})
		})
	}
}

// previewKey is what the preview of a panel shows: its document (or code) and,
// for HTML panels, whether the page or its data.
type previewKey struct {
	window string
	mode   int
}

// renderDetailPreview fills the preview box of the detail column with sel: its web
// view, made anew when its document changes, or its native view.
func (a *App) renderDetailPreview(sel *PanelSpec) {
	if sel.Type == PanelTypeJSX {
		ui.DynamicOn(func() string { a.rev.Get(); return windowKey(sel) }, func(string) {
			if wv := a.htmlPreviewView(sel); wv != nil {
				ui.WebView(wv).Style(s.Grow(1))
				return
			}
			a.renderWidgetFallback(sel)
		})
		return
	}
	if sel.Type == PanelTypeHTML && a.desktop {
		ui.Row().Style(s.Width(s.Fill), s.Padding(6, 10), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(func() string { a.rev.Get(); return sel.Icon + " " + T(sel.Title) }).Style(s.FontSize(12), s.FontWeight(s.Bold), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Segmented(a.detailPreviewMode, "HTML", T("Daten")).Key("detail-html-mode")
		})
		ui.Divider()
		shown := func() previewKey {
			a.rev.Get()
			return previewKey{windowKey(sel), a.detailPreviewMode.Get()}
		}
		ui.DynamicOn(shown, func(k previewKey) {
			if k.mode == 0 {
				if wv := a.htmlPreviewView(sel); wv != nil {
					ui.WebView(wv).Style(s.Grow(1))
					return
				}
			}
			a.renderNativePanelPopover(sel, nil, nil)
		})
		return
	}
	a.renderNativePanelPopover(sel, nil, nil)
}

// renderPanelRefine changes the chosen panel with one sentence to the AI.
func (a *App) renderPanelRefine(sel *PanelSpec) {
	if sel.Configurable() {
		ui.Column().Key("module-cfg").Style(s.Width(s.Fill), s.Padding(12, 14), s.Radius(10), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(T("Konfiguration")).Style(s.FontSize(13), s.FontWeight(s.Bold), s.Grow(1))
				ui.Button(T("Duplizieren")).Key("module-dup").Tooltip(T("Noch einmal, mit eigenen Einstellungen")).OnClick(a.do(func() {
					a.duplicatePanel(sel)
				}))
			})
			a.renderModuleConfig(sel)
		})
		return
	}
	if sel.IsBuiltin {
		ui.Text(T("System-Modul: wird mit OmaCove geliefert und lässt sich nicht per KI ändern.")).
			Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
		return
	}
	submit := a.do(func() {
		if a.busy || strings.TrimSpace(a.prompt2Text.Peek()) == "" {
			return
		}
		a.triggerPrompt2Refine(sel.ID, a.prompt2Text.Peek())
	})
	dragOver := ui.NewSignal(false)
	ui.Column().Key("refine").
		Style(s.Width(s.Fill), s.Padding(12, 14), s.Radius(10), s.Background(s.Palette.Surface), s.Gap(8),
			s.Dynamic(func() s.Attr {
				if dragOver.Get() {
					return s.Of(s.BorderWidth(2), s.BorderColor(s.Palette.Accent))
				}
				return s.Of(s.BorderWidth(1), s.BorderColor(s.Palette.Border))
			})).
		OnFileDrop(func(files []string) { a.addImages(&a.refineImages, files) }).
		OnFileDragOver(func(over bool) { dragOver.Set(over) }).
		Children(func() {
			ui.Text(T("Mit KI anpassen")).Style(s.FontSize(13), s.FontWeight(s.Bold))
			ui.TextArea(a.prompt2Text).
				Placeholder(T("z. B. „Zeig zusätzlich die Temperatur, rot ab 80 °C“")).
				OnPaste(func(text string) bool { return text == "" && a.pasteImage(&a.refineImages) }).
				OnSubmit(submit).
				Key("refine-prompt-"+sel.ID).
				Style(s.Height(56), s.Width(s.Fill))
			a.renderImageAttachments("refine-images", &a.refineImages)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				liveOn(a, a.showHistory.Get, func(show bool) {
					if n := len(sel.PromptHistory); n > 0 {
						label := fmt.Sprintf(T("Verlauf (%d)"), n)
						if show {
							label = T("Verlauf ausblenden")
						}
						textButton("refine-history", label, func() { a.showHistory.Set(!show) })
					}
				})
				ui.Spacer()
				ui.PrimaryButton(T("Anpassen")).Key("refine-submit").Tooltip("⌘↵").
					Disabled(func() bool { a.rev.Get(); return a.busy || strings.TrimSpace(a.prompt2Text.Get()) == "" }).
					OnClick(submit)
			})
			liveOn(a, a.showHistory.Get, func(show bool) {
				if !show {
					return
				}
				for i, ph := range sel.PromptHistory {
					ui.Row().Key(fmt.Sprintf("refine-step-%d", i)).Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text(fmt.Sprintf("%d.", ph.Step)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Width(18))
						ui.Text(ph.Prompt).Style(s.FontSize(11), s.Grow(1), s.MinWidth(0))
						ui.Text(ph.Timestamp).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
						if ph.Snapshot != nil && i < len(sel.PromptHistory)-1 {
							textButton(fmt.Sprintf("refine-undo-%d", i), T("Wiederherstellen"), a.do(func() {
								a.restorePromptSnapshot(sel, ph)
							}))
						}
					})
				}
			})
		})
}

// renderPanelMoreMenu is the ⋯ menu of a panel; a right-click on its row opens the same items.
func (a *App) renderPanelMoreMenu(p *PanelSpec) {
	ui.Button("⋯").Key("detail-more-" + p.ID).Tooltip(T("Weitere Aktionen")).Menu(func(m *ui.Menu) {
		a.panelMenuItems(m, p)
	})
}

// panelMenuItems are a panel's actions in its ⋯ and right-click menus, deleting last.
// The menus make them as they open, from the panel's state then.
func (a *App) panelMenuItems(m *ui.Menu, p *PanelSpec) {
	m.Item(T("Jetzt aktualisieren")).OnClick(a.do(func() {
		a.refreshPanelAsync(p, T("„")+p.Title+T("“ aktualisiert"))
	}))
	m.Item(T("Umbenennen …")).OnClick(func() {
		a.openRename(p)
	})
	if p.Type == PanelTypeJSX && !isMobile() {
		m.Item(T("Code öffnen")).OnClick(func() {
			a.openWidgetCode(p)
		})
		m.Item(T("Im Finder zeigen")).OnClick(func() {
			openPath(filepath.Join(a.Config.PanelsDir, p.ID+WidgetExt), true)
		})
	} else if p.Type != PanelTypeJSX && !p.IsBuiltin && !isMobile() {
		m.Item(T("Befehl & Intervall …")).OnClick(func() {
			a.openEditCommand(p)
		})
	}
	notifyLabel := T("Bei Statuswechsel benachrichtigen")
	if p.NotifyOnStatusChange {
		notifyLabel = "✓ " + notifyLabel
	}
	m.Item(notifyLabel).OnClick(a.do(func() {
		p.NotifyOnStatusChange = !p.NotifyOnStatusChange
		msg := fmt.Sprintf(T("Benachrichtigungen für „%s“ deaktiviert"), p.Title)
		if p.NotifyOnStatusChange {
			msg = fmt.Sprintf(T("Benachrichtigungen für „%s“ aktiviert"), p.Title)
		}
		_ = SavePanel(a.Config.PanelsDir, p)
		a.toast(msg)
	}))
	if !p.IsBuiltin {
		m.Item(T("Teilen …")).OnClick(a.do(func() {
			a.openExport([]*PanelSpec{p})
		}))
	}
	if p.Configurable() {
		m.Item(T("Duplizieren")).OnClick(a.do(func() {
			a.duplicatePanel(p)
		}))
	}
	if p.IsBuiltin {
		if p.Deletable() {
			m.Separator()
			m.Item(T("Löschen …")).Shortcut(ui.Cmd, ui.KeyBackspace).OnClick(func() {
				a.askDeletePanel(p)
			})
		}
		return
	}
	if p.Type != PanelTypeJSX {
		label := T("Als HTML-Ansicht darstellen")
		if p.Type == PanelTypeHTML {
			label = T("Als native Ansicht darstellen")
		}
		m.Item(label).OnClick(a.do(func() {
			a.togglePanelType(p)
		}))
	}
	m.Separator()
	m.Item(T("Löschen …")).Shortcut(ui.Cmd, ui.KeyBackspace).OnClick(func() {
		a.askDeletePanel(p)
	})
}

// askDeletePanel asks before deleting p; the delivered system modules cannot be deleted.
func (a *App) askDeletePanel(p *PanelSpec) {
	if p == nil || !p.Deletable() {
		return
	}
	a.confirmDeleteID = p.ID
	a.confirmDelete.Set(true)
}

func (a *App) renderDeleteConfirm() {
	title := func() string {
		a.rev.Get()
		if p := a.findPanel(a.confirmDeleteID); p != nil {
			return fmt.Sprintf(T("„%s“ löschen?"), p.Title)
		}
		return T("Löschen?")
	}
	ui.AlertDialog(a.confirmDelete, title, T("Das Widget und seine Datei werden entfernt."),
		ui.AlertButton{Label: T("Abbrechen")},
		ui.AlertButton{Label: T("Löschen"), OnClick: a.do(func() { a.deletePanel(a.confirmDeleteID) })})
}

func (a *App) togglePanelType(p *PanelSpec) {
	if p.Type == PanelTypeNative {
		p.Type = PanelTypeHTML
		if strings.TrimSpace(p.HTML) == "" {
			p.HTML = synthesizeHTMLForPanel(p)
		}
	} else {
		p.Type = PanelTypeNative
	}
	kind := T("nativ")
	if p.Type == PanelTypeHTML {
		kind = T("als HTML")
	}
	a.persistPanelToggle(p, T("„")+p.Title+T("“ wird jetzt ")+kind+T(" dargestellt"))
}

func (a *App) deletePanel(id string) {
	p := a.findPanel(id)
	if p == nil || !p.Deletable() {
		return
	}
	_ = DeletePanel(a.Config.PanelsDir, id)
	a.removePanel(id)
	a.approved.forget(id)
	logf("app", "%s deleted", id)
	a.toast(T("„") + p.Title + T("“ gelöscht"))
}

// refreshAllNow refreshes every enabled panel at once, whatever their intervals.
func (a *App) refreshAllNow() {
	go func() {
		a.refreshDuePanels(true)
		a.updateUI(func() {
			a.toast(T("Alle Panels aktualisiert"))
		})
	}()
}

// openRename opens the dialog for p's name, symbol and menu bar text.
func (a *App) openRename(p *PanelSpec) {
	if p == nil {
		return
	}
	a.renameID = p.ID
	a.renameTitle.Set(p.Title)
	a.renameIcon.Set(p.Icon)
	a.renameMenu.Set(p.MenuBarText)
	a.showRename.Set(true)
}

// renderRenameDialog edits what the user calls a panel: its name in OmaCove,
// its symbol and the text in the menu bar, with a live preview of the latter.
func (a *App) renderRenameDialog() {
	ui.Dialog(a.showRename, func(panel ui.Element) {
		panel.Key("rename")
		dialogWidth(panel, 560)
		p := a.findPanel(a.renameID) // the dialog's content is made as it opens
		if p == nil {
			return
		}
		save := a.do(func() { a.applyRename(p) })
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(520), s.Gap(14)).Children(func() {
			ui.Text(T("Panel umbenennen")).Style(s.FontSize(18), s.FontWeight(s.Bold))
			ui.Form(func() {
				ui.Field("Name", func() {
					ui.TextInput(a.renameTitle).OnSubmit(save).Key("rename-title").AutoFocus().Style(s.Width(s.Fill))
				})
				ui.Field(T("Symbol"), func() {
					ui.TextInput(a.renameIcon).Placeholder(T("Emoji, z. B. 🛡️")).Key("rename-icon").Style(s.Width(120))
				})
				ui.Field(T("Menüleiste"), func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						ui.TextInput(a.renameMenu).
							Placeholder(T("automatisch: „") + strings.TrimSpace(p.BadgeText) + T("“")).
							OnSubmit(save).Key("rename-menu").
							Style(s.Width(s.Fill))
						ui.Text(T("Leer: Text des Skripts. ")+MenuBarStatusToken+T(" fügt ihn ein – z. B. „Kunde A ")+MenuBarStatusToken+T("“")).
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
				ui.Field(T("Vorschau"), func() {
					ui.Text(func() string {
						preview := *p
						preview.Icon, preview.MenuBarText = strings.TrimSpace(a.renameIcon.Get()), a.renameMenu.Get()
						return preview.TrayLabel()
					}).Style(s.FontSize(12.5), s.Padding(3, 10), s.Radius(6), s.Background(s.Palette.Background), s.SingleLine(true))
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Spacer()
				ui.Button(T("Abbrechen")).Key("rename-cancel").OnClick(func() {
					a.showRename.Set(false)
				})
				ui.PrimaryButton(T("Speichern")).Key("rename-save").
					Disabled(func() bool { return strings.TrimSpace(a.renameTitle.Get()) == "" }).
					OnClick(save)
			})
		})
	})
}

// applyRename stores the dialog's values and updates the menu bar at once.
func (a *App) applyRename(p *PanelSpec) {
	title := strings.TrimSpace(a.renameTitle.Peek())
	if title == "" {
		return
	}
	p.Title = title
	if icon := strings.TrimSpace(a.renameIcon.Peek()); icon != "" {
		p.Icon = icon
	}
	p.MenuBarText = strings.TrimSpace(a.renameMenu.Peek())
	_ = SavePanel(a.Config.PanelsDir, p)
	a.showRename.Set(false)
	a.syncAllPanelRuntimes()
	a.toast(T("„") + p.Title + T("“ gespeichert"))
}

// panelStatusLine is a panel's dot and short status in lists: waiting for the user's OK,
// failed, or what its script reports.
func (a *App) panelStatusLine(p *PanelSpec) (status, text string) {
	switch {
	case a.isHeld(p):
		return "warn", T("wartet auf deine Freigabe")
	case p.LastRunError != "":
		return "crit", T("Skript fehlgeschlagen")
	}
	return p.Status, panelStatusText(p)
}

// renderReviewBox shows the commands of a panel written outside OmaCove (by a coding agent,
// say) until the user allows them. It is made anew with the app's state (a live
// section of the detail column).
func (a *App) renderReviewBox(p *PanelSpec) {
	shownFP := commandFingerprint(p) // what the button allows: exactly the code shown here
	shown := widgetVaultDecl(p)      // read from the text (cached), nothing of the widget runs
	ui.Column().Key("review-"+p.ID+"-"+shortKey(shownFP)).Style(s.Width(s.Fill), s.Padding(12, 14), s.Radius(10), s.BorderWidth(1), s.BorderColor(s.Palette.Warning), s.Background(s.Palette.Warning.Alpha(0.08)), s.Gap(8)).Children(func() {
		ui.Text(T("Code prüfen")).Style(s.FontSize(13), s.FontWeight(s.Bold))
		ui.Text(T("Neuer oder geänderter Code – von der KI, einem Agenten, einem Editor oder einem Import. Nichts davon läuft, bevor du genau diesen Code freigibst: weder Befehl noch run() noch sein JavaScript (das Daten per fetch senden könnte).")).
			Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(260)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(6), s.Background(s.Palette.Background), s.Gap(6)).Children(func() {
				if p.Type == PanelTypeJSX {
					ui.Text(p.Source).Style(s.Font("monospace"), s.FontSize(11), s.Width(s.Fill)).Selectable()
				}
				if cmd := strings.TrimSpace(p.Command); cmd != "" {
					ui.Text(cmd).Style(s.Font("monospace"), s.FontSize(11), s.Width(s.Fill)).Selectable()
				}
				for _, act := range p.Actions {
					if cmd := strings.TrimSpace(act.Command); cmd != "" {
						ui.Text(fmt.Sprintf(T("Aktion „%s“: %s"), act.Label, cmd)).Style(s.Font("monospace"), s.FontSize(11), s.Width(s.Fill)).Selectable()
					}
				}
			})
		})
		ui.Text(vaultDeclText(shown)).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.Width(s.Fill))
		if hosts := codeHosts(p); len(hosts) > 0 {
			ui.Text(T("Adressen im Code: ")+strings.Join(hosts, ", ")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Spacer()
			if p.Deletable() {
				ui.Button(T("Löschen …")).Key("review-delete-" + p.ID).OnClick(func() {
					a.askDeletePanel(p)
				})
			}
			ui.PrimaryButton(T("Freigeben")).Key("review-allow-" + p.ID).Tooltip(T("Genau dieser Code läuft ab jetzt, mit den genannten Tresor-Variablen")).OnClick(a.do(func() {
				a.allowPanelShown(p, shownFP, shown)
			}))
		})
	})
}

// vaultDeclText says what the review box allows from the vault.
func vaultDeclText(d vaultDecl) string {
	if d.Dynamic {
		return T("Bekommt keine Tresor-Variablen: meta.vault ist keine feste Liste (z. B. vault: [\"JIRA_TOKEN\"]) – berechnete Werte gelten nicht")
	}
	return vaultGrantText(d.Vars, d.Declared)
}

// vaultGrantText says which vault variables a widget gets.
func vaultGrantText(vars []string, declared bool) string {
	if len(vars) == 0 {
		return T("Bekommt keine Tresor-Variablen (braucht es welche, nennt meta.vault sie)")
	}
	text := T("Bekommt aus dem Tresor: ") + "$" + strings.Join(vars, ", $")
	if !declared {
		text += T(" (aus dem Code ermittelt – meta.vault fehlt)")
	}
	return text
}

// codeHosts lists the web addresses p's code names: shown before it is allowed.
func codeHosts(p *PanelSpec) []string {
	text := p.Source + "\n" + p.Command + "\n" + p.HTML
	for _, act := range p.Actions {
		text += "\n" + act.Command + "\n" + act.URL
	}
	seen := map[string]bool{}
	var out []string
	for _, raw := range urlRe.FindAllString(text, -1) {
		if u, err := url.Parse(raw); err == nil && u.Host != "" && !seen[u.Host] {
			seen[u.Host] = true
			out = append(out, u.Host)
		}
	}
	sort.Strings(out)
	return out
}

// renderPanelRuns lists the last runs of a panel's script, as the log has them.
// It is made anew with the app's state (a live section of the detail column).
func (a *App) renderPanelRuns(p *PanelSpec) {
	if strings.TrimSpace(p.Command) == "" || p.IsBuiltin {
		return
	}
	runs := panelRuns(p.ID)
	if len(runs) == 0 {
		return
	}

	ui.Collapsible(fmt.Sprintf(T("Läufe (%d)"), len(runs)), a.showRuns, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			for i, r := range runs {
				ui.Column().Key(fmt.Sprintf("run-%s-%d", p.ID, i)).Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						status := "ok"
						if r.failed() {
							status = "crit"
						}
						statusDot(status)
						ui.Text(r.At.Format("15:04:05")).Style(s.FontSize(11))
						ui.Text(fmt.Sprintf(T("%.1f s · Exit %d"), r.Duration.Seconds(), r.Exit)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
					})
					if r.Err != "" {
						ui.Text(r.Err).Style(s.FontSize(11), s.TextColor(s.Palette.Danger), s.Width(s.Fill))
					} else if r.Output != "" && i == 0 {
						ui.Text(firstLines(r.Output, 3, 120)).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
					}
				})
			}
			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				ui.Spacer()
				textButton("runs-log", T("Protokoll öffnen"), a.openLogFile)
			})
		})
	})
}

// openLogFile shows OmaCove's log in the Console app (or whatever opens .log files).
func (a *App) openLogFile() {
	path := LogPath()
	if path == "" {
		return
	}
	if _, err := os.Stat(path); err != nil {
		logf("app", "log opened") // so there is a file to open
	}
	if err := mygo.Shell.OpenPath(path); err != nil {
		a.toast("⚠️ " + err.Error())
	}
}

func (a *App) restorePromptSnapshot(p *PanelSpec, step PromptStep) {
	if p == nil || step.Snapshot == nil {
		return
	}
	p.RestoreSnapshot(step.Snapshot)
	if p.Type == PanelTypeJSX {
		applyStaticMeta(a.Config.PanelsDir, p)
	}
	// the restored code is a change like any other: it runs after the user's OK (an earlier
	// step may be the AI's, never allowed)
	_ = SavePanel(a.Config.PanelsDir, p)
	if rt, ok := a.runtimes[p.ID]; ok && rt.flyout != nil && !rt.flyout.IsDestroyed() {
		rt.flyout.Destroy()
		rt.flyout = nil
	}
	a.syncAllPanelRuntimes()
	a.refreshPanelAsync(p, fmt.Sprintf(T("„%s“ auf Schritt %d zurückgesetzt"), p.Title, step.Step))
}

func (a *App) openEditCommand(p *PanelSpec) {
	if p == nil || p.IsBuiltin {
		return
	}
	a.editCmdID = p.ID
	a.editCmdText.Set(p.Command)
	a.editCmdRefresh.Set(fmt.Sprint(max(15, p.RefreshSeconds)))
	a.editCmdNotify.Set(p.NotifyOnStatusChange)
	a.showEditCmd.Set(true)
}

func (a *App) renderEditCommandDialog() {
	ui.Dialog(a.showEditCmd, func(panel ui.Element) {
		panel.Key("edit-cmd")
		dialogWidth(panel, 560)
		p := a.findPanel(a.editCmdID) // the dialog's content is made as it opens
		if p == nil {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(560), s.Gap(14)).Children(func() {
			ui.Text(T("Befehl & Intervall")).Style(s.FontSize(18), s.FontWeight(s.Bold))
			ui.Form(func() {
				ui.Field(T("Intervall (Sekunden)"), func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.TextInput(a.editCmdRefresh).Key("edit-cmd-refresh").Style(s.Width(100))
						ui.Text(T("mindestens 15 Sekunden")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
				ui.Field(T("Abfrage-Befehl"), func() {
					ui.TextArea(a.editCmdText).Key("edit-cmd-text").Style(s.Height(150), s.Width(s.Fill))
				})
				ui.Field(T("Benachrichtigung"), func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Switch(a.editCmdNotify, T("Bei Statuswechsel benachrichtigen")).Key("edit-cmd-notify")
						ui.Text(T("macOS-Mitteilung senden, wenn sich der Status ändert")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Spacer()
				ui.Button(T("Abbrechen")).Key("edit-cmd-cancel").OnClick(func() {
					a.showEditCmd.Set(false)
				})
				ui.PrimaryButton(T("Speichern")).Key("edit-cmd-save").OnClick(a.do(func() {
					a.applyEditCommand(p)
				}))
			})
		})
	})
}

func (a *App) applyEditCommand(p *PanelSpec) {
	sec, err := strconv.Atoi(strings.TrimSpace(a.editCmdRefresh.Peek()))
	if err != nil || sec < 15 {
		sec = 15
	}
	p.RefreshSeconds = sec
	p.Command = strings.TrimSpace(a.editCmdText.Peek())
	p.NotifyOnStatusChange = a.editCmdNotify.Peek()
	// the dialog shows the command only: what it doesn't show (action commands) is not
	// allowed by saving it
	if !hasActionCommands(p) {
		a.approved.allow(p)
	}
	_ = SavePanel(a.Config.PanelsDir, p)
	a.showEditCmd.Set(false)
	a.syncAllPanelRuntimes()
	a.refreshPanelAsync(p, fmt.Sprintf(T("„%s“ gespeichert"), p.Title))
}

// hasActionCommands reports whether one of p's actions runs a command.
func hasActionCommands(p *PanelSpec) bool {
	for _, act := range p.Actions {
		if strings.TrimSpace(act.Command) != "" {
			return true
		}
	}
	return false
}
