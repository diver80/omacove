package omacove

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ---------------------------------------------------------------------------
// Export

// openExport opens the "Teilen" dialog for panels (system modules are left out).
func (a *App) openExport(panels []*PanelSpec) {
	a.exportIDs = nil
	for _, p := range panels {
		if p != nil && !p.IsBuiltin {
			a.exportIDs = append(a.exportIDs, p.ID)
		}
	}
	if len(a.exportIDs) == 0 {
		a.toast(T("Keine eigenen Panels zum Teilen – System-Module werden nicht exportiert"))
		return
	}
	a.showExport.Set(true)
}

func (a *App) exportPanels() []*PanelSpec {
	var out []*PanelSpec
	for _, id := range a.exportIDs {
		if p := a.findPanel(id); p != nil {
			out = append(out, p)
		}
	}
	return out
}

// exportBundle builds what the dialog's buttons hand out.
func (a *App) exportBundle() (*ShareBundle, error) {
	var catalog []CredentialMeta
	if a.Vault != nil {
		a.Vault.mu.RLock()
		catalog = append(catalog, a.Vault.Entries...)
		a.Vault.mu.RUnlock()
	}
	catalog = append(catalog, a.Jira.CredentialCatalog()...)
	return BuildShareBundle(a.exportPanels(), panelEnv(a.Vault, a.Jira), catalog, a.exportHistory.Peek(), mygo.App.Version())
}

// exportReview is what the export dialog says about the panels to share.
type exportReview struct {
	panels  []*PanelSpec
	checks  []ShareCheck
	blocked bool     // a panel holds a secret's value or a token
	vars    []string // the variables the panels use, "$NAME", sorted
	hosts   []string // the addresses in the panels
}

// reviewExport checks the panels to share, with or without their AI history.
func (a *App) reviewExport(history bool) exportReview {
	r := exportReview{panels: a.exportPanels()}
	env := panelEnv(a.Vault, a.Jira)
	vars := map[string]bool{}
	seenHost := map[string]bool{}
	for _, p := range r.panels {
		chk := CheckForSharing(p, env, history)
		r.checks = append(r.checks, chk)
		r.blocked = r.blocked || chk.Blocked()
		for _, v := range chk.VarUsed {
			if !vars[v] {
				vars[v] = true
				r.vars = append(r.vars, "$"+v)
			}
		}
		for _, h := range chk.Hosts {
			if !seenHost[h] {
				seenHost[h] = true
				r.hosts = append(r.hosts, h)
			}
		}
	}
	sort.Strings(r.vars)
	return r
}

