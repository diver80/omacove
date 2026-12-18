package omacove

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// RenderStudioView renders the main OmaCove window: sidebar, the chosen view,
// and an error line at the bottom while something failed. It runs once; the
// parts that follow the app's state are a.live sections (state.go).
func (a *App) RenderStudioView() {
	c := ui.Current()
	a.studioCtx = c
	for _, msg := range a.toasts { // toasts from before the window was there
		c.Toast(msg)
	}
	a.toasts = nil

	// mygo's engine root already pads for system bars, cutout and keyboard (ui/insets.go);
	// do not apply SafeArea padding a second time here.
	root := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background))
	narrow := func() bool { return isNarrow(c) }
	root.Children(func() {
		ui.DynamicOn(narrow, func(n bool) {
			a.renderTopBar(n)
		})
		ui.Divider()

		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			ui.DynamicOn(narrow, func(n bool) {
				if n {
					return
				}
				liveOn(a, a.activeTab.Get, func(StudioTab) {
					if a.sidebarCollapsed() {
						a.renderSidebarRail()
					} else {
						a.renderStudioSidebar()
					}
				})
				ui.Box().Style(style.Width(1), style.Height(style.Fill), style.Background(style.Palette.Border))
			})

			// Each view keeps its own live sections, so its text inputs keep the
			// focus while the app's state changes.
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() {
				ui.DynamicOn(a.activeTab.Get, func(tab StudioTab) {
					if tab != TabOverview {
						a.dropPreviewWeb()
					}
					switch tab {
					case TabDashboard:
						a.renderTabDashboard()
					case TabStore:
						a.renderTabStore()
					case TabSettings:
						a.renderTabSettings()
					default:
						a.renderTabOverview()
					}
				})
			})
		})

		a.live(func() {
			if !a.statusErr || a.statusMsg == "" {
				return
			}
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 16), style.Background(style.Palette.Danger.Alpha(0.10)), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text(a.statusMsg).Style(style.FontSize(12), style.TextColor(style.Palette.Danger), style.Grow(1), style.MinWidth(0))
				if a.aiRun != nil {
					ui.Button(T("KI-Ausgabe")).Key("status-ai-log").Tooltip(T("Was die KI geantwortet hat")).OnClick(func() {
						a.showAIRun.Set(true)
					})
				}
				ui.Button("✕").Key("status-dismiss").Tooltip(T("Ausblenden")).OnClick(a.do(a.clearStatus))
			})
		})

		safe := c.SafeArea()
		ui.DynamicOn(func() bool {
			return narrow() && (!isMobile() || safe.Get().Bottom <= 120)
		}, func(show bool) {
			if !show {
				return
			}
			ui.Divider()
			a.renderBottomBar()
		})
	})

	ui.Shortcut(ui.Cmd, ui.KeyBackslash, a.do(a.toggleSidebar))
	a.renderHelpModal()
	a.renderCreateDialog()
	a.renderAIRunDialog()
}

func (a *App) renderTopBar(narrow bool) {
	padX := float32(16)
	if narrow {
		padX = 12
	}
	ui.Row().Style(style.Width(style.Fill), style.Padding(10, padX), style.Gap(10), style.Align(style.Center), style.Background(style.Palette.Surface)).Children(func() {
		if !narrow {
			ui.Button("☰").Key("hdr-sidebar").
				Tooltip(func() string {
					a.rev.Get()
					a.activeTab.Get()
					if a.sidebarCollapsed() {
						return T("Seitenleiste ausklappen (⌘\\)")
					}
					return T("Seitenleiste einklappen (⌘\\)")
				}).
				OnClick(a.do(a.toggleSidebar))
		}
		ui.Text("OmaCove").Style(style.FontSize(15), style.FontWeight(style.Bold))
		if !narrow {
			ui.Text(versionLabel()).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted)).
				Tooltip(T("Installierte Version – Updates unter Einstellungen → Allgemein"))
		}
		ui.Spacer()
		a.live(func() {
			if !a.busy {
				return
			}
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Spinner().Style(style.Width(14), style.Height(14))
				if !narrow {
					ui.Text(a.busyLabel).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				}
				if a.aiRun != nil {
					ui.Show(func() bool { return !a.showAIRun.Get() }, func() {
						textButton("hdr-ai-show", T("Ausgabe ansehen"), func() { a.showAIRun.Set(true) })
					})
				}
			})
		})
		if !narrow {
			ui.Button("?").Key("hdr-help-btn").Tooltip(T("Kurzanleitung")).OnClick(func() {
				a.showHelpModal.Set(true)
			})
		}
		newLabel := T("+ Neues Widget")
		if narrow {
			newLabel = T("+ Neu")
		}
		ui.PrimaryButton(newLabel).Key("hdr-new-panel").
			Disabled(func() bool { a.rev.Get(); return a.busy }).
			OnClick(func() { a.openCreate("") })
	})
}

