package omacove

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BuiltinJiraActivity is the activity stream of all Jira instances, like the
// Activity Stream gadget of Jira Data Center: who did what to which ticket.
const BuiltinJiraActivity = "jira-activity"

// JiraActivity is one entry of an instance's activity stream.
type JiraActivity struct {
	ID           string
	InstanceID   string
	InstanceName string
	BaseURL      string
	When         time.Time
	Author       string
	Action       string // what the author did, e.g. "changed the status to In Progress on"
	IssueKey     string
	IssueTitle   string // "KEY - summary" as the stream names the ticket
	URL          string
	Detail       string // comment text or the changed fields, as plain text
}

// Issue makes the entry openable in the ticket window.
func (e JiraActivity) Issue() JiraIssue {
	return JiraIssue{InstanceID: e.InstanceID, InstanceName: e.InstanceName, BaseURL: e.BaseURL,
		Key: e.IssueKey, Summary: e.IssueTitle, URL: e.URL}
}

type activityState struct {
	Entries  []JiraActivity
	Errors   map[string]string // instance ID → error
	LastSync string

	// What the module shows; the signals are set on the main thread.
	ViewMode   *ui.Signal[int] // 0 = stream, 1 = settings
	FilterInst string          // "" = all instances; read in live sections, change it in a.do
	Search     *ui.Signal[string]
	Scope      *ui.Signal[int] // activityMine or activityAll; made as the module first shows
}

const activityPerInstance = 40

// Activity scopes, in the order of the segmented control.
const (
	activityMine = iota // tickets I am assigned to, reported or watch – big sites drown everything else
	activityAll
)

// myActivityJQL picks "my tickets" for the stream: those the stream then reports on.
const myActivityJQL = "(assignee = currentUser() OR reporter = currentUser() OR watcher = currentUser()) AND updated >= -14d ORDER BY updated DESC"

// activityHTTP has more patience than the JQL client: big sites answer the stream slowly.
var activityHTTP = &http.Client{Timeout: 25 * time.Second}

// actState is the runtime state of one Jira Activity panel.
func (j *JiraModuleState) actState(panelID string) *activityState {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.acts == nil {
		j.acts = map[string]*activityState{}
	}
	st := j.acts[panelID]
	if st == nil {
		st = &activityState{ViewMode: ui.NewSignal(0), Search: ui.NewSignal("")}
		j.acts[panelID] = st
	}
	return st
}

// resetActivity drops a panel's entries after its settings changed, so no stale stream shows.
func (j *JiraModuleState) resetActivity(panelID string) {
	st := j.actState(panelID)
	j.mu.Lock()
	st.Entries, st.LastSync = nil, ""
	j.mu.Unlock()
}

// RefreshActivityPanel loads the activity stream of the panel's instances and fills its summary.
func (j *JiraModuleState) RefreshActivityPanel(ctx context.Context, p *PanelSpec) {
	st := j.actState(p.ID)
	scope := activityScope(p)
	type res struct {
		inst    JiraInstanceConfig
		entries []JiraActivity
		err     error
	}
	// Instances on the same site with the same filter ask once (e.g. two JQL views of one site).
	var targets []panelSource
	seen := map[string]bool{}
	for _, src := range j.sourcesFor(p) {
		k := strings.TrimRight(src.BaseURL, "/") + "|" + normalizeProjectKeys(src.Filter)
		if !seen[k] {
			seen[k] = true
			targets = append(targets, src)
		}
	}
	ch := make(chan res, len(targets))
	for _, src := range targets {
		go func(src panelSource) {
			inst := src.JiraInstanceConfig
			var keys []string
			if scope == activityMine {
				found, err := j.searchJQL(ctx, inst, myActivityJQL, 60)
				if err != nil || len(found) == 0 {
					ch <- res{inst, nil, err}
					return
				}
				for _, f := range found {
					keys = append(keys, f.Key)
				}
			}
			e, err := fetchActivity(ctx, inst, src.Filter, activityPerInstance, keys)
			ch <- res{inst, e, err}
		}(src)
	}
	var all []JiraActivity
	errs := map[string]string{}
	ids := map[string]bool{}
	for range targets {
		r := <-ch
		if r.err != nil {
			errs[r.inst.ID] = r.err.Error()
			continue
		}
		for _, e := range r.entries {
			if !ids[e.BaseURL+e.ID] {
				ids[e.BaseURL+e.ID] = true
				all = append(all, e)
			}
		}
	}
	sort.SliceStable(all, func(a, b int) bool { return all[a].When.After(all[b].When) })

	j.mu.Lock()
	st.Entries = all
	st.Errors = errs
	st.LastSync = time.Now().Format("15:04:05")
	j.mu.Unlock()

	syncActivityPanel(p, all, len(targets), len(errs))
}

