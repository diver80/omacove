package omacove

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// aiRunTimeout bounds one create or refine run, image preparation and first data refresh included.
const aiRunTimeout = 3 * time.Minute

// aiRunMaxOutput is how much of the AI's output the dialog keeps (the end of it).
const aiRunMaxOutput = 60_000

// aiRun is one AI create or refine run as the "KI arbeitet" dialog shows it.
// The run's goroutine writes it, the UI reads it: mu guards the fields.
type aiRun struct {
	mu       sync.Mutex
	title    string
	started  time.Time
	ended    time.Time
	steps    []aiStep
	output   strings.Builder
	errText  string
	quotaErr bool
	canceled bool
	done     bool
	result   *aiRunResult
	cancel   context.CancelFunc
	agent    *agentInfo // a coding agent's background run (agent_run.go)
	nOut     int        // bytes of output written so far (the kept output is cut to its end)

	pending atomic.Bool        // a repaint is scheduled
	tick    *ui.Signal[uint64] // counts the repaints: the dialog's sections follow it (main thread)
}

type aiStep struct {
	at   time.Duration // since the run started
	text string
}

// aiRunResult is what a successful run produced, prepared for display.
type aiRunResult struct {
	verb   string // "erstellt" or "angepasst"
	panels []aiResultPanel
}

type aiResultPanel struct {
	id, icon, title, subtitle, kind string
	refresh                         int
	command                         string
	actions                         [][2]string // label, command or URL
	metrics, rows, htmlBytes        int
	badge, status                   string
	firstOutput                     string // what the command printed on its first run
	checkErr                        string
}

func summarizePanel(p *PanelSpec, checkErr error) aiResultPanel {
	r := aiResultPanel{
		id: p.ID, icon: p.Icon, title: p.Title, subtitle: p.Subtitle, kind: "Native",
		refresh: p.RefreshSeconds, command: strings.TrimSpace(p.Command),
		metrics: len(p.Metrics), rows: len(p.Rows), htmlBytes: len(p.HTML),
		badge: p.BadgeText, status: p.Status,
		firstOutput: truncateStr(strings.TrimSpace(p.LastCommandOut), 600),
	}
	switch p.Type {
	case PanelTypeHTML:
		r.kind = "HTML"
	case PanelTypeJSX:
		r.kind = "Widget"
	}
	for _, a := range p.Actions {
		target := a.Command
		if target == "" {
			target = a.URL
		}
		r.actions = append(r.actions, [2]string{a.Label, target})
	}
	if checkErr != nil {
		r.checkErr = checkErr.Error()
	}
	return r
}

type aiRunView struct {
	title, output, errText   string
	written                  int // bytes of output written so far
	steps                    []aiStep
	elapsed                  time.Duration
	done, canceled, quotaErr bool
	result                   *aiRunResult
	agent                    *agentInfo
}

func (r *aiRun) snapshot() aiRunView {
	r.mu.Lock()
	defer r.mu.Unlock()
	end := r.ended
	if !r.done {
		end = time.Now()
	}
	return aiRunView{
		title: r.title, output: r.output.String(), errText: r.errText, written: r.nOut,
		steps: append([]aiStep(nil), r.steps...), elapsed: end.Sub(r.started),
		done: r.done, canceled: r.canceled, quotaErr: r.quotaErr, result: r.result, agent: r.agent,
	}
}

// isStep reports whether a progress step's text was written from format (a text of
// progressStep, up to its first verb), in the language shown.
func isStep(text, format string) bool {
	return strings.HasPrefix(text, strings.SplitN(T(format), "%", 2)[0])
}

// progress estimates how far the run is, 0..1, from its steps, the streamed
// output and the time: the AI's answer length is unknown up front.
func (v aiRunView) progress() float64 {
	if v.done {
		return 1
	}
	p := 0.04
	sent, answered, checking := false, false, false
	for _, s := range v.steps {
		switch {
		case isStep(s.text, "Anfrage an %s gesendet (%d Zeichen)"):
			sent = true
		case isStep(s.text, "Antwort erhalten nach %d s (%d Zeichen)"):
			answered = true
		case isStep(s.text, "Führe den Befehl von „%s“ zum ersten Mal aus …"), isStep(s.text, "Führe den geänderten Befehl aus …"), isStep(s.text, "Prüfe „%s“ …"):
			checking = true
		}
	}
	switch {
	case checking:
		p = 0.92
	case answered:
		p = 0.85
	case sent && v.output != "":
		p = 0.15 + 0.68*(1-math.Exp(-float64(len(v.output))/2500))
	case sent:
		p = 0.1 + 0.6*(1-math.Exp(-v.elapsed.Seconds()/40))
	}
	return p
}