// renderBottomBar is the mobile/narrow navigation bar across the bottom of the screen.
func (a *App) renderBottomBar() {
	items := []struct {
		tab          StudioTab
		glyph, label string
	}{
		{TabDashboard, "▦", "Dashboard"},
		{TabOverview, "☷", "Widgets"},
		{TabStore, "✦", T("Galerie")},
		{TabSettings, "⚙", T("Einstellungen")},
	}
	ui.Row().Style(style.Width(style.Fill), style.Height(58), style.Background(style.Palette.Surface), style.Padding(4, 6), style.Gap(2), style.Align(style.Center)).Children(func() {
		for _, it := range items {
			tab, glyph, label := it.tab, it.glyph, it.label
			active := func() bool { return a.activeTab.Get() == tab }
			ui.ButtonBase().Key("bot-"+studioTabIDs[tab]).
				Style(style.Grow(1), style.Basis(0), style.Height(style.Fill), style.Radius(10),
					style.Direction(style.Vertical), style.Justify(style.Center), style.Align(style.Center), style.Gap(2),
					style.Background(func() style.Color {
						if active() {
							return style.Palette.Accent.Alpha(0.14)
						}
						return style.Transparent
					})).
				OnClick(func() { a.setTab(tab) }).
				Children(func() {
					ui.Text(glyph).Style(style.FontSize(17), style.TextColor(func() style.Color {
						if active() {
							return style.Palette.Accent
						}
						return style.Palette.TextMuted
					}))
					ui.Text(label).Style(style.FontSize(10.5), style.SingleLine(true), style.TextColor(func() style.Color {
						if active() {
							return style.Palette.Accent
						}
						return style.Palette.TextMuted
					}))
				})
		}
	})
}

var studioTabIDs = map[StudioTab]string{
	TabDashboard: "dashboard",
	TabOverview:  "panels",
	TabStore:     "store",
	TabSettings:  "settings",
}

// renderStudioSidebar is the open sidebar: the views, and the launcher's shortcut.
// It is made anew with the app's state (a live section of RenderStudioView).
func (a *App) renderStudioSidebar() {
	_, floatingCnt := a.countEnabledPanels()
	sel := ui.NewSignal(studioTabIDs[a.activeTab.Peek()])

	ui.Column().Style(style.Width(200), style.Height(style.Fill), style.Background(style.Palette.Surface)).Children(func() {
		ui.Sidebar(sel, func() {
			ui.SidebarItem("dashboard", nil, "Dashboard")
			ui.SidebarItem("panels", nil, "Widgets").Children(func() {
				ui.Badge(fmt.Sprint(len(a.panels))).Tooltip(fmt.Sprintf(T("%d auf dem Desktop"), floatingCnt))
			})
			ui.SidebarItem("store", nil, T("Galerie"))
			ui.SidebarItem("settings", nil, T("Einstellungen"))
		}).Key("nav").
			Style(style.Width(style.Fill), style.Grow(1)).
			OnChange(func() {
				for tab, id := range studioTabIDs {
					if id == sel.Peek() {
						a.setTab(tab)
					}
				}
			})

		// The launcher is the other half of OmaCove: say how to reach it.
		ui.ButtonBase().Key("side-launcher").
			Style(style.Width(style.Fill), style.Padding(10, 14), style.Cursor(style.CursorPointer),
				style.Hover(style.Background(style.Palette.SurfaceHover))).
			OnClick(a.ToggleWalPanel).
			Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
					ui.Text(T("Schnellstart")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Grow(1))
					ui.Text(shortcutLabel(a.Config.LauncherShortcut)).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
				})
			})
	})
}