func syncActivityPanel(p *PanelSpec, all []JiraActivity, asked, failed int) {
	if p == nil {
		return
	}
	now := time.Now()
	y, m, d := now.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	today, lastHour := 0, 0
	for _, e := range all {
		if !e.When.Before(midnight) {
			today++
		}
		if now.Sub(e.When) <= time.Hour {
			lastHour++
		}
	}
	p.LastUpdated = now.Format("15:04:05")
	p.BadgeText = fmt.Sprintf(T("%d heute"), today)
	p.Status = "ok"
	switch {
	case asked == 0:
		p.BadgeText, p.Status = T("keine Instanz"), "info"
	case failed == asked:
		p.BadgeText, p.Status = T("Abruf ⚠"), "crit"
	case failed > 0:
		p.Status = "warn"
	}
	p.Metrics = []PanelMetric{
		{Label: T("Heute"), Value: fmt.Sprint(today), Unit: T("Einträge"), Status: "info"},
		{Label: T("Letzte Stunde"), Value: fmt.Sprint(lastHour), Unit: fmt.Sprintf(T("%d/%d Instanzen"), asked-failed, asked), Status: p.Status},
	}
	var rows []PanelRow
	for _, e := range all {
		if len(rows) == 5 {
			break
		}
		rows = append(rows, PanelRow{Left: e.Author + " " + e.Action, Right: e.IssueKey, Badge: e.When.Format("15:04"), Status: "info", URL: e.URL})
	}
	p.Rows = rows
}

// activeInstances are the enabled instances that have a URL and a token.
func (j *JiraModuleState) activeInstances() []JiraInstanceConfig {
	j.mu.RLock()
	defer j.mu.RUnlock()
	var out []JiraInstanceConfig
	for _, inst := range j.Instances {
		if inst.Enabled && strings.TrimSpace(inst.BaseURL) != "" && strings.TrimSpace(inst.APIToken) != "" {
			out = append(out, inst)
		}
	}
	return out
}

// normalizeProjectKeys turns "abc, XYZ;def" into "ABC XYZ DEF".
func normalizeProjectKeys(s string) string {
	f := strings.FieldsFunc(strings.ToUpper(s), func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
	return strings.Join(f, " ")
}

// activityURL is the Atom feed of the Activity Streams plugin, which Jira Cloud still serves
// (/activity) and Data Center has always had; providers=issues leaves out Confluence.
// projects limits it to those project keys, keys to those tickets.
func activityURL(inst JiraInstanceConfig, projects string, max int, keys []string) string {
	q := url.Values{}
	q.Set("maxResults", fmt.Sprint(max))
	q.Set("providers", "issues")
	if inst.Email != "" {
		q.Set("os_authType", "basic")
	}
	if projects := normalizeProjectKeys(projects); projects != "" {
		q.Add("streams", "key IS "+projects)
	}
	if len(keys) > 0 {
		q.Add("streams", "issue-key IS "+strings.Join(keys, " "))
	}
	return strings.TrimRight(strings.TrimSpace(inst.BaseURL), "/") + "/activity?" + q.Encode()
}

func fetchActivity(ctx context.Context, inst JiraInstanceConfig, projects string, max int, keys []string) ([]JiraActivity, error) {
	items, err := fetchActivityOnce(ctx, inst, projects, max, keys)
	if ctx.Err() == nil {
		logOutcome("jira", inst.Name+" activity", err)
	}
	return items, err
}

func fetchActivityOnce(ctx context.Context, inst JiraInstanceConfig, projects string, max int, keys []string) ([]JiraActivity, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, activityURL(inst, projects, max, keys), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", jiraAuthHeader(inst))
	req.Header.Set("Accept", "application/atom+xml")
	resp, err := activityHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return parseActivityFeed(body, inst)
}

type atomFeed struct {
	Entries []struct {
		ID      string `xml:"id"`
		Title   string `xml:"title"`
		Content string `xml:"content"`
		Summary string `xml:"summary"`
		Updated string `xml:"updated"`
		Author  struct {
			Name string `xml:"name"`
		} `xml:"author"`
		Links []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

var (
	reTag       = regexp.MustCompile(`<[^>]*>`)
	reBlock     = regexp.MustCompile(`(?i)</?(li|p|div|br|tr)[^>]*>`)
	reSpace     = regexp.MustCompile(`\s+`)
	reBrowseKey = regexp.MustCompile(`/browse/([A-Z][A-Z0-9_]+-\d+)`)
	reIssueLink = regexp.MustCompile(`(?s)<a[^>]*href="[^"]*/browse/[A-Z][A-Z0-9_]+-\d+[^"]*"[^>]*>(.*?)</a>`)
)

// plainText strips the feed's HTML: tags out, entities decoded, whitespace collapsed.
func plainText(s string) string {
	s = reBlock.ReplaceAllString(s, " · ")
	s = html.UnescapeString(reTag.ReplaceAllString(s, ""))
	s = strings.Trim(reSpace.ReplaceAllString(s, " "), " ·")
	for strings.Contains(s, "·  ·") || strings.Contains(s, "· ·") {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "·  ·", "·"), "· ·", "·")
	}
	return s
}

func parseActivityFeed(body []byte, inst JiraInstanceConfig) ([]JiraActivity, error) {
	var feed atomFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf(T("Activity-Feed unlesbar: %w"), err)
	}
	base := strings.TrimRight(strings.TrimSpace(inst.BaseURL), "/")
	out := make([]JiraActivity, 0, len(feed.Entries))
	for _, fe := range feed.Entries {
		e := JiraActivity{ID: fe.ID, InstanceID: inst.ID, InstanceName: inst.Name, BaseURL: base, Author: strings.TrimSpace(fe.Author.Name)}
		if t, err := time.Parse(time.RFC3339Nano, fe.Updated); err == nil {
			e.When = t.Local()
		}
		// The title names the ticket in its last link to /browse/KEY.
		if m := reIssueLink.FindAllStringSubmatch(fe.Title, -1); len(m) > 0 {
			e.IssueTitle = plainText(m[len(m)-1][1])
		}
		if m := reBrowseKey.FindAllStringSubmatch(fe.Title, -1); len(m) > 0 {
			e.IssueKey = m[len(m)-1][1]
			e.URL = base + "/browse/" + e.IssueKey
		} else {
			for _, l := range fe.Links {
				if l.Rel == "alternate" {
					e.URL = strings.SplitN(l.Href, "?", 2)[0]
				}
			}
		}
		title := plainText(fe.Title)
		title = strings.TrimSpace(strings.TrimPrefix(title, e.Author))
		if e.IssueTitle != "" {
			title = strings.TrimSpace(reSpace.ReplaceAllString(strings.Replace(title, e.IssueTitle, "", 1), " "))
		}
		e.Action = title
		detail := fe.Content
		if strings.TrimSpace(plainText(detail)) == "" {
			detail = fe.Summary
		}
		e.Detail = truncateStr(plainText(detail), 220)
		out = append(out, e)
	}
	return out, nil
}

