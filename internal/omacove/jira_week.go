package omacove

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BuiltinJiraWeek is a Kanban board of one week across all Jira instances: a column per day,
// paged week by week. A ticket sits on the day it was last changed, resolved or is due.
const BuiltinJiraWeek = "jira-week"

const defaultWeekJQL = "assignee = currentUser()"

// Week board date fields, in the order of the segmented control.
const (
	weekByUpdated = iota
	weekByResolved
	weekByDue
)

var weekFieldLabels = [3]string{"Geändert", "Erledigt", "Fällig"}

type weekState struct {
	Offset int // 0 = this week, -1 = last week, …
	Field  int // weekByUpdated, weekByResolved, weekByDue

	FilterInst string           // read in live sections, change it in a.do
	ShowConfig *ui.Signal[bool] // the instances' JQL in place of the board
	FieldSig   *ui.Signal[int]  // the segmented control of Field; made as the module first shows

	// The week on display and what it was loaded for (Offset/Field may already point elsewhere).
	Issues    []weekCard
	LoadedFor string
	Errors    map[string]string
	LastSync  string
	Loading   bool
}

// weekCard is a ticket on the board; Day is its column, before the week's Monday = overdue.
type weekCard struct {
	JiraIssue
	Day time.Time
}

// weekStart is the Monday 00:00 (local) of the week offset weeks from now's.
func weekStart(now time.Time, offset int) time.Time {
	y, m, d := now.Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	return day.AddDate(0, 0, -((int(day.Weekday())+6)%7)+7*offset)
}

func weekKey(offset, field int) string { return fmt.Sprintf("%d/%d", offset, field) }

// weekTitle is "KW 46 · 09.–15.11.2026".
func weekTitle(start time.Time) string {
	_, kw := start.ISOWeek()
	end := start.AddDate(0, 0, 6)
	from := start.Format(T("02.01."))
	if start.Month() == end.Month() {
		from = start.Format(T("02."))
	}
	return fmt.Sprintf(T("KW %d · %s–%s"), kw, from, end.Format(T("02.01.2006")))
}

// weekJQL limits an instance's week JQL to the week (and, for due dates this week, to what is overdue).
func weekJQL(base string, field int, start time.Time, overdue bool) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = defaultWeekJQL
	}
	if i := strings.Index(strings.ToUpper(base), "ORDER BY"); i >= 0 {
		base = strings.TrimSpace(base[:i])
	}
	name := [3]string{"updated", "resolutiondate", "duedate"}[field]
	from, to := start.Format("2006-01-02"), start.AddDate(0, 0, 7).Format("2006-01-02")
	cond := fmt.Sprintf(`%s >= "%s" AND %s < "%s"`, name, from, name, to)
	if overdue {
		cond = fmt.Sprintf(`(%s OR (duedate < "%s" AND resolution is EMPTY))`, cond, from)
	}
	return fmt.Sprintf("(%s) AND %s ORDER BY %s ASC", base, cond, name)
}

// weekSt is the runtime state of one Jira Week panel; it starts on the panel's date field.
func (j *JiraModuleState) weekSt(p *PanelSpec) *weekState {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.weeks == nil {
		j.weeks = map[string]*weekState{}
	}
	st := j.weeks[p.ID]
	if st == nil {
		st = &weekState{Field: weekField(p), ShowConfig: ui.NewSignal(false)}
		j.weeks[p.ID] = st
	}
	return st
}

// RefreshWeekPanel loads the week the board shows from the panel's instances.
func (j *JiraModuleState) RefreshWeekPanel(ctx context.Context, p *PanelSpec) {
	st := j.weekSt(p)
	j.mu.Lock()
	offset, field := st.Offset, st.Field
	st.Loading = true
	j.mu.Unlock()

	start := weekStart(time.Now(), offset)
	overdue := field == weekByDue && offset == 0
	srcs := j.sourcesFor(p)

	// Results in the order of the instances: of two instances on one site, the first names a ticket.
	type res struct {
		found []foundIssue
		err   error
	}
	results := make([]res, len(srcs))
	var wg sync.WaitGroup
	for i, src := range srcs {
		wg.Add(1)
		go func(i int, src panelSource) {
			defer wg.Done()
			f, err := j.searchJQL(ctx, src.JiraInstanceConfig, weekJQL(src.Filter, field, start, overdue), 100)
			results[i] = res{f, err}
		}(i, src)
	}
	wg.Wait()
	var cards []weekCard
	errs := map[string]string{}
	seen := map[string]bool{}
	for i, r := range results {
		if r.err != nil {
			errs[srcs[i].ID] = r.err.Error()
			continue
		}
		for _, f := range r.found {
			if seen[f.BaseURL+"|"+f.Key] {
				continue
			}
			seen[f.BaseURL+"|"+f.Key] = true
			day := [3]time.Time{f.Updated, f.Resolved, f.Due}[field]
			if day.IsZero() {
				continue
			}
			cards = append(cards, weekCard{JiraIssue: f.JiraIssue, Day: day})
		}
	}
	sort.SliceStable(cards, func(a, b int) bool { return cards[a].Day.Before(cards[b].Day) })

	j.mu.Lock()
	// A page turned while loading: keep the old result out, the newer refresh brings its own.
	stale := st.Offset != offset || st.Field != field
	if !stale {
		st.Issues = cards
		st.LoadedFor = weekKey(offset, field)
		st.Errors = errs
		st.LastSync = time.Now().Format("15:04:05")
		st.Loading = false
	}
	j.mu.Unlock()
	if !stale {
		syncWeekPanel(p, cards, start, field, len(srcs), len(errs))
	}
}