// startAIRun opens the dialog for a new run and returns the context the AI
// calls report to. finish must be called when the run ends.
func (a *App) startAIRun(title string) (context.Context, *aiRun) {
	return a.startAIRunFor(title, aiRunTimeout)
}

// startAIRunFor is startAIRun for a run that may take up to timeout.
func (a *App) startAIRunFor(title string, timeout time.Duration) (context.Context, *aiRun) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	r := &aiRun{title: title, started: time.Now(), cancel: cancel, tick: ui.NewSignal(uint64(0))}
	ctx = WithAIProgress(ctx, &AIProgress{
		Step: func(s string) {
			r.mu.Lock()
			r.steps = append(r.steps, aiStep{at: time.Since(r.started), text: s})
			r.mu.Unlock()
			a.repaintAIRun(r)
		},
		Output: func(s string) {
			r.mu.Lock()
			r.output.WriteString(s)
			r.nOut += len(s)
			if r.output.Len() > aiRunMaxOutput*2 {
				tail := r.output.String()[r.output.Len()-aiRunMaxOutput:]
				r.output.Reset()
				r.output.WriteString("…" + tail)
			}
			r.mu.Unlock()
			a.repaintAIRun(r)
		},
	})
	a.aiRun = r
	a.aiRunSeen = 0
	a.aiRunShowRaw.Set(false)
	a.aiRunExpanded.Set(false)
	a.showAIRun.Set(true)
	a.touch()
	// the elapsed time ticks while the AI is silent
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for range t.C {
			r.mu.Lock()
			done := r.done
			r.mu.Unlock()
			if done {
				return
			}
			a.repaintAIRun(r)
		}
	}()
	return ctx, r
}

// repaintAIRun schedules one repaint for a burst of progress (streamed text comes in many small pieces).
// It moves only the run's tick, which the dialog's sections follow, not the
// whole app's state (touch).
func (a *App) repaintAIRun(r *aiRun) {
	if !r.pending.CompareAndSwap(false, true) {
		return
	}
	go func() {
		time.Sleep(80 * time.Millisecond)
		r.pending.Store(false)
		bump := func() { r.tick.Set(r.tick.Peek() + 1) }
		if a.studioWin != nil && !a.studioWin.IsDestroyed() {
			a.studioWin.Update(bump)
		} else {
			mygo.RunOnMain(bump)
		}
	}()
}

// written is how many bytes of output the run got so far.
func (r *aiRun) written() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.nOut
}

// isDone reports whether the run ended.
func (r *aiRun) isDone() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done
}

// finish ends the run; on the UI thread. The dialog stays open until OK.
func (r *aiRun) finish(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = true
	r.ended = time.Now()
	r.cancel()
	if err != nil {
		if r.canceled {
			r.errText = T("Abgebrochen.")
		} else {
			r.quotaErr = IsQuotaError(err)
			r.errText = errText(err)
		}
	}
}

// setResult records what a successful run produced; checks[i] is panels[i]'s check error.
func (r *aiRun) setResult(verb string, panels []*PanelSpec, checks []error) {
	res := &aiRunResult{verb: verb}
	for i, p := range panels {
		var err error
		if i < len(checks) {
			err = checks[i]
		}
		res.panels = append(res.panels, summarizePanel(p, err))
	}
	r.mu.Lock()
	r.result = res
	r.mu.Unlock()
}

func (r *aiRun) requestCancel() {
	r.mu.Lock()
	r.canceled = true
	r.mu.Unlock()
	r.cancel()
}

// prettyAIOutput indents the JSON in an AI answer (inside ``` fences or plain) for reading.
func prettyAIOutput(raw string) string {
	s := strings.TrimSpace(raw)
	i := strings.IndexAny(s, "[{")
	j := strings.LastIndexAny(s, "]}")
	if i < 0 || j <= i {
		return raw
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(s[i:j+1]), "", "  "); err != nil {
		return raw
	}
	return buf.String()
}

