package omacove

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// renderTabSettings groups the settings in sections (AI, Jira instances, vault, general).
// Uses the full content width like the other tabs, and switches to two balanced columns
// on wide screens so forms stay readable without wasting screen space.
// Every change is saved as it is made; the shortcut takes effect with Enter.
func (a *App) renderTabSettings() {
	c := ui.Current()
	twoCols := func() bool {
		a.rev.Get() // the sidebar's width follows ⌘\ (a.touch)
		a.activeTab.Get()
		sidebarW := float32(200)
		if a.sidebarCollapsed() {
			sidebarW = 52
		}
		return c.Size().Get().Width-sidebarW >= 1320
	}

	pad := float32(20)
	if isMobile() {
		pad = 14
	}
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(pad), s.Gap(16)).Children(func() {
			pageHeader(T("Einstellungen"), "", nil)
			// Made anew only when the layout switches between one and two columns.
			ui.DynamicOn(twoCols, func(two bool) {
				if two {
					ui.Row().Style(s.Width(s.Fill), s.Gap(16), s.Align(s.Start)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(16)).Children(func() {
							a.renderWidgetSettings()
							a.renderAISettings()
							a.renderLauncherSettings()
							a.renderGeneralSettings()
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(16)).Children(func() {
							a.renderJiraSettings()
							a.renderVaultSettings()
						})
					})
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(16)).Children(func() {
					a.renderWidgetSettings()
					a.renderAISettings()
					a.renderJiraSettings()
					a.renderVaultSettings()
					if !isMobile() {
						a.renderLauncherSettings()
					}
					a.renderGeneralSettings()
				})
			})
		})
	})
}

// followState keeps sig at what get says of the app's plain state: now, and
// whenever that state changes (a.touch). For the settings' controls that stand
// for a config value, which may be changed elsewhere too.
func followState[T comparable](a *App, sig *ui.Signal[T], get func() T) {
	ui.Watch(func() T {
		a.rev.Get()
		return get()
	}, func(v, _ T) { sig.Set(v) })
}

func (a *App) renderJiraSettings() {
	if a.Jira == nil {
		return
	}
	section("cfg-jira", T("Jira-Instanzen"),
		T("Zugänge für alle Jira-Module und für $JIRA_<NAME>_* in eigenen Panels. Ausgeschaltet fehlt eine Instanz überall; was ein einzelnes Modul zeigt, steht in dessen Konfiguration."),
		func() { a.renderJiraInstanceEditor("cfg-jira") })
}