func syncWeekPanel(p *PanelSpec, cards []weekCard, start time.Time, field, asked, failed int) {
	if p == nil {
		return
	}
	_, kw := start.ISOWeek()
	open, overdue := 0, 0
	for _, cd := range cards {
		if cd.Day.Before(start) {
			overdue++
		} else if cd.ColumnCategory() != 2 {
			open++
		}
	}
	inWeek := len(cards) - overdue
	p.LastUpdated = time.Now().Format("15:04:05")
	p.BadgeText = fmt.Sprintf(T("KW%d · %d"), kw, inWeek)
	p.Status = "ok"
	if overdue > 0 {
		p.BadgeText += fmt.Sprintf(T(" · %d überfällig"), overdue)
		p.Status = "warn"
	}
	switch {
	case asked == 0:
		p.BadgeText, p.Status = T("keine Instanz"), "info"
	case failed == asked:
		p.BadgeText, p.Status = T("Abruf ⚠"), "crit"
	case failed > 0:
		p.Status = "warn"
	}
	p.Metrics = []PanelMetric{
		{Label: T(weekFieldLabels[field]) + " " + weekTitle(start), Value: fmt.Sprint(inWeek), Unit: "Tickets", Status: "info"},
		{Label: T("Noch offen"), Value: fmt.Sprint(open), Unit: fmt.Sprintf(T("%d überfällig"), overdue), Status: p.Status},
	}
	var rows []PanelRow
	for _, cd := range cards {
		if len(rows) == 5 {
			break
		}
		rows = append(rows, PanelRow{Left: fmt.Sprintf("[%s] %s", cd.Key, truncateStr(cd.Summary, 38)),
			Right: cd.InstanceName, Badge: T(weekdayShort[(int(cd.Day.Weekday())+6)%7]), Status: "info", URL: cd.URL})
	}
	p.Rows = rows
}

// turnWeek pages the board (delta weeks; 0 = back to this week) and loads the new week.
func (a *App) turnWeek(p *PanelSpec, delta int) {
	j := a.Jira
	st := j.weekSt(p)
	j.mu.Lock()
	if delta == 0 {
		st.Offset = 0
	} else {
		st.Offset += delta
	}
	j.mu.Unlock()
	a.reloadWeek(p)
}

// reloadWeek loads the week the board shows in the background. Call it on the main thread:
// the board says "lädt …" at once.
func (a *App) reloadWeek(p *PanelSpec) {
	st := a.Jira.weekSt(p)
	a.Jira.mu.Lock()
	st.Loading = true
	a.Jira.mu.Unlock()
	a.touch()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		a.Jira.RefreshWeekPanel(ctx, p)
		a.updateUI(func() { a.syncAllPanelRuntimes() })
	}()
}