// renderAIRunDialog shows what the AI is doing. "Protokoll" shows its steps
// and streamed answer, "Nur Fortschritt" a progress bar; both end with the
// formatted result and stay open until OK.
//
// The dialog is made once per run; its parts follow the run in sections of
// their own (runLive), so a piece of streamed text remakes the answer only,
// and the reply to a coding agent keeps its focus.
func (a *App) renderAIRunDialog() {
	ui.Dialog(a.showAIRun, func(panel ui.Element) {
		panel.Key("ai-run")
		dialogWidth(panel, 720)
		ui.DynamicOn(func() *aiRun { a.rev.Get(); return a.aiRun }, func(r *aiRun) {
			if r != nil {
				a.renderAIRunContent(r)
			}
		})
	})
}

// runLive makes body with r's state, and makes it anew when key's value of
// that state changes: key runs again on each repaint of the run and on each
// touch of the app.
func runLive[K comparable](a *App, r *aiRun, key func(v aiRunView) K, body func(v aiRunView)) {
	ui.DynamicOn(func() K {
		a.rev.Get()
		r.tick.Get()
		return key(r.snapshot())
	}, func(K) { body(r.snapshot()) })
}

// aiRunCompact reports whether the dialog shows the progress bar in place of the log.
func (a *App) aiRunCompact() bool {
	a.rev.Get()
	return a.Config.AIRunView == AIRunViewProgress && !a.aiRunExpanded.Get()
}

func (a *App) renderAIRunContent(r *aiRun) {
	c := ui.Current()
	// what the run's state reads, followed: for Show and bindings
	state := func() aiRunView {
		a.rev.Get()
		r.tick.Get()
		return r.snapshot()
	}
	ui.Column().Style(style.Width(style.Fill), style.MaxWidth(720), style.Gap(12)).Children(func() {
		type headerKey struct {
			sec       int
			done      bool
			err       string
			hasResult bool
		}
		runLive(a, r, func(v aiRunView) headerKey {
			return headerKey{int(v.elapsed.Seconds()), v.done, v.errText, v.result != nil}
		}, a.renderAIRunHeader)

		var end ui.Element
		ui.ScrollView().Key("ai-run-body").Style(style.Width(style.Fill), style.MaxHeight(540)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
				ui.Show(a.aiRunCompact, func() {
					a.renderAIRunProgress(state)
				}, func() {
					type stepsKey struct {
						n    int
						done bool
					}
					runLive(a, r, func(v aiRunView) stepsKey { return stepsKey{len(v.steps), v.done} }, a.renderAIRunSteps)
				})

				type errKey struct {
					err   string
					quota bool
					rev   uint64
				}
				runLive(a, r, func(v aiRunView) errKey { return errKey{v.errText, v.quotaErr, a.rev.Peek()} }, a.renderAIRunError)

				type resultKey struct {
					res *aiRunResult
					raw bool
				}
				runLive(a, r, func(v aiRunView) resultKey { return resultKey{v.result, a.Config.AIOutputRaw} }, func(v aiRunView) {
					if v.result == nil {
						return
					}
					for i, p := range v.result.panels {
						a.renderAIResultPanel(fmt.Sprintf("ai-res-%d", i), p)
					}
				})

				ui.Show(func() bool { return !a.aiRunCompact() }, func() {
					a.renderAIRunOutput(r)
				})

				// read the agent's answer, then reply below it
				ui.Show(func() bool { v := state(); return v.agent != nil && v.done }, func() {
					a.renderAgentFollowUp(r)
				})

				end = ui.Column().Key("ai-run-end").Style(style.Height(1), style.Width(style.Fill))
			})
		})
		// follow the answer as it streams in
		ui.Watch(func() int { r.tick.Get(); return r.written() }, func(n, _ int) {
			if !r.isDone() && n != a.aiRunSeen {
				a.aiRunSeen = n
				end.ScrollIntoView(ui.ScrollIntoViewOptions{})
			}
		})

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Show(a.aiRunCompact, func() {
				textButton("ai-run-expand", T("Protokoll anzeigen"), func() { a.aiRunExpanded.Set(true) })
			})
			ui.Show(func() bool { return !a.aiRunCompact() && state().output != "" }, func() {
				ui.Button(T("Ausgabe kopieren")).Key("ai-run-copy").Tooltip(T("Als eingerücktes JSON, wenn die Antwort gültiges JSON ist")).OnClick(func() {
					c.WriteClipboard(prettyAIOutput(r.snapshot().output))
					a.toast(T("Ausgabe kopiert"))
				})
			})
			ui.Spacer()
			ui.Show(func() bool { return !state().done }, func() {
				ui.Button(T("Im Hintergrund")).Key("ai-run-hide").Tooltip(T("Die KI arbeitet weiter; oben rechts wieder öffnen")).OnClick(func() {
					a.showAIRun.Set(false)
				})
				ui.Button(T("Abbrechen")).Key("ai-run-cancel").OnClick(func() {
					r.requestCancel()
				})
			}, func() {
				ok := func() { a.showAIRun.Set(false) }
				ui.PrimaryButton("OK").Key("ai-run-ok").OnClick(ok)
				ui.Shortcut(0, ui.KeyEnter, ok)
			})
		})
	})
}