// renderHelpModal is the short guide: shown once on the first start and from the "?" button.
func (a *App) renderHelpModal() {
	// However the guide closes (its button, Escape, a click outside), it stays
	// closed on the next start.
	ui.Watch(a.showHelpModal.Get, func(open, was bool) {
		if was && !open {
			a.closeHelpModal()
		}
	})
	ui.Dialog(a.showHelpModal, func(panel ui.Element) {
		panel.Key("help")
		dialogWidth(panel, 520)
		ui.Column().Style(style.Width(style.Fill), style.MaxWidth(520), style.Gap(14)).Children(func() {
			ui.Text(T("So funktioniert OmaCove")).Style(style.FontSize(18), style.FontWeight(style.Bold))
			steps := []struct{ title, text string }{
				{"Widgets", T("Jedes Widget ist eine .jsx-Datei im Widget-Ordner (Übersicht-Format). Es zeigt sich auf dem Desktop, im Dashboard und – wenn du willst – in der Menüleiste. Mit ⌥ gedrückt ziehst du es auf dem Desktop an seinen Platz.")},
				{T("Neues Widget"), T("Beschreibe in einem Satz, was du sehen willst. Die KI schreibt das Widget, prüft es und legt es ab – auch Änderungen gehen per Satz. Oder du öffnest den Code und speicherst: OmaCove lädt sofort neu.")},
				{T("Ohne KI im Betrieb"), T("Danach laufen Widgets lokal mit ihrem eigenen Befehl. Dabei wird keine KI genutzt und es fallen keine Tokens an.")},
				{"Dashboard", T("Alle Widgets als Kacheln in einem Fenster, unten die Leiste für Apps und KI. Im Vollbild ein eigener Space – mit drei Fingern hinwischen.")},
				{T("Schnellstart ") + shortcutLabel(a.Config.LauncherShortcut), T("Apps starten, Fenster anordnen und Widgets schalten – von überall.")},
				{T("Tresor"), T("Suchbegriffe und Tokens liegen im Schlüsselbund. Die KI sieht nur den Namen der Variable.")},
			}
			for i, st := range steps {
				ui.Row().Key(fmt.Sprintf("help-step-%d", i)).Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
					ui.Text(fmt.Sprint(i+1)).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent), style.Width(14))
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(st.title).Style(style.FontSize(13), style.FontWeight(style.Bold))
						ui.Text(st.text).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					})
				})
			}
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
				ui.PrimaryButton(T("Los geht's")).Key("help-close").OnClick(func() {
					a.showHelpModal.Set(false)
				})
			})
		})
	})
}

// closeHelpModal closes the short guide; it does not open by itself again.
func (a *App) closeHelpModal() {
	a.showHelpModal.Set(false)
	if !a.Config.OnboardingDismissed {
		a.Config.OnboardingDismissed = true
		_ = SaveConfig(a.ConfigPath, a.Config)
	}
}

// sidebarCollapsed: the sidebar shows only symbols. On the dashboard it is so unless
// opened there; elsewhere it is open unless collapsed there (⌘\ or ☰).
func (a *App) sidebarCollapsed() bool {
	if a.activeTab.Peek() == TabDashboard {
		return !a.Config.DashboardSidebarOpen
	}
	return a.Config.SidebarCollapsed
}

func (a *App) toggleSidebar() {
	if a.activeTab.Peek() == TabDashboard {
		a.Config.DashboardSidebarOpen = !a.Config.DashboardSidebarOpen
	} else {
		a.Config.SidebarCollapsed = !a.Config.SidebarCollapsed
	}
	_ = SaveConfig(a.ConfigPath, a.Config)
}

// renderSidebarRail is the collapsed sidebar: a symbol for each view.
func (a *App) renderSidebarRail() {
	items := []struct {
		tab          StudioTab
		glyph, label string
	}{
		{TabDashboard, "▦", "Dashboard"},
		{TabOverview, "☷", "Widgets"},
		{TabStore, "✦", T("Galerie")},
		{TabSettings, "⚙", T("Einstellungen")},
	}
	railButton := style.Of(style.Width(40), style.Height(36), style.Radius(8), style.Cursor(style.CursorPointer),
		style.Justify(style.Center), style.Align(style.Center), style.Hover(style.Background(style.Palette.SurfaceHover)))
	ui.Column().Style(style.Width(52), style.Height(style.Fill), style.Background(style.Palette.Surface), style.Padding(10, 6), style.Gap(4), style.Align(style.Center)).Children(func() {
		for _, it := range items {
			btn := ui.ButtonBase().Key("rail-" + studioTabIDs[it.tab]).Style(railButton).Tooltip(it.label)
			if a.activeTab.Peek() == it.tab {
				btn.Style(style.Background(style.Palette.Accent.Alpha(0.16)))
			}
			glyph := it.glyph
			btn.Children(func() { ui.Text(glyph).Style(style.FontSize(17)) })
			tab := it.tab
			btn.OnClick(func() { a.setTab(tab) })
		}
		ui.Spacer()
		ui.ButtonBase().Key("rail-launcher").Style(railButton).
			Tooltip(T("Schnellstart ") + shortcutLabel(a.Config.LauncherShortcut)).
			OnClick(a.ToggleWalPanel).
			Children(func() { ui.Text("⌥").Style(style.FontSize(16), style.TextColor(style.Palette.TextMuted)) })
	})
}