// renderExportDialog shows what leaves the Mac: the panels, the variables the
// receiver needs, the addresses involved – and refuses panels holding a secret.
func (a *App) renderExportDialog() {
	c := ui.Current()
	// what the dialog shows follows the app's state and the history switch
	review := func(body func(r exportReview)) {
		liveOn(a, a.exportHistory.Get, func(history bool) { body(a.reviewExport(history)) })
	}
	blocked := func() bool {
		a.rev.Get()
		return a.reviewExport(a.exportHistory.Get()).blocked
	}
	ui.Dialog(a.showExport, func(panel ui.Element) {
		panel.Key("export")
		dialogWidth(panel, 600)
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(600), s.Gap(12)).Children(func() {
			review(func(r exportReview) {
				title := fmt.Sprintf(T("%d Panels teilen"), len(r.panels))
				if len(r.panels) == 1 {
					title = fmt.Sprintf(T("„%s“ teilen"), r.panels[0].Title)
				}
				ui.Text(title).Style(s.FontSize(18), s.FontWeight(s.Bold))
			})
			ui.Text(T("Als .omacove-Datei oder über die Zwischenablage, z. B. per Chat. Live-Daten und Zugangswerte werden nie mitgegeben – nur die Namen der Variablen.")).
				Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))

			ui.ScrollView().Key("export-list").Style(s.Width(s.Fill), s.MaxHeight(360)).Children(func() {
				review(func(r exportReview) {
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						for i, p := range r.panels {
							chk := r.checks[i]
							ui.Row().Key(fmt.Sprintf("export-p-%d", i)).Style(s.Width(s.Fill), s.Padding(6, 10), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(8), s.Align(s.Center)).Children(func() {
								ui.Text(p.Icon).Style(s.FontSize(15))
								ui.Text(p.Title).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
								switch {
								case len(chk.Leaks) > 0:
									ui.Text(T("⚠ enthält den Wert von $")+strings.Join(chk.Leaks, ", $")).Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger))
								case len(chk.Tokens) > 0:
									ui.Text(T("⚠ enthält einen Token (")+chk.Tokens[0]+")").Style(s.FontSize(11.5), s.TextColor(s.Palette.Danger))
								default:
									pillBadge(string(p.Type), s.Palette.Accent.Alpha(0.15), s.Palette.Accent)
								}
							})
						}
					})
				})
			})

			review(func(r exportReview) {
				if r.blocked {
					ui.Row().Style(s.Width(s.Fill), s.Padding(8, 12), s.Radius(8), s.Background(s.Palette.Danger.Alpha(0.10))).Children(func() {
						ui.Text(T("Markierte Panels enthalten einen Zugangswert im Klartext und werden so nicht geteilt. Ersetze ihn per „Mit KI anpassen“ durch die Variable, z. B. „Nutze $NAME statt des eingetragenen Tokens“.")).
							Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.Width(s.Fill))
					})
				}
				if len(r.vars) > 0 {
					ui.Text(T("Der Empfänger braucht diese Variablen im Tresor (ohne Werte): ")+strings.Join(r.vars, ", ")).Style(s.FontSize(12), s.Width(s.Fill))
				}
				if len(r.hosts) > 0 {
					ui.Text(T("Enthält diese Adressen – prüfe, ob du sie weitergeben möchtest: ")+strings.Join(r.hosts, ", ")).Style(s.FontSize(12), s.TextColor(s.Palette.Warning), s.Width(s.Fill))
				}
			})
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Switch(a.exportHistory, "").Key("export-history")
				ui.Text(T("KI-Verlauf mitgeben (die Sätze, mit denen das Panel entstand)")).Style(s.FontSize(12))
			})

			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Spacer()
				ui.Button(T("Abbrechen")).Key("export-cancel").OnClick(func() {
					a.showExport.Set(false)
				})
				ui.Button(T("In Zwischenablage")).Key("export-clip").Disabled(blocked).OnClick(func() {
					if b, err := a.exportBundle(); err != nil {
						a.toast("⚠️ " + err.Error())
					} else {
						c.WriteClipboard(string(b.Marshal()))
						a.showExport.Set(false)
						a.toast(fmt.Sprintf(T("%d Panel(s) in der Zwischenablage – zum Einfügen: Panels → ⋯ → Aus Zwischenablage importieren"), len(b.Panels)))
					}
				})
				ui.PrimaryButton(T("Als Datei sichern …")).Key("export-file").Disabled(blocked).OnClick(func() {
					a.saveExportFile()
				})
			})
		})
	})
}

// saveExportFile asks where to save; the dialog blocks, so it runs off the UI thread.
func (a *App) saveExportFile() {
	b, err := a.exportBundle()
	if err != nil {
		a.toast("⚠️ " + err.Error())
		return
	}
	data := b.Marshal()
	name := shareFileName(b.Panels)
	a.showExport.Set(false)
	go func() {
		home, _ := os.UserHomeDir()
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:            a.studioWin,
			Title:             T("Panels teilen"),
			DefaultPath:       filepath.Join(home, "Desktop", name),
			Filters:           []mygo.FileFilter{{Name: T("OmaCove-Panels"), Extensions: []string{ShareFileExt}}},
			CreateDirectories: true,
		})
		if err != nil || path == "" {
			return
		}
		if filepath.Ext(path) == "" {
			path += "." + ShareFileExt
		}
		err = os.WriteFile(path, data, 0o644)
		a.updateUI(func() {
			if err != nil {
				a.toast(T("⚠️ Nicht gespeichert: ") + err.Error())
				return
			}
			a.toast(fmt.Sprintf(T("%d Panel(s) gesichert: %s"), len(b.Panels), filepath.Base(path)))
		})
	}()
}

// ---------------------------------------------------------------------------
// Import

