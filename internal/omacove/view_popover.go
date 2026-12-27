package omacove

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const actionTimeout = 30 * time.Second

// renderNativePanelPopover renders a PanelSpec of Type == "native": in the menu bar
// popover, the desktop widget and the preview of the main window.
// onClose, when not nil, adds a ✕ button to the header (menu bar popover and desktop widget).
// It follows the app's state itself: its parts are live sections, and the panel's
// runtime, when given, says which version of the panel shows (a panel replaced by
// Prompt 2 shows its new one).
func (a *App) renderNativePanelPopover(p *PanelSpec, rt *panelRuntime, onClose func()) {
	if p == nil {
		return
	}
	type shown struct {
		p    *PanelSpec
		kind string
	}
	ui.DynamicOn(func() shown {
		a.rev.Get()
		spec := p
		if rt != nil && rt.spec != nil {
			spec = rt.spec
		}
		return shown{spec, spec.BuiltinKind}
	}, func(v shown) {
		// The modules keep their own live sections, so their inputs keep the focus.
		switch v.kind {
		case BuiltinJiraQuickAccess:
			a.renderJiraQuickAccessModule(v.p, onClose)
		case BuiltinJiraActivity:
			a.renderJiraActivityModule(v.p, onClose)
		case BuiltinJiraWeek:
			a.renderJiraWeekModule(v.p, onClose)
		case BuiltinAgentUsage:
			a.renderAgentUsageModule(v.p, onClose)
		default:
			a.renderPanelData(v.p, onClose)
		}
	})
}

// renderPanelData is a panel of its own command: its metrics, rows and actions.
func (a *App) renderPanelData(p *PanelSpec, onClose func()) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(14), s.Gap(10)).Children(func() {
		// Header: what it is and how it is doing
		a.panelHeader(ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)), p).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				a.live(func() {
					ui.Text(p.Icon+" "+T(p.Title)).Style(s.FontSize(14), s.FontWeight(s.Bold), s.SingleLine(true))
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						status, text := a.panelStatusLine(p)
						statusDot(status)
						ui.Text(text).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					})
				})
			})
			ui.Button("↻").Key("pop-ref-" + p.ID).Tooltip(T("Jetzt aktualisieren")).OnClick(a.do(func() {
				a.refreshPanelAsync(p, "")
			}))
			closeButton("pop-close-"+p.ID, onClose)
		})

		a.live(func() {
			if p.Subtitle != "" {
				ui.Text(T(p.Subtitle)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			}
		})

		// Scrollable body for metrics & rows so long lists never clip inside tiles or popovers
		ui.ScrollView().Key("pop-scroll-"+p.ID).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				a.live(func() {
					// Metrics (two per row)
					if len(p.Metrics) > 0 {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
							for idx, m := range p.Metrics {
								mBg, mFg := statusColors(paletteTheme, m.Status)
								ui.Column().Key(fmt.Sprintf("m-%s-%d", p.ID, idx)).
									Style(s.Grow(1), s.MinWidth(150), s.Padding(10), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Background), s.Gap(4)).Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
										ui.Text(m.Label).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true))
										if m.Unit != "" {
											pillBadge(m.Unit, mBg, mFg)
										}
									})
									ui.Text(m.Value).Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(mFg))
									if m.Progress > 0 {
										pct := m.Progress
										if pct > 100 {
											pct = 100
										}
										ui.Row().Style(s.Width(s.Fill), s.Height(5), s.Radius(3), s.Background(s.Palette.Border), s.Overflow(s.Clip)).Children(func() {
											ui.Row().Style(s.Grow(float32(pct)), s.Basis(0), s.Height(s.Fill), s.Radius(3), s.Background(mFg))
											if rem := 100 - pct; rem > 0 {
												ui.Row().Style(s.Grow(float32(rem)), s.Basis(0), s.Height(s.Fill))
											}
										})
									}
								})
							}
						})
					}

					// Rows (each may link to a URL, as the mydealz deals do)
					if len(p.Rows) > 0 {
						ui.Column().Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Background), s.Gap(6)).Children(func() {
							for idx, r := range p.Rows {
								rBg, rFg := statusColors(paletteTheme, r.Status)
								ui.Row().Key(fmt.Sprintf("r-%s-%d", p.ID, idx)).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
									ui.Text(r.Left).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true))
									if r.URL != "" {
										ui.Link(r.Right, r.URL).Key(fmt.Sprintf("rl-%s-%d", p.ID, idx)).Style(s.FontSize(11.5)) // opens the URL itself
									} else {
										ui.Text(r.Right).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.SingleLine(true))
									}
									if r.Badge != "" {
										pillBadge(r.Badge, rBg, rFg)
									}
								})
							}
						})
					}
				})
			})
		})

		// Actions of the panel
		a.live(func() {
			if len(p.Actions) == 0 {
				return
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
				for idx, act := range p.Actions {
					key := fmt.Sprintf("act-%s-%d", p.ID, idx)
					run := a.do(func() { a.runPanelAction(p, act) })
					if act.Style == "primary" {
						ui.PrimaryButton(act.Label).Key(key).OnClick(run)
					} else {
						ui.Button(act.Label).Key(key).OnClick(run)
					}
				}
			})
		})
	})
}

// runPanelAction runs an action button's command (with a timeout and error feedback) and opens its URL.
func (a *App) runPanelAction(p *PanelSpec, act PanelAction) {
	if act.Command != "" && a.isHeld(p) {
		a.toast(fmt.Sprintf(T("„%s“ wartet auf deine Freigabe im Hauptfenster"), p.Title))
		return
	}
	if act.Command != "" {
		logf("panel", "%s: action %q", p.ID, act.Label)
		env := a.widgetVaultEnv(p.ID, commandFingerprint(p))
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, scriptShell(), "-c", act.Command)
			cmd.Env = append(cmd.Environ(), env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				detail := maskSecrets(firstLines(strings.TrimSpace(string(out)), 1, 140))
				if ctx.Err() == context.DeadlineExceeded {
					detail = fmt.Sprintf(T("nach %d s abgebrochen"), int(actionTimeout.Seconds()))
				} else if detail == "" {
					detail = err.Error()
				}
				logf("panel", "%s: action %q failed: %v (%s)", p.ID, act.Label, err, detail)
				a.updateUI(func() {
					a.toast(fmt.Sprintf(T("Aktion „%s“ fehlgeschlagen: %s"), act.Label, detail))
				})
			}
		}()
	}
	if act.URL != "" {
		_ = mygo.Shell.OpenExternal(act.URL)
	}
}