func (a *App) renderAIRunHeader(v aiRunView) {
	title := v.title
	if v.done && v.errText == "" && v.result != nil {
		n := len(v.result.panels)
		if n == 1 {
			title = fmt.Sprintf(T("„%s“ %s"), v.result.panels[0].title, v.result.verb)
		} else {
			title = fmt.Sprintf("%d Panels %s", n, v.result.verb)
		}
	}
	ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
		switch {
		case !v.done:
			ui.Spinner().Style(style.Width(18), style.Height(18))
		case v.errText != "":
			ui.Text("⚠️").Style(style.FontSize(17))
		default:
			ui.Text("✓").Style(style.FontSize(18), style.FontWeight(style.Bold), style.TextColor(style.Palette.Success))
		}
		ui.Text(title).Style(style.FontSize(16), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		ui.Text(formatSeconds(v.elapsed)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	})
}

// renderAIRunError shows why the run failed and, when the AI's quota ran out, the ways on.
func (a *App) renderAIRunError(v aiRunView) {
	if v.errText == "" {
		return
	}
	ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(style.Palette.Danger.Alpha(0.10)), style.Gap(8)).Children(func() {
		ui.Text(v.errText).Style(style.FontSize(12), style.TextColor(style.Palette.Danger), style.Width(style.Fill)).Selectable()
		if !v.quotaErr {
			return
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			if CanFallbackToClaudeCLI(a.Config) && a.lastAIRetry != nil {
				ui.PrimaryButton(T("Mit Claude CLI wiederholen & als Standard setzen")).Key("ai-retry-claude").OnClick(a.do(func() {
					a.switchToClaudeCLIAndRetry()
				}))
			}
			ui.Button(T("KI-Einstellungen öffnen")).Key("ai-open-settings").OnClick(func() {
				a.showAIRun.Set(false)
				a.setTab(TabSettings)
			})
		})
	})
}

// renderAIRunProgress is the compact view: a bar and the current step, which
// follow the run without being made anew.
func (a *App) renderAIRunProgress(state func() aiRunView) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		ui.ProgressBar(func() float64 { return state().progress() }).Style(style.Width(style.Fill))
		ui.Text(func() string {
			v := state()
			current := T("Starte …")
			if n := len(v.steps); n > 0 {
				current = v.steps[n-1].text
			}
			if v.done {
				current = T("Fertig.")
				if v.errText != "" {
					current = T("Fehlgeschlagen.")
				}
			}
			return current
		}).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Width(style.Fill), style.SingleLine(true))
	})
}

// renderAIRunSteps lists the steps with their time; the last one spins while the run lasts.
func (a *App) renderAIRunSteps(v aiRunView) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
		for i, s := range v.steps {
			last := i == len(v.steps)-1
			ui.Row().Key(fmt.Sprintf("ai-step-%d", i)).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Row().Style(style.Width(16), style.Justify(style.Center)).Children(func() {
					if last && !v.done {
						ui.Spinner().Style(style.Width(12), style.Height(12))
					} else {
						ui.Text("✓").Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.Success))
					}
				})
				ui.Text(s.text).Style(style.FontSize(12), style.Grow(1), style.MinWidth(0))
				ui.Text("+"+formatSeconds(s.at)).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Font("monospace"))
			})
		}
	})
}