// renderJiraWeekModule draws the week board: navigation, then Mon–Sun (and overdue) as columns.
// It keeps its own live sections; the columns' scroll views stay while the week refreshes.
func (a *App) renderJiraWeekModule(p *PanelSpec, onClose func()) {
	j := a.Jira
	if j == nil {
		return
	}
	st := j.weekSt(p)
	if st.FieldSig == nil { // first shown: the segmented control starts on the board's field
		j.mu.RLock()
		st.FieldSig = ui.NewSignal(st.Field)
		j.mu.RUnlock()
	}

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
		a.panelHeader(ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)), p).Children(func() {
			a.live(func() {
				sBg, sFg := statusColors(paletteTheme, p.Status)
				ui.Text(p.Icon+" "+T(p.Title)).Style(s.FontSize(14), s.FontWeight(s.Bold), s.Grow(1), s.MinWidth(120), s.SingleLine(true))
				pillBadge(p.BadgeText, sBg, sFg)
			})
			ui.Button("↻").Key("wk-refresh").Tooltip(T("Woche neu laden")).OnClick(func() {
				a.reloadWeek(p)
			})
			closeButton("wk-close", onClose)
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
			ui.Button("◀").Key("wk-prev").Tooltip(T("Vorige Woche")).OnClick(func() {
				a.turnWeek(p, -1)
			})
			ui.Button(T("Heute")).Key("wk-today").Tooltip(T("Zur aktuellen Woche")).
				Disabled(func() bool {
					a.rev.Get()
					j.mu.RLock()
					defer j.mu.RUnlock()
					return st.Offset == 0
				}).OnClick(func() {
				a.turnWeek(p, 0)
			})
			ui.Button("▶").Key("wk-next").Tooltip(T("Nächste Woche")).OnClick(func() {
				a.turnWeek(p, 1)
			})
			a.live(func() {
				j.mu.RLock()
				offset, field := st.Offset, st.Field
				current := st.LoadedFor == weekKey(offset, field)
				loading, lastSync := st.Loading, st.LastSync
				j.mu.RUnlock()
				ui.Text(weekTitle(weekStart(time.Now(), offset))).Style(s.FontSize(13), s.FontWeight(s.Bold))
				if loading {
					ui.Text(T("lädt …")).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				}
				ui.Spacer()
				if lastSync != "" && current {
					ui.Text(T("Stand ")+lastSync).Style(s.FontSize(10.5), s.TextColor(s.Palette.TextMuted))
				}
			})
			ui.Segmented(st.FieldSig, T(weekFieldLabels[0]), T(weekFieldLabels[1]), T(weekFieldLabels[2])).
				OnChange(func() {
					field := st.FieldSig.Peek()
					j.mu.Lock()
					st.Field = field
					j.mu.Unlock()
					p.moduleConfig().DateField = weekFields[field]
					a.saveModuleConfig(p)
					a.reloadWeek(p)
				}).Key("wk-field")
			ui.Button("⚙️").Key("wk-cfg").Tooltip(T("Welche Tickets je Instanz (JQL)")).OnClick(func() {
				st.ShowConfig.Set(!st.ShowConfig.Peek())
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
			a.live(func() {
				j.mu.RLock()
				perInst := map[string]int{}
				if st.LoadedFor == weekKey(st.Offset, st.Field) {
					for _, cd := range st.Issues {
						perInst[cd.InstanceID]++
					}
				}
				errs := map[string]string{}
				for k, v := range st.Errors {
					errs[k] = v
				}
				j.mu.RUnlock()
				instancePill("wk-inst-all", T("Alle Instanzen"), st.FilterInst == "", a.do(func() { st.FilterInst = "" }))
				for _, inst := range j.sourcesFor(p) {
					id := inst.ID
					lbl := fmt.Sprintf("%s (%d)", inst.Name, perInst[id])
					if errs[id] != "" {
						lbl = inst.Name + " (⚠)"
					}
					instancePill("wk-inst-"+id, lbl, st.FilterInst == id, a.do(func() {
						if st.FilterInst == id {
							st.FilterInst = ""
						} else {
							st.FilterInst = id
						}
					}))
				}
			})
		})

		ui.Show(st.ShowConfig.Get, func() {
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() { a.renderModuleConfig(p) })
		}, func() {
			a.renderWeekBoard(p, st)
		})
	})
}

// weekBoardShape is what the board's columns are made for; the cards in them follow the
// app's state without making the columns (and their scroll views) anew.
type weekBoardShape struct {
	offset, field int
	noInstance    bool
	today         string
}