func (a *App) renderAISettings() {
	section("cfg-ai", T("KI-Anbieter"),
		T("Die KI wird nur beim Erstellen und Ändern von Widgets genutzt. Im laufenden Betrieb laufen Widgets lokal mit ihrem eigenen Befehl – ohne KI."),
		func() {
			// Every change of the form is saved at once.
			save := a.do(a.saveSettingsFromDraft)
			ui.Row().Children(func() {
				ui.Segmented(a.providerIdx, "Google Gemini", "Anthropic Claude").Key("cfg-active-prov").OnChange(save)
			})

			ui.Form(func() {
				ui.Show(func() bool { return a.providerIdx.Get() == 0 }, func() {
					// On a phone the sign-ins through agy or claude do not exist: the API key is the only way.
					if !isMobile() {
						ui.Field(T("Anmeldung"), func() {
							ui.Row().Children(func() {
								ui.Segmented(a.geminiAuthIdx, T("Antigravity-Login"), T("API-Key")).Key("cfg-gem-auth").OnChange(save)
							})
						})
						ui.Show(func() bool { return a.geminiAuthIdx.Get() == 0 }, a.renderAntigravityStatusField)
					}
					ui.Field(T("Modell"), func() {
						ui.Select(a.geminiModel, geminiModelList).Key("cfg-gem-model").Style(s.Width(s.Fill), s.MaxWidth(320)).OnChange(save)
					})
					ui.Show(func() bool { return a.geminiAuthIdx.Get() == 1 }, func() {
						ui.Field(T("API-Key"), func() {
							ui.TextInput(a.geminiKey).Password(true).
								Placeholder("AIzaSy…").Key("cfg-gem-key").
								Style(s.Width(s.Fill)).OnChange(save)
						})
						if isMobile() {
							ui.Field("", func() {
								ui.Text(T("Auf dem Handy gibt es keine Antigravity-Anmeldung. Einen kostenlosen Key gibt es unter aistudio.google.com/apikey.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
							})
						}
					})
				}, func() {
					if !isMobile() {
						ui.Field(T("Anmeldung"), func() {
							ui.Row().Children(func() {
								ui.Segmented(a.claudeAuthIdx, T("API-Key"), T("Antigravity-Login"), "Claude CLI").Key("cfg-cl-auth").OnChange(save)
							})
						})
						ui.Show(func() bool { return a.claudeAuthIdx.Get() == 1 }, a.renderAntigravityStatusField)
						ui.Show(func() bool { return a.claudeAuthIdx.Get() == 2 }, func() {
							ui.Field(T("Programm"), func() {
								ui.Text(T("Nutzt das lokal angemeldete „claude -p“.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
							})
						})
					}
					ui.Field(T("Modell"), func() {
						ui.Select(a.claudeModel, claudeModelList).Key("cfg-cl-model").Style(s.Width(s.Fill), s.MaxWidth(320)).OnChange(save)
					})
					ui.DynamicOn(a.claudeAuthIdx.Get, func(auth int) {
						if auth != 0 && auth != 2 {
							return
						}
						label, placeholder := T("API-Key"), T("sk-ant-api… oder Token aus „claude setup-token“")
						if isMobile() {
							placeholder = "sk-ant-api…"
						}
						if auth == 2 {
							label, placeholder = "Token", T("optional: sk-ant-oat… aus „claude setup-token“")
						}
						ui.Field(label, func() {
							ui.TextInput(a.claudeKey).Password(true).
								Placeholder(placeholder).Key("cfg-cl-key").
								Style(s.Width(s.Fill)).OnChange(save)
						})
						ui.Show(func() bool { return isClaudeOAuthToken(a.claudeKey.Get()) }, func() {
							ui.Field("", func() {
								msg := T("Token aus „claude setup-token“ – wird über die claude CLI genutzt (kein API-Key).")
								if isMobile() {
									msg = T("Ein Token aus „claude setup-token“ braucht die claude CLI, die es auf dem Handy nicht gibt. Bitte einen API-Key von console.anthropic.com eintragen.")
								}
								ui.Text(msg).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
							})
						})
						if isMobile() {
							ui.Show(func() bool { return !isClaudeOAuthToken(a.claudeKey.Get()) }, func() {
								ui.Field("", func() {
									ui.Text(T("Auf dem Handy geht Claude nur mit einem API-Key von console.anthropic.com.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
								})
							})
						}
					})
				})
			})
			ui.Form(func() {
				ui.Field(T("Während die KI arbeitet"), func() {
					ui.Column().Style(s.Gap(4)).Children(func() {
						ui.Row().Children(func() {
							ui.Segmented(a.aiRunViewIdx, T("Protokoll"), T("Nur Fortschritt")).Key("cfg-ai-view").OnChange(save)
						})
						ui.Text(func() string {
							if a.aiRunViewIdx.Get() == 1 {
								return T("Zeigt einen Fortschrittsbalken; das Protokoll ist einen Klick entfernt.")
							}
							return T("Zeigt jeden Schritt und die Antwort der KI, während sie geschrieben wird.")
						}).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
					})
				})
			})

			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				ui.Button(T("Verbindung testen")).Key("cfg-test-ai").
					Disabled(func() bool { a.rev.Get(); return a.busy }).
					OnClick(a.do(a.testAIConnection))
			})
		})
}

// renderAntigravityStatusField shows whether the Antigravity login works, with the buttons to fix it.
func (a *App) renderAntigravityStatusField() {
	ui.Field("Status", func() {
		a.live(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				status := "warn"
				if a.AgyStatus.Available {
					status = "ok"
				}
				statusDot(status)
				ui.Text(a.AgyStatus.StatusSummary).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
				if !a.AgyStatus.Available {
					ui.Button(T("Anmelden …")).Key("cfg-agy-login").Tooltip(T("Startet „agy“ im Terminal")).OnClick(func() {
						_ = TriggerAntigravityLogin(a.Config)
						a.toast(T("Antigravity-Anmeldung im Terminal gestartet"))
					})
				}
				ui.Button(T("Erneut prüfen")).Key("cfg-agy-check").OnClick(a.do(func() {
					a.AgyStatus = InspectAntigravityAuth(a.Config)
				}))
			})
		})
	})
}

func (a *App) renderVaultSettings() {
	section("cfg-vault", T("Tresor"),
		T("Suchbegriffe und Tokens liegen im macOS-Schlüsselbund. Widgets erhalten sie als Umgebungsvariable – die KI sieht nur den Namen, nie den Wert."),
		func() {
			// The entries follow the app's state; the form to add one stays, so it keeps the focus.
			a.live(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					if a.Vault != nil {
						storageNote(a.Vault.StorageErr, T("Werte"), "vault.json")
					}
					if a.Vault != nil && len(a.Vault.Entries) > 0 {
						ui.Column().Style(s.Width(s.Fill), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Background)).Children(func() {
							for idx, entry := range a.Vault.Entries {
								e := entry
								if idx > 0 {
									ui.Divider()
								}
								ui.Row().Key("vault-row-"+e.Name).Style(s.Width(s.Fill), s.Padding(8, 12), s.Align(s.Center), s.Gap(12)).Children(func() {
									ui.Text("$"+e.Name).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent), s.SingleLine(true))
									ui.Text(e.Description).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
									ui.Button(T("Entfernen")).Key("vault-del-" + e.Name).OnClick(a.do(func() {
										_ = a.Vault.Delete(e.Name)
										a.toast("$" + e.Name + T(" aus dem Tresor entfernt"))
									}))
								})
							}
						})
					}

					if jiraVars := a.Jira.CredentialCatalog(); len(jiraVars) > 0 {
						ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
							ui.Text(T("Automatisch aus Jira Quick-Access (pflegen unter Einstellungen → Jira-Instanzen):")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
							ui.Column().Style(s.Width(s.Fill), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
								for idx, m := range jiraVars {
									if idx > 0 {
										ui.Divider()
									}
									ui.Row().Key("vault-jira-"+m.Name).Style(s.Width(s.Fill), s.Padding(6, 12), s.Align(s.Center), s.Gap(12)).Children(func() {
										ui.Text("$"+m.Name).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Accent.Alpha(0.8)), s.SingleLine(true))
										ui.Text(m.Description).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
									})
								}
							})
						})
					}
				})
			})

			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.TextInput(a.vaultNewKey).Placeholder("NAME").Key("vault-new-key").Style(s.Grow(1), s.MinWidth(100))
				ui.TextInput(a.vaultNewVal).Password(true).Placeholder(T("Wert")).Key("vault-new-val").Style(s.Grow(1), s.MinWidth(100))
				ui.TextInput(a.vaultNewDesc).Placeholder(T("Beschreibung für die KI (optional)")).Key("vault-new-desc").Style(s.Grow(2), s.MinWidth(120))
				ui.Button(T("Hinzufügen")).Key("vault-add-btn").
					Disabled(func() bool {
						return strings.TrimSpace(a.vaultNewKey.Get()) == "" || strings.TrimSpace(a.vaultNewVal.Get()) == ""
					}).
					OnClick(a.do(func() {
						if a.Vault != nil {
							_ = a.Vault.Set(a.vaultNewKey.Peek(), a.vaultNewVal.Peek(), a.vaultNewDesc.Peek())
							a.toast("$" + NormalizeEnvVarName(a.vaultNewKey.Peek()) + T(" im Schlüsselbund gespeichert"))
							a.vaultNewKey.Set("")
							a.vaultNewVal.Set("")
							a.vaultNewDesc.Set("")
						}
					}))
			})
		})
}