// filteredActivity applies the instance pill and the search field.
func (j *JiraModuleState) filteredActivity(st *activityState) []JiraActivity {
	j.mu.RLock()
	defer j.mu.RUnlock()
	q := strings.ToLower(strings.TrimSpace(st.Search.Peek()))
	var out []JiraActivity
	for _, e := range st.Entries {
		if st.FilterInst != "" && e.InstanceID != st.FilterInst {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Author+" "+e.Action+" "+e.IssueTitle+" "+e.Detail+" "+e.InstanceName), q) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// dayLabel is "Heute", "Gestern" or "Mo, 03.11.".
func dayLabel(t time.Time) string {
	now := time.Now()
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	ty, tm, td := t.Date()
	day := time.Date(ty, tm, td, 0, 0, 0, 0, time.Local)
	switch {
	case day.Equal(today):
		return T("Heute")
	case day.Equal(today.AddDate(0, 0, -1)):
		return T("Gestern")
	}
	return T(weekdayShort[(int(t.Weekday())+6)%7]) + ", " + t.Format(T("02.01."))
}

// German short names; say them with T.
var weekdayShort = [7]string{"Mo", "Di", "Mi", "Do", "Fr", "Sa", "So"}

// renderJiraActivityModule shows the activity stream of all instances, newest first and grouped by day.
// It keeps its own live sections; the search field and the scroll view stay outside them.
func (a *App) renderJiraActivityModule(p *PanelSpec, onClose func()) {
	j := a.Jira
	if j == nil {
		return
	}
	st := j.actState(p.ID)
	if st.Scope == nil { // first shown: start on the panel's scope
		st.Scope = ui.NewSignal(activityScope(p))
	}

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Gap(8)).Children(func() {
		a.panelHeader(ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)), p).Children(func() {
			a.live(func() {
				sBg, sFg := statusColors(paletteTheme, p.Status)
				ui.Text(p.Icon+" "+T(p.Title)).Style(style.FontSize(14), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(120), style.SingleLine(true))
				pillBadge(p.BadgeText, sBg, sFg)
			})
			ui.Button("↻").Key("act-refresh").Tooltip(T("Activity Streams aller Instanzen neu laden")).OnClick(func() {
				a.refreshPanelAsync(p, "")
			})
			closeButton("act-close", onClose)
		})

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
			a.live(func() {
				j.mu.RLock()
				total := len(st.Entries)
				perInst := map[string]int{}
				for _, e := range st.Entries {
					perInst[e.InstanceID]++
				}
				errs := map[string]string{}
				for k, v := range st.Errors {
					errs[k] = v
				}
				lastSync := st.LastSync
				j.mu.RUnlock()

				instancePill("act-inst-all", fmt.Sprintf(T("Alle Instanzen (%d)"), total), st.FilterInst == "", a.do(func() { st.FilterInst = "" }))
				for _, inst := range j.sourcesFor(p) {
					id := inst.ID
					n, has := perInst[id]
					_, failed := errs[id]
					if !has && !failed {
						continue // same site as another instance: its entries count there
					}
					lbl := fmt.Sprintf("%s (%d)", inst.Name, n)
					if failed {
						lbl = inst.Name + " (⚠)"
					}
					instancePill("act-inst-"+id, lbl, st.FilterInst == id, a.do(func() {
						if st.FilterInst == id {
							st.FilterInst = ""
						} else {
							st.FilterInst = id
						}
					}))
				}
				ui.Spacer()
				if lastSync != "" {
					ui.Text(T("Stand ")+lastSync).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted))
				}
			})
			ui.Segmented(st.Scope, T("Meine Tickets"), T("Alle")).
				Tooltip(T("Meine Tickets: zugewiesen, gemeldet oder beobachtet und in den letzten 14 Tagen geändert")).
				OnChange(a.do(func() {
					p.moduleConfig().Scope = activityScopes[st.Scope.Peek()]
					a.saveModuleConfig(p)
					j.resetActivity(p.ID)
					a.refreshPanelAsync(p, "")
				})).Key("act-scope")
			ui.Segmented(st.ViewMode, "📰", "⚙️").Key("act-mode")
		})

		ui.DynamicOn(st.ViewMode.Get, func(mode int) {
			if mode == 1 {
				ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Children(func() { a.renderModuleConfig(p) })
				return
			}

			ui.TextInput(st.Search).Placeholder(T("Filtern nach Person, Ticket, Text …")).Key("act-search").Style(style.Width(style.Fill))

			ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					liveOn(a, st.Search.Get, func(string) { a.renderActivityEntries(p, st) })
				})
			})
		})
	})
}