// renderWeekBoard is the board under the navigation: overdue (due dates of this week), then Mon–Sun.
func (a *App) renderWeekBoard(p *PanelSpec, st *weekState) {
	j := a.Jira
	shape := func() weekBoardShape {
		a.rev.Get()
		j.mu.RLock()
		k := weekBoardShape{offset: st.Offset, field: st.Field}
		j.mu.RUnlock()
		k.noInstance = len(j.sourcesFor(p)) == 0
		k.today = time.Now().Format("2006-01-02")
		return k
	}
	ui.DynamicOn(shape, func(k weekBoardShape) {
		if k.noInstance {
			ui.Text(T("Keine Jira-Instanz für diese Woche – unter ⚙️ auswählen.")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			return
		}
		now := time.Now()
		start := weekStart(now, k.offset)
		overdueCol := k.field == weekByDue && k.offset == 0
		// colCards are the cards of column ci (0 = overdue, 1..7 = Mon..Sun), as loaded now.
		colCards := func(ci int) []weekCard {
			j.mu.RLock()
			defer j.mu.RUnlock()
			if st.LoadedFor != weekKey(k.offset, k.field) {
				return nil
			}
			var out []weekCard
			for _, cd := range st.Issues {
				if st.FilterInst != "" && cd.InstanceID != st.FilterInst {
					continue
				}
				col := -1
				if cd.Day.Before(start) {
					col = 0
				} else if d := daysBetween(start, cd.Day); d >= 0 && d < 7 {
					col = d + 1
				}
				if col == ci {
					out = append(out, cd)
				}
			}
			return out
		}

		renderCols := func(scrollable bool) {
			row := ui.Row().Style(s.Height(s.Fill), s.Gap(6))
			if scrollable {
				row.Style(s.MinWidth(s.Fill))
			} else {
				row.Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
			}
			row.Children(func() {
				for col := 0; col < 8; col++ {
					if col == 0 && !overdueCol {
						continue
					}
					ci := col
					title, accent, border := T("Überfällig"), s.Palette.Danger, s.Palette.Danger.Alpha(0.6)
					if ci > 0 {
						day := start.AddDate(0, 0, ci-1)
						title = T(weekdayShort[ci-1]) + " " + day.Format(T("02.01."))
						accent, border = s.Palette.TextMuted, s.Palette.Border
						if sameDay(day, now) {
							accent, border = s.Palette.Accent, s.Palette.Accent.Alpha(0.6)
						}
					}
					colEl := ui.Column().Key(fmt.Sprintf("wk-col-%d", ci)).
						Style(s.Height(s.Fill), s.Padding(6), s.Radius(8), s.BorderWidth(1), s.BorderColor(border), s.Background(s.Palette.Surface), s.Gap(5))
					if scrollable {
						colEl.Style(s.Width(170), s.NoShrink(true))
					} else {
						grow := func() float32 {
							a.rev.Get()
							if ci >= 6 && len(colCards(ci)) == 0 {
								return 0.6 // an empty weekend
							}
							return 1
						}
						colEl.Style(s.Grow(grow), s.MinWidth(0))
					}
					colEl.Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
							ui.Text(title).Style(s.FontSize(11.5), s.FontWeight(s.Bold), s.TextColor(accent), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
							a.live(func() {
								if n := len(colCards(ci)); n > 0 {
									pillBadge(fmt.Sprint(n), accent.Alpha(0.18), accent)
								}
							})
						})
						ui.Divider()
						ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
								a.live(func() {
									for _, cd := range colCards(ci) {
										a.renderWeekCard(cd, k.field)
									}
								})
							})
						})
					})
				}
			})
		}
		if isNarrow(ui.Current()) {
			ui.ScrollView().Style(s.Direction(s.Horizontal), s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.ScrollX)).Children(func() {
				renderCols(true)
			})
		} else {
			renderCols(false)
		}
	})
}

// renderWeekCard is one ticket: key in its status color, instance, summary, status.
func (a *App) renderWeekCard(cd weekCard, field int) {
	col := [3]s.Color{s.Palette.Accent, s.Palette.Warning, s.Palette.Success}[cd.ColumnCategory()]
	iss := cd.JiraIssue
	ui.Column().Key("wk-card-"+cd.BaseURL+cd.Key).
		Style(s.Width(s.Fill), s.Padding(6, 7), s.Radius(6), s.BorderWidth(1), s.BorderColor(col.Alpha(0.45)), s.Background(s.Palette.Background), s.Gap(3), s.Cursor(s.CursorPointer)).OnClick(func() { a.OpenEmbeddedTicketWindow(iss) }).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Text(cd.Key).Style(s.FontSize(10.5), s.FontWeight(s.Bold), s.TextColor(col), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			ui.Link("↗", iss.URL).Key("wk-ext-" + cd.BaseURL + cd.Key).Style(s.FontSize(11)).Tooltip(T("Im Browser öffnen"))
		})
		ui.Text(cd.Summary).Style(s.FontSize(11), s.MaxLines(3))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Text(truncateStr(cd.StatusName, 16)).Style(s.FontSize(9.5), s.FontWeight(s.Bold), s.TextColor(col), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			when := cd.InstanceName
			if field != weekByDue {
				when += " · " + cd.Day.Format("15:04")
			}
			ui.Text(when).Style(s.FontSize(9.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
	})
}

// daysBetween counts calendar days from start to t (a DST change makes a day 23 or 25 hours).
func daysBetween(start, t time.Time) int {
	y, m, d := t.Date()
	return int(math.Round(time.Date(y, m, d, 0, 0, 0, 0, time.Local).Sub(start).Hours() / 24))
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}