// renderLauncherSettings: the launcher's shortcut, where its sentences go, the terminal
// the coding agents run in, and the bar on the desktop.
func (a *App) renderLauncherSettings() {
	section("cfg-launcher", T("Schnellstart & Agenten"),
		T("Im Schnellstart öffnet ein Name die App, ein Satz geht an die KI. Die OmaCove-KI baut Panels im Dialog – mit Screenshots und Mockups. Ein Coding-Agent arbeitet im Hintergrund im Panel-Ordner, ohne Terminal: Er liest dort AGENTS.md, darf nur Dateien dieses Ordners ändern und omacove check aufrufen. „Im Terminal fortsetzen“ öffnet seine Sitzung interaktiv im gewählten Terminal."),
		func() {
			ui.Form(func() {
				ui.Field(T("Kürzel"), func() {
					ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
						ui.TextInput(a.shortcutText).Placeholder("Alt+Space").
							OnSubmit(a.do(a.applyLauncherShortcut)).
							Key("cfg-shortcut").Style(s.Width(180))

						ui.Text(T("Mit Enter übernehmen")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
				ui.Field(T("Sätze an"), func() {
					ui.Column().Style(s.Gap(4)).Children(func() {
						cur := ui.NewSignal("")
						followState(a, cur, func() string { return a.currentAgent().Name })
						// The agents found so far, read as the options open.
						names := func() []string {
							choices := a.agentChoices()
							out := make([]string, len(choices))
							for i, ch := range choices {
								out[i] = ch.Name
							}
							return out
						}
						ui.Select(cur, names).Key("cfg-agent").Style(s.Width(240)).OnChange(a.do(func() {
							for _, ch := range a.agentChoices() {
								if ch.Name == cur.Peek() {
									a.setAgent(ch.ID)
								}
							}
						}))
						ui.Text(func() string {
							a.rev.Get()
							if !a.agents.isDetected() {
								return T("Suche installierte Agenten …")
							}
							return T("Gefunden: ") + a.installedAgentNames()
						}).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
				ui.Field("Terminal", func() {
					terms := installedTerminals()
					idx := ui.NewSignal(0)
					followState(a, idx, func() int {
						at := 0
						for i, name := range terms {
							if name == a.terminal() {
								at = i
							}
						}
						return at
					})
					ui.Row().Children(func() {
						ui.Segmented(idx, terms...).Key("cfg-terminal").OnChange(a.do(func() {
							a.Config.Terminal = terms[idx.Peek()]
							_ = SaveConfig(a.ConfigPath, a.Config)
						}))
					})
				})
				ui.Field(T("Leiste auf dem Desktop"), func() {
					ui.Column().Style(s.Gap(4)).Children(func() {
						on := ui.NewSignal(false)
						followState(a, on, func() bool { return a.Config.LauncherWidget })
						ui.Switch(on, "").Key("cfg-bar").OnChange(a.do(func() {
							a.setLauncherWidget(on.Peek())
						}))
						ui.Text(T("Eine schwebende Leiste wie in Omalauncher: ein Klick öffnet den Schnellstart darüber, Bilder lassen sich darauf ziehen.")).
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
				if goos == "linux" {
					ui.Field(T("Obere Leiste"), func() {
						ui.Column().Style(s.Gap(4)).Children(func() {
							on := ui.NewSignal(false)
							followState(a, on, func() bool { return a.Config.Waybar != "off" })
							ui.Switch(on, "").Key("cfg-waybar").OnChange(a.do(func() {
								a.setBar(on.Peek())
							}))
							ui.Text(T("Die Einträge der Menüleiste als Module in Omarchys Leiste (oder Waybar), mit ihrem Text: ein Klick öffnet das Panel. Die Konfiguration wird vorher gesichert.")).
								Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
						})
					})
				}
			})
		})
}

// renderWidgetSettings: the widgets' look (the theme) and folder.
func (a *App) renderWidgetSettings() {
	section("cfg-widgets", "Widgets", "", func() {
		ui.Form(func() {
			ui.Field("Theme", func() {
				ui.Column().Style(s.Gap(4)).Children(func() {
					ids, names := themeChoices()
					cur := ui.NewSignal(names[0])
					followState(a, cur, func() string {
						want := a.Config.Theme
						if want == "" {
							want = DefaultTheme
							if goos == "linux" {
								want = ThemeOmarchy
							}
						}
						name := names[0]
						for i, id := range ids {
							if id == want {
								name = names[i]
							}
						}
						return name
					})
					ui.Select(cur, names).Key("cfg-theme").Style(s.Width(s.Fill), s.MaxWidth(240)).OnChange(a.do(func() {
						for i, n := range names {
							if n == cur.Peek() {
								a.Config.Theme = ids[i]
							}
						}
						_ = SaveConfig(a.ConfigPath, a.Config)
						a.reloadWidgetPages()
					}))
					ui.Text(T("Farben der Widgets: sie nutzen var(--bg), var(--fg), var(--accent) … und folgen dem Theme.")).
						Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				})
			})
			if !isMobile() {
				ui.Field(T("Seitenleiste"), func() {
					ui.Column().Style(s.Gap(6)).Children(func() {
						modes := []string{SidebarAuto, SidebarAlways, SidebarHotkey, SidebarOff}
						names := []string{T("Automatisch – an den rechten Rand zeigen"), T("Immer sichtbar"), T("Nur per Tastenkürzel"), T("Aus")}
						cur := ui.NewSignal(names[0])
						followState(a, cur, func() string {
							name := names[0]
							for i, m := range modes {
								if m == a.Config.SidebarMode {
									name = names[i]
								}
							}
							return name
						})
						ui.Select(cur, names).Key("cfg-sidebar").Style(s.Width(s.Fill), s.MaxWidth(300)).OnChange(a.do(func() {
							for i, n := range names {
								if n == cur.Peek() {
									a.Config.SidebarMode = modes[i]
								}
							}
							_ = SaveConfig(a.ConfigPath, a.Config)
							a.closeSidebar() // its page and visibility follow the mode
							a.syncAllPanelRuntimes()
						}))
						ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
							ui.TextInput(a.sidebarShortcutText).Placeholder("Ctrl+Alt+W").OnSubmit(a.do(func() {
								next := strings.TrimSpace(a.sidebarShortcutText.Peek())
								if next == "" {
									a.sidebarShortcutText.Set(a.Config.SidebarShortcut)
									return
								}
								if next != a.Config.SidebarShortcut {
									a.Config.SidebarShortcut = next
									_ = SaveConfig(a.ConfigPath, a.Config)
									a.syncSidebarShortcut()
									if a.sidebar != nil && a.sidebar.shortcut == next {
										a.toast(T("Seitenleiste: ") + shortcutLabel(next))
									} else {
										a.toast(T("⚠️ Kürzel „") + next + T("“ ließ sich nicht registrieren"))
									}
								}
							})).Key("cfg-sidebar-shortcut").Style(s.Width(160))

							ui.Text(T("Kürzel zum Ein- und Ausblenden, mit Enter übernehmen")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
						})
						ui.Text(T("Ein Icon pro Widget am rechten Rand des Hauptbildschirms; ein Klick öffnet das Widget daneben. Welche Widgets: Spalte „Seite“ in der Widget-Liste.")).
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
			}
			if goos == "darwin" {
				ui.Field(T("Desktop-Widgets"), func() {
					ui.Column().Style(s.Gap(6)).Children(func() {
						ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
							ui.TextInput(a.desktopPeekShortcutText).Placeholder("Ctrl+Alt+D").OnSubmit(a.do(func() {
								next := strings.TrimSpace(a.desktopPeekShortcutText.Peek())
								if next == "" {
									a.desktopPeekShortcutText.Set(a.Config.DesktopPeekShortcut)
									return
								}
								if next != a.Config.DesktopPeekShortcut {
									a.Config.DesktopPeekShortcut = next
									_ = SaveConfig(a.ConfigPath, a.Config)
									a.syncDesktopPeekShortcut()
									if a.desktopPeekShortcut == next {
										a.toast(T("Desktop-Widgets: ") + shortcutLabel(next))
									} else {
										a.toast(T("⚠️ Kürzel „") + next + T("“ ließ sich nicht registrieren"))
									}
								}
							})).Key("cfg-desktop-peek-shortcut").Style(s.Width(160))

							ui.Text(T("Kürzel um Desktop-Widgets nach vorn zu holen, mit Enter übernehmen")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
						})
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.Button(T("Desktop-Widgets zeigen")).Key("cfg-desktop-peek").OnClick(func() {
								a.toggleDesktopPeek()
							})
							ui.Button(T("Desktop-Widgets anordnen")).Key("cfg-desktop-edit").OnClick(func() {
								a.setDesktopMode(true, true)
							})
						})
						ui.Text(T("Holt alle Desktop-Widgets kurz über offene Fenster (Esc oder Klick daneben schließt). Im Anordnen-Modus rasten Widgets am Raster ein; Shift erlaubt freies Platzieren.")).
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
			}
			if !isMobile() {
				ui.Field(T("Widget-Ordner"), func() {
					ui.Column().Style(s.Gap(6), s.Width(s.Fill)).Children(func() {
						ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
							ui.Text(func() string { a.rev.Get(); return a.Config.PanelsDir }).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
							ui.Button(T("Im Finder zeigen")).Key("cfg-panels-dir").OnClick(func() {
								mygo.Shell.ShowItemInFolder(filepath.Join(a.Config.PanelsDir, "AGENTS.md"))
							})
						})
						ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
							trust := ui.NewSignal(false)
							followState(a, trust, func() bool { return a.Config.TrustWidgetFolder })
							ui.Switch(trust, "").Key("cfg-trust-folder").OnChange(a.do(func() {
								a.Config.TrustWidgetFolder = trust.Peek()
								_ = SaveConfig(a.ConfigPath, a.Config)
								a.syncAllPanelRuntimes()
							}))
							ui.Text(T("Geänderte Widgets ohne Rückfrage ausführen")).Style(s.FontSize(12.5))
						})
						ui.Text(T("Aus: Code, den ein Agent oder Editor außerhalb von OmaCove schreibt, läuft erst nach deiner Freigabe. An: wie bei Übersicht läuft jede gespeicherte Datei sofort.")).
							Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
			}
		})
	})
}

func (a *App) renderGeneralSettings() {
	section("cfg-general", T("Allgemein"), "", func() {
		ui.Form(func() {
			if goos == "darwin" {
				ui.Field(T("Autostart"), func() {
					ui.Column().Style(s.Gap(4)).Children(func() {
						on := ui.NewSignal(IsLaunchAtLoginEnabled())
						ui.Switch(on, T("Beim Anmelden starten")).Key("cfg-autostart").OnChange(func() {
							want := on.Peek()
							if err := SetLaunchAtLogin(want); err != nil {
								a.toast("⚠️ " + err.Error())
								on.Set(IsLaunchAtLoginEnabled()) // the switch shows what is
							} else if want {
								a.toast(T("OmaCove startet ab jetzt beim Anmelden"))
							} else {
								a.toast(T("Autostart deaktiviert"))
							}
						})
						ui.Text(T("Startet OmaCove automatisch nach der macOS-Anmeldung.")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					})
				})
			}
			ui.Field(T("Sprache"), func() {
				ui.Column().Style(s.Gap(4)).Children(func() {
					idx := ui.NewSignal(0)
					followState(a, idx, func() int {
						at := 0
						for i, tag := range uiLanguages {
							if a.Config.Language == tag {
								at = i + 1
							}
						}
						return at
					})
					ui.Row().Children(func() {
						ui.Segmented(idx, "System", "Deutsch", "English").Key("cfg-language").OnChange(a.do(func() {
							a.Config.Language = ""
							if i := idx.Peek(); i > 0 {
								a.Config.Language = uiLanguages[i-1]
							}
							_ = SaveConfig(a.ConfigPath, a.Config)
							a.applyLanguage()
						}))
					})
					langHint := T("Folgt der Sprache von macOS, wenn „System“ gewählt ist.")
					if isMobile() {
						langHint = T("Folgt der Systemsprache, wenn „System“ gewählt ist.")
					}
					ui.Text(langHint).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				})
			})
			ui.Field(T("Protokoll"), func() {
				ui.Column().Style(s.Gap(4), s.Width(s.Fill)).Children(func() {
					ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
						ui.Text(LogPath()).Style(s.FontSize(12), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
						if !isMobile() {
							ui.Button(T("Öffnen")).Key("cfg-log-open").OnClick(func() {
								a.openLogFile()
							})
						}
					})
					ui.Text(T("Läufe der Panel-Skripte, KI-Aufrufe, Jira-Fehler und gestartete Agenten. Werte aus dem Tresor und Jira-Tokens stehen dort nur als $NAME.")).
						Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
				})
			})
			ui.Field("Version", func() {
				ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Text(appVersion()).Style(s.FontSize(12))
					if !isMobile() {
						ui.Button(T("Nach Updates suchen")).Key("cfg-check-update").OnClick(func() {
							updater.CheckForUpdates()
						})
					}
				})
			})
		})
	})
}

func (a *App) testAIConnection() {
	a.saveSettingsFromDraft()
	a.busy = true
	a.busyLabel = T("Teste die KI-Verbindung …")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		msg, err := a.AI.TestConnection(ctx)
		a.updateUI(func() {
			a.busy = false
			if err != nil {
				a.statusErr = true
				a.statusMsg = T("KI-Verbindung fehlgeschlagen: ") + err.Error()
				a.toast("⚠️ " + a.statusMsg)
				return
			}
			a.clearStatus()
			a.toast("✓ " + msg)
		})
	}()
}

// saveSettingsFromDraft stores the AI settings of the form. The shortcut has its own step.
func (a *App) saveSettingsFromDraft() {
	c := a.Config
	if a.providerIdx.Peek() == 1 {
		c.ActiveProvider = ProviderClaude
	} else {
		c.ActiveProvider = ProviderGemini
	}
	if a.geminiAuthIdx.Peek() == 1 {
		c.GeminiAuthMode = GeminiAuthAPIKey
	} else {
		c.GeminiAuthMode = GeminiAuthAntigravity
	}
	c.GeminiModel = a.geminiModel.Peek()
	c.GeminiAPIKey = strings.TrimSpace(a.geminiKey.Peek())

	switch a.claudeAuthIdx.Peek() {
	case 1:
		c.ClaudeAuthMode = ClaudeAuthAntigravity
	case 2:
		c.ClaudeAuthMode = ClaudeAuthCLI
	default:
		c.ClaudeAuthMode = ClaudeAuthAPIKey
	}
	c.ClaudeModel = a.claudeModel.Peek()
	c.AIRunView = AIRunViewLog
	if a.aiRunViewIdx.Peek() == 1 {
		c.AIRunView = AIRunViewProgress
	}
	c.ClaudeAPIKey = strings.TrimSpace(a.claudeKey.Peek())
	c.Normalize()

	_ = SaveConfig(a.ConfigPath, c)
	a.AgyStatus = InspectAntigravityAuth(c)
}

// applyLauncherShortcut registers the shortcut typed in the settings for the launcher.
func (a *App) applyLauncherShortcut() {
	c := a.Config
	next := strings.TrimSpace(a.shortcutText.Peek())
	if next == "" || next == c.LauncherShortcut {
		a.shortcutText.Set(c.LauncherShortcut)
		return
	}
	if c.LauncherShortcut != "" {
		mygo.GlobalShortcut.Unregister(c.LauncherShortcut)
	}
	if err := mygo.GlobalShortcut.Register(next, func() { a.ToggleWalPanel() }); err != nil {
		a.toast(T("⚠️ Kürzel „") + next + T("“ ließ sich nicht registrieren: ") + err.Error())
		_ = mygo.GlobalShortcut.Register(c.LauncherShortcut, func() { a.ToggleWalPanel() })
		a.shortcutText.Set(c.LauncherShortcut)
		return
	}
	c.LauncherShortcut = next
	_ = SaveConfig(a.ConfigPath, c)
	a.toast(T("Schnellstart-Kürzel: ") + shortcutLabel(c.LauncherShortcut))
}