// renderActivityEntries is the stream under the search field: grouped by day, newest first.
func (a *App) renderActivityEntries(p *PanelSpec, st *activityState) {
	j := a.Jira
	entries := j.filteredActivity(st)
	j.mu.RLock()
	lastSync := st.LastSync
	j.mu.RUnlock()
	if len(j.sourcesFor(p)) == 0 {
		ui.Text(T("Keine Jira-Instanz für diesen Stream – unter ⚙️ auswählen.")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	} else if len(entries) == 0 {
		msg := T("Keine Aktivität für diesen Filter.")
		if lastSync == "" {
			msg = T("Lade Activity Streams …")
		}
		ui.Text(msg).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	}
	lastDay := ""
	for idx, e := range entries {
		ent := e
		if d := dayLabel(ent.When); d != lastDay {
			lastDay = d
			ui.Text(d).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Padding(4, 2, 0, 2))
		}
		card := ui.Column().Key(fmt.Sprintf("act-e-%d", idx)).
			Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(8), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Surface), style.Gap(3))
		if ent.IssueKey != "" {
			card.Style(style.Cursor(style.CursorPointer)).OnClick(func() { a.OpenEmbeddedTicketWindow(ent.Issue()) })
		}
		card.Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Text(ent.When.Format("15:04")).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted))
				ui.Text(ent.Author).Style(style.FontSize(11.5), style.FontWeight(style.Bold), style.SingleLine(true))
				ui.Text(ent.Action).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				pillBadge(ent.InstanceName, style.Palette.Border.Alpha(0.6), style.Palette.TextMuted)
				if ent.URL != "" {
					ui.Link("↗", ent.URL).Key(fmt.Sprintf("act-ext-%d", idx)).Style(style.FontSize(12)).Tooltip(T("Im Browser öffnen"))
				}
			})
			if ent.IssueTitle != "" {
				ui.Text(ent.IssueTitle).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.Accent), style.SingleLine(true))
			}
			if ent.Detail != "" {
				ui.Text(ent.Detail).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.MaxLines(2))
			}
		})
	}
}

// instancePill is a filter button that is highlighted while active. Call it in a live
// section: active is read as the pill is made.
func instancePill(key, label string, active bool, onClick func()) {
	if active {
		ui.PrimaryButton(label).Key(key).OnClick(onClick)
		return
	}
	ui.Button(label).Key(key).OnClick(onClick)
}