// renderAIRunOutput shows the AI's answer: live while it streams, then
// indented and folded away below the formatted result. Its frame (title,
// view switch) is made anew only as the run's phase changes; the answer
// inside it as the text grows.
func (a *App) renderAIRunOutput(r *aiRun) {
	type outKey struct {
		agent, done, empty, hasResult, json, raw bool
	}
	runLive(a, r, func(v aiRunView) outKey {
		return outKey{v.agent != nil, v.done, v.output == "", v.result != nil, isJSONText(v.output), a.Config.AIOutputRaw}
	}, func(v aiRunView) {
		raw := a.Config.AIOutputRaw
		answer := func() {
			runLive(a, r, func(v aiRunView) int { return v.written }, func(v aiRunView) {
				a.renderJSONAnswer("ai-answer", v.output, raw)
			})
		}
		header := func(label string) {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Grow(1))
				a.renderOutputViewSwitch(v.output)
			})
		}
		if v.agent != nil { // a coding agent writes prose; its files come through the folder
			answer = func() {
				runLive(a, r, func(v aiRunView) int { return v.written }, func(v aiRunView) {
					ui.Text(strings.TrimSpace(v.output)).Style(style.FontSize(12.5), style.Width(style.Fill)).Selectable()
				})
			}
			if v.done && v.output != "" {
				header(T("Antwort der KI"))
				answer()
				return
			}
		}
		switch {
		case !v.done && v.output == "":
			ui.Text(T("Warte auf die erste Ausgabe der KI …")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		case !v.done:
			header(T("Antwort der KI (live)"))
			answer()
		case v.output == "":
		case v.result != nil:
			ui.Collapsible(T("Antwort der KI"), a.aiRunShowRaw, func() {
				ui.Row().Style(style.Width(style.Fill)).Children(func() {
					ui.Spacer()
					a.renderOutputViewSwitch(v.output)
				})
				answer()
			})
		default:
			header(T("Antwort der KI"))
			answer()
		}
	})
}

// renderOutputViewSwitch switches the AI's answer between tables ("Aufbereitet")
// and indented JSON; the choice is kept in the settings.
func (a *App) renderOutputViewSwitch(output string) {
	if !isJSONText(output) {
		return
	}
	idx := 0
	if a.Config.AIOutputRaw {
		idx = 1
	}
	sel := ui.NewSignal(idx)
	ui.Segmented(sel, T("Aufbereitet"), "JSON").Key("ai-out-view").OnChange(a.do(func() {
		a.Config.AIOutputRaw = sel.Peek() == 1
		_ = SaveConfig(a.ConfigPath, a.Config)
	}))
}