// openImportData shows the import preview for a file's or the clipboard's content.
func (a *App) openImportData(data []byte, source string) {
	if a.desktop {
		// reading the widgets' meta evaluates their top-level code (in OmaCove's engine,
		// without commands, network or vault): foreign code, so not on the UI thread, where
		// `while(true){}` would freeze the window
		go func() {
			b, err := ParseShareBundle(data)
			a.updateUI(func() { a.showImportBundle(b, err, source) })
		}()
		return
	}
	b, err := ParseShareBundle(data)
	a.showImportBundle(b, err, source)
}

// showImportBundle opens the import preview for b (on the UI thread).
func (a *App) showImportBundle(b *ShareBundle, err error, source string) {
	if err != nil {
		a.toast(T("⚠️ Import aus ") + source + ": " + err.Error())
		return
	}
	a.importBundle, a.importSource = b, source
	a.showImport.Set(true)
	a.setTab(TabOverview)
	if a.studioWin != nil {
		a.studioWin.Show()
		a.studioWin.Focus()
	}
}

// OpenImportFile is the entry for a .omacove file opened from Finder or dropped on the window.
func (a *App) OpenImportFile(path string) {
	if !a.desktop {
		a.pendingImports = append(a.pendingImports, path) // the window is not there yet
		return
	}
	a.updateUI(func() { // Finder and drop events: repaint with the dialog open
		data, err := os.ReadFile(path)
		if err != nil {
			a.toast("⚠️ " + err.Error())
			return
		}
		a.openImportData(data, filepath.Base(path))
	})
}

// pickImportFile asks for a .omacove file; the dialog blocks, so it runs off the UI thread.
func (a *App) pickImportFile() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  a.studioWin,
			Title:   T("Panels importieren"),
			Filters: []mygo.FileFilter{{Name: T("OmaCove-Panels"), Extensions: []string{ShareFileExt, legacyShareExt, "json"}}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.OpenImportFile(paths[0])
	}()
}

// knownVariables are the names panels get here: vault entries and Jira instances.
func (a *App) knownVariables() map[string]bool {
	known := map[string]bool{}
	for _, kv := range panelEnv(a.Vault, a.Jira) {
		if k, _, ok := strings.Cut(kv, "="); ok {
			known[k] = true
		}
	}
	return known
}

// renderImportDialog previews what would be imported: each panel with the
// command it runs, and which of the variables it needs are set up here.
func (a *App) renderImportDialog() {
	ui.Dialog(a.showImport, func(panel ui.Element) {
		panel.Key("import")
		dialogWidth(panel, 640)
		// made anew for another bundle only, so the code shown stays unfolded
		ui.DynamicOn(func() *ShareBundle { a.rev.Get(); return a.importBundle }, func(b *ShareBundle) {
			if b != nil {
				a.renderImportContent(b)
			}
		})
	})
}

func (a *App) renderImportContent(b *ShareBundle) {
	ui.Column().Style(s.Width(s.Fill), s.MaxWidth(640), s.Gap(12)).Children(func() {
		title := fmt.Sprintf(T("%d Widgets importieren"), len(b.Panels))
		if len(b.Panels) == 1 {
			title = fmt.Sprintf(T("„%s“ importieren"), b.Panels[0].Title)
		}
		ui.Text(title).Style(s.FontSize(18), s.FontWeight(s.Bold))
		src := T("Aus ") + a.importSource
		if b.AppVersion != "" {
			src += T(" · erstellt mit OmaCove ") + b.AppVersion
		}
		ui.Text(src).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))

		ui.Row().Style(s.Width(s.Fill), s.Padding(8, 12), s.Radius(8), s.Background(s.Palette.Warning.Alpha(0.12))).Children(func() {
			ui.Text(T("Widgets führen Befehle auf deinem Mac aus. Sieh dir den Code an, bevor du importierst – sie kommen aufs Dashboard, Desktop und Menüleiste schaltest du selbst ein.")).
				Style(s.FontSize(12), s.Width(s.Fill))
		})

		ui.ScrollView().Key("import-list").Style(s.Width(s.Fill), s.MaxHeight(380)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				for i, p := range b.Panels {
					ui.Column().Key(fmt.Sprintf("import-p-%d", i)).Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Gap(6)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							ui.Text(p.Icon).Style(s.FontSize(16))
							ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
								ui.Text(p.Title).Style(s.FontSize(13), s.FontWeight(s.Bold), s.SingleLine(true))
								if p.Subtitle != "" {
									ui.Text(p.Subtitle).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
								}
							})
							pillBadge(string(p.Type), s.Palette.Accent.Alpha(0.15), s.Palette.Accent)
						})
						if code := strings.TrimSpace(p.Source); code != "" {
							ui.Collapsible(fmt.Sprintf(T("Code ansehen (%d Zeilen)"), strings.Count(code, "\n")+1), ui.NewSignal(false), func() {
								codeBlock(code)
							})
						} else if cmd := strings.TrimSpace(p.Command); cmd != "" {
							ui.Collapsible(fmt.Sprintf(T("Befehl ansehen (%d Zeilen, alle %d s)"), strings.Count(cmd, "\n")+1, p.RefreshSeconds), ui.NewSignal(false), func() {
								codeBlock(cmd)
							})
						}
						if n := len(p.PromptHistory); n > 0 {
							ui.Textf(T("KI-Verlauf: %d Schritte – „%s“"), n, truncateStr(p.PromptHistory[0].Prompt, 80)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
						}
					})
				}
			})
		})

		if len(b.Variables) > 0 {
			ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
				ui.Text(T("Benötigte Variablen")).Style(s.FontSize(12), s.FontWeight(s.Bold))
				a.live(func() { // the vault may get them while the dialog is open
					known := a.knownVariables()
					for i, v := range b.Variables {
						ui.Row().Key(fmt.Sprintf("import-v-%d", i)).Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
							if known[v.Name] {
								ui.Text("✓").Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(s.Palette.Success), s.Width(14))
							} else {
								ui.Text("⚠").Style(s.FontSize(12), s.TextColor(s.Palette.Warning), s.Width(14))
							}
							ui.Text("$"+v.Name).Style(s.Font("monospace"), s.FontSize(11.5))
							hint := v.Description
							if !known[v.Name] {
								hint = T("fehlt – unter Einstellungen → Tresor anlegen")
								if v.Description != "" {
									hint += " (" + v.Description + ")"
								}
							}
							ui.Text(hint).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
						})
					}
				})
			})
		}

		ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Spacer()
			ui.Button(T("Abbrechen")).Key("import-cancel").OnClick(func() {
				a.showImport.Set(false)
			})
			ui.PrimaryButton(T("Importieren")).Key("import-ok").OnClick(a.do(func() {
				a.importPanels(b)
			}))
		})
	})
}

// importPanels adds the bundle's panels, switched off and with IDs of their own.
func (a *App) importPanels(b *ShareBundle) {
	var last string
	for _, src := range b.Panels {
		p := *src
		p.ID = a.uniquePanelID(p.ID, p.Title)
		p.Enabled, p.PinnedFloating = false, false
		p.PromptHistory = append(append([]PromptStep(nil), src.PromptHistory...), PromptStep{
			Step: len(src.PromptHistory) + 1, Prompt: T("Importiert aus ") + a.importSource,
			Provider: "import", Timestamp: time.Now().Format("15:04:05"),
		})
		// not allowed by importing: its code waits in the review box, shown in full with the
		// vault variables it gets
		_ = SavePanel(a.Config.PanelsDir, &p)
		a.panels = append(a.panels, &p)
		last = p.ID
	}
	a.syncAllPanelRuntimes()
	if last != "" {
		a.selectPanel(last)
	}
	a.showImport.Set(false)
	a.importBundle = nil
	a.toast(fmt.Sprintf(T("%d Widget(s) importiert – sie laufen erst, wenn du ihren Code freigibst"), len(b.Panels)))
}

// uniquePanelID keeps id when it is free, else derives a free one.
func (a *App) uniquePanelID(id, title string) string {
	base := strings.TrimSpace(id)
	if base == "" {
		base = Slugify(title)
	}
	if a.findPanel(base) == nil {
		return base
	}
	for n := 2; ; n++ {
		if cand := fmt.Sprintf("%s-%d", base, n); a.findPanel(cand) == nil {
			return cand
		}
	}
}

// importFromClipboard previews the panels on the clipboard (text copied from a chat, say).
func (a *App) importFromClipboard() {
	a.openImportData([]byte(mygo.Clipboard.ReadText()), T("der Zwischenablage"))
}