// renderAIResultPanel shows one created or changed panel: what it shows, its command and its first run.
func (a *App) renderAIResultPanel(key string, p aiResultPanel) {
	label := func(s string) {
		ui.Text(s).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
	}
	code := func(text string) {
		ui.Column().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.Background(style.Palette.Background)).Children(func() {
			ui.Text(text).Style(style.Font("monospace"), style.FontSize(11), style.Width(style.Fill)).Selectable()
		})
	}
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(12, 14), style.Radius(10), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Surface), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(p.icon).Style(style.FontSize(18))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
				ui.Text(p.title).Style(style.FontSize(14), style.FontWeight(style.Bold), style.SingleLine(true))
				if p.subtitle != "" {
					ui.Text(p.subtitle).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				}
			})
			pillBadge(p.kind, style.Palette.Accent.Alpha(0.15), style.Palette.Accent)
		})

		var facts []string
		if p.refresh > 0 {
			facts = append(facts, fmt.Sprintf(T("aktualisiert alle %d s"), p.refresh))
		}
		if p.kind == "HTML" {
			facts = append(facts, fmt.Sprintf("HTML %d KB", (p.htmlBytes+1023)/1024))
		} else {
			facts = append(facts, fmt.Sprintf(T("%d Kennzahlen · %d Zeilen"), p.metrics, p.rows))
		}
		if n := len(p.actions); n > 0 {
			facts = append(facts, fmt.Sprintf(T("%d Aktionen"), n))
		}
		ui.Text(strings.Join(facts, " · ")).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))

		if p.command != "" {
			label(T("BEFEHL"))
			code(p.command)
			label(T("ERSTER ABRUF"))
			bg, fg := statusColors(paletteTheme, p.status)
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				switch {
				case p.checkErr != "":
					ui.Text("⚠ "+p.checkErr).Style(style.FontSize(12), style.TextColor(style.Palette.Danger), style.Grow(1), style.MinWidth(0))
				case p.badge != "":
					pillBadge(p.badge, bg, fg)
				}
			})
			if p.firstOutput != "" {
				a.renderJSONAnswer(key+"-first", p.firstOutput, a.Config.AIOutputRaw)
			}
		}
		if len(p.actions) > 0 {
			label(T("AKTIONEN"))
			for i, act := range p.actions {
				ui.Row().Key(fmt.Sprintf("%s-act-%d", key, i)).Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					ui.Text(act[0]).Style(style.FontSize(12), style.Width(170), style.SingleLine(true))
					ui.Text(act[1]).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				})
			}
		}
		a.live(func() {
			q := a.findPanel(p.id)
			if q == nil || !a.isHeld(q) {
				return
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(T("Läuft erst nach deiner Freigabe – prüfe den Code im Hauptfenster.")).Style(style.FontSize(12), style.Grow(1), style.MinWidth(0))
				ui.PrimaryButton(T("Code prüfen")).Key(key + "-review").OnClick(func() {
					a.showAIRun.Set(false)
					a.selectPanel(q.ID)
					a.setTab(TabOverview)
					a.showStudio()
				})
			})
		})
	})
}

// formatSeconds prints a duration as "7 s" or "1:05 min".
func formatSeconds(d time.Duration) string {
	s := int(d.Seconds())
	if s < 60 {
		return fmt.Sprintf("%d s", s)
	}
	return fmt.Sprintf("%d:%02d min", s/60, s%60)
}

// ---------------------------------------------------------------------------
// Image attachments for the create dialog and the refine box.

// renderImageAttachments shows the attached images with a remove button each,
// and a button to add more. Dropping and pasting are wired by the caller. It
// follows *imgs in a live section of its own.
func (a *App) renderImageAttachments(key string, imgs *[]string) {
	a.live(func() {
		ui.Row().Key(key).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			for i, path := range *imgs {
				ui.Column().Key(fmt.Sprintf("%s-img-%d", key, i)).Style(style.Gap(2), style.Align(style.Center)).Children(func() {
					ui.Row().Style(style.Width(72), style.Height(54), style.Radius(6), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Background), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						if src := a.thumbnail(path); src != nil {
							ui.Image(func() ui.ImageSource { return src }).Style(style.Width(70), style.Height(52))
						} else {
							ui.Text("🖼").Style(style.FontSize(20))
						}
					})
					ui.Row().Style(style.Gap(2), style.Align(style.Center)).Children(func() {
						ui.Text(truncateStr(filepath.Base(path), 12)).Style(style.FontSize(10), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						idx := i
						ui.Button("✕").Key(fmt.Sprintf("%s-rm-%d", key, i)).Tooltip(T("Bild entfernen")).OnClick(a.do(func() {
							if idx < len(*imgs) {
								*imgs = append((*imgs)[:idx:idx], (*imgs)[idx+1:]...)
							}
						}))
					})
				})
			}
			if len(*imgs) < MaxAIImages {
				ui.Button(T("📎 Bild …")).Key(key + "-add").Tooltip(T("Screenshot, Mockup oder Beispiel für die KI – auch per Drag & Drop oder ⌘V")).OnClick(func() {
					a.pickImages(imgs)
				})
				if len(*imgs) == 0 && !isMobile() {
					ui.Text(T("Bilder auch hineinziehen oder mit ⌘V einfügen")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
				}
			}
		})
	})
}

// thumbnail returns a decoded preview of path, cached; nil for formats the UI can't draw (HEIC).
func (a *App) thumbnail(path string) ui.ImageSource {
	if a.thumbs == nil {
		a.thumbs = map[string]ui.ImageSource{}
	}
	if src, ok := a.thumbs[path]; ok {
		return src
	}
	var src ui.ImageSource
	if img, err := LoadAIImage(path); err == nil {
		src, _ = ui.DecodeImage(img.Data)
	}
	a.thumbs[path] = src
	return src
}

// addImages appends image paths to imgs, skipping duplicates, other files and those over the limit.
func (a *App) addImages(imgs *[]string, paths []string) {
	skipped := 0
	for _, p := range paths {
		dup := false
		for _, have := range *imgs {
			dup = dup || have == p
		}
		switch {
		case dup:
		case !IsImageFile(p) || len(*imgs) >= MaxAIImages:
			skipped++
		default:
			*imgs = append(*imgs, p)
		}
	}
	if skipped > 0 {
		a.toast(fmt.Sprintf(T("%d Datei(en) übersprungen – nur Bilder, höchstens %d"), skipped, MaxAIImages))
	}
	a.touch() // the attachments show the images (renderImageAttachments)
}

// pickImages asks for image files; the dialog blocks, so it runs off the UI thread.
func (a *App) pickImages(imgs *[]string) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   a.studioWin,
			Title:    T("Bilder für die KI"),
			Multiple: true,
			Filters:  []mygo.FileFilter{{Name: T("Bilder"), Extensions: []string{"png", "jpg", "jpeg", "gif", "heic", "heif", "webp", "tiff", "bmp"}}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.updateUI(func() { a.addImages(imgs, paths) })
	}()
}

// pasteImage takes an image from the clipboard (⌘V in a prompt field holding no text).
func (a *App) pasteImage(imgs *[]string) bool {
	data := mygo.Clipboard.ReadImage()
	if len(data) == 0 {
		return false
	}
	path, err := SavePastedImage(data)
	if err != nil {
		a.toast(T("⚠️ Bild nicht eingefügt: ") + err.Error())
		return true
	}
	a.addImages(imgs, []string{path})
	return true
}

// renderAgentFollowUp ends a coding agent's run: where its panels wait, an answer that
// continues its session, and its session in a terminal. The answer's field
// stays as the app's state changes, so it keeps its focus.
func (a *App) renderAgentFollowUp(r *aiRun) {
	v := r.snapshot()
	if v.agent == nil {
		return
	}
	ag := *v.agent
	send := func() {
		reply := strings.TrimSpace(a.agentReply.Peek())
		if reply == "" || a.busy {
			return
		}
		a.agentReply.Set("")
		a.runAgentBackground(ag, reply, nil, true)
		a.touch()
	}
	ui.Column().Key("agent-follow").Style(style.Width(style.Fill), style.Padding(12, 14), style.Radius(10), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(8)).Children(func() {
		a.live(func() {
			v := r.snapshot()
			if v.result == nil {
				return
			}
			held := 0
			for _, rp := range v.result.panels {
				if p := a.findPanel(rp.id); p != nil && a.isHeld(p) {
					held++
				}
			}
			if held == 0 {
				return
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Textf(T("%d Panel(s) warten auf deine Freigabe."), held).Style(style.FontSize(12), style.Grow(1), style.MinWidth(0))
				ui.PrimaryButton(T("Prüfen")).Key("agent-review").OnClick(func() {
					a.showAIRun.Set(false)
					a.setTab(TabOverview)
				})
			})
		})
		ui.Textf(T("Antwort an %s"), ag.Name).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
		// ⌘↵ sends, as the button does
		ui.TextArea(a.agentReply).
			Placeholder(T("z. B. „Zeige nur offene Tickets“ – setzt die Sitzung fort")).
			OnSubmit(send).
			Key("agent-reply").Style(style.Height(52), style.Width(style.Fill))
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			if args := continueArgs(ag); args != nil {
				ui.Button(T("Im Terminal fortsetzen")).Key("agent-terminal").
					Tooltip(fmt.Sprintf(T("Öffnet die Sitzung interaktiv in %s"), a.terminal())).OnClick(func() {
					a.continueInTerminal(ag)
				})
			}
			ui.Spacer()
			ui.Button(T("Antworten")).Key("agent-send").Tooltip("⌘↵").
				Disabled(func() bool {
					a.rev.Get()
					return strings.TrimSpace(a.agentReply.Get()) == "" || a.busy
				}).
				OnClick(send)
		})
	})
}
