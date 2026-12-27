package omacove

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	BuiltinAtlassianStatus = "atlassian-status"
	BuiltinJiraQuickAccess = "jira-quick-access"
)

// AtlassianServiceEndpoint defines one of the 8 core Atlassian Cloud status pages.
type AtlassianServiceEndpoint struct {
	Name string
	URL  string
}

var DefaultAtlassianEndpoints = []AtlassianServiceEndpoint{
	{"Jira Software", "https://jira-software.status.atlassian.com"},
	{"Jira Service Management", "https://jira-service-management.status.atlassian.com"},
	{"Confluence", "https://confluence.status.atlassian.com"},
	{"Bitbucket", "https://status.bitbucket.org"},
	{"Atlassian Migrations", "https://migrations.status.atlassian.com"},
	{"Atlassian Analytics", "https://analytics.status.atlassian.com"},
	{"Rovo", "https://rovo.status.atlassian.com"},
	{"Rovo Dev", "https://rovodev.status.atlassian.com"},
}

type statuspageSummary struct {
	Page struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		URL  string `json:"url"`
	} `json:"page"`
	Status struct {
		Indicator   string `json:"indicator"`
		Description string `json:"description"`
	} `json:"status"`
	Incidents []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Status    string `json:"status"`
		Impact    string `json:"impact"`
		Shortlink string `json:"shortlink"`
		UpdatedAt string `json:"updated_at"`
	} `json:"incidents"`
}

// JiraInstanceConfig holds credentials and JQL for one Jira Cloud or Data Center site.
type JiraInstanceConfig struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	BaseURL  string `json:"base_url"`
	Email    string `json:"email"`
	APIToken string `json:"api_token"`
	JQLQuery string `json:"jql_query"`
	Enabled  bool   `json:"enabled"`
}

// JiraIssue represents a single ticket fetched via JQL.
type JiraIssue struct {
	InstanceID   string    `json:"instance_id"`
	InstanceName string    `json:"instance_name"`
	BaseURL      string    `json:"base_url"`
	Key          string    `json:"key"`
	Summary      string    `json:"summary"`
	StatusName   string    `json:"status_name"`
	CategoryKey  string    `json:"category_key"` // "new" (To Do), "indeterminate" (In Progress), "done" (Done)
	Priority     string    `json:"priority"`
	IssueType    string    `json:"issue_type"`
	Updated      time.Time `json:"updated"`
	URL          string    `json:"url"`
}

// ColumnCategory returns 0 = To Do, 1 = In Progress, 2 = Done.
func (iss JiraIssue) ColumnCategory() int {
	cat := strings.ToLower(iss.CategoryKey)
	name := strings.ToLower(iss.StatusName)
	switch {
	case cat == "indeterminate" || strings.Contains(name, "progress") || strings.Contains(name, "arbeit") || strings.Contains(name, "review") || strings.Contains(name, "dev"):
		return 1
	case cat == "done" || strings.Contains(name, "done") || strings.Contains(name, "closed") || strings.Contains(name, "resolved") || strings.Contains(name, "erledigt"):
		return 2
	default:
		return 0
	}
}

// GitBranchName generates a clean branch name like feature/KEY-short-summary.
func (iss JiraIssue) GitBranchName() string {
	slug := Slugify(iss.Summary)
	if len(slug) > 38 {
		slug = strings.TrimRight(slug[:38], "-")
	}
	if slug == "" {
		return "feature/" + iss.Key
	}
	return fmt.Sprintf("feature/%s-%s", iss.Key, slug)
}

// JiraModuleState manages multi-instance JQL polling, board columns, and embedded ticket windows.
type JiraModuleState struct {
	readOnly   bool // the omacove command: never writes the file or the secret store
	ConfigPath string
	Instances  []JiraInstanceConfig
	Issues     []JiraIssue
	InstCounts map[string]int
	InstErrors map[string]string
	LastSync   string
	// StorageErr is why the API tokens sit in jira_instances.json instead of the Keychain ("" = Keychain).
	StorageErr string

	// Interactive UI state inside the module. The signals are set on the main thread;
	// FilterInstanceID is a plain field the module's live sections read (change it in a.do).
	ViewMode         *ui.Signal[int] // 0 = 📋 Liste, 1 = 🗂️ Board (3 Spalten), 2 = ⚙️ Instanzen & JQL
	FilterInstanceID string          // "" = Alle
	SearchQuery      *ui.Signal[string]

	// New/Edit instance draft in tab 2
	NewInstName  *ui.Signal[string]
	NewInstURL   *ui.Signal[string]
	NewInstEmail *ui.Signal[string]
	NewInstToken *ui.Signal[string]
	NewInstJQL   *ui.Signal[string]

	// Per panel: Jira Activity and Jira Week run as one panel or several (jira_activity.go, jira_week.go)
	acts  map[string]*activityState
	weeks map[string]*weekState

	boardWin  *mygo.Window
	ticketWin *mygo.Window
	httpCli   *http.Client
	mu        sync.RWMutex
}

const defaultJiraJQL = "assignee = currentUser() AND resolution = Unresolved ORDER BY updated DESC"

// NewJiraModuleState initializes the Jira Quick-Access module and auto-imports ~/.jira-quick-access/config.json if available.
func NewJiraModuleState(omacoveDir string) *JiraModuleState {
	return newJiraModuleState(omacoveDir, false)
}

// newJiraModuleState is NewJiraModuleState; readOnly (the omacove command) never saves.
func newJiraModuleState(omacoveDir string, readOnly bool) *JiraModuleState {
	cfgPath := filepath.Join(omacoveDir, "jira_instances.json")
	st := &JiraModuleState{
		ConfigPath: cfgPath,
		readOnly:   readOnly,
		InstCounts: make(map[string]int),
		InstErrors: make(map[string]string),
		httpCli: &http.Client{
			Timeout: 12 * time.Second,
		},
		ViewMode:     ui.NewSignal(0),
		SearchQuery:  ui.NewSignal(""),
		NewInstName:  ui.NewSignal(""),
		NewInstURL:   ui.NewSignal(""),
		NewInstEmail: ui.NewSignal(""),
		NewInstToken: ui.NewSignal(""),
		NewInstJQL:   ui.NewSignal(""),
	}
	st.LoadOrImport()
	return st
}

// LoadOrImport loads ~/.config/omacove/jira_instances.json or imports ~/.jira-quick-access/config.json.
func (j *JiraModuleState) LoadOrImport() {
	if raw, err := os.ReadFile(j.ConfigPath); err == nil {
		var list []JiraInstanceConfig
		if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
			inFile := false
			for i := range list {
				if list[i].APIToken != "" {
					inFile = true
				} else if tok, ok := secretStore.get("jira:" + list[i].ID); ok {
					list[i].APIToken = tok
				}
			}
			j.Instances = list
			if inFile {
				_ = j.Save() // tokens from the file (before 1.8.1) move into the Keychain
			}
			return
		}
	}
	// Auto-import from ~/.jira-quick-access/config.json if present!
	if imported := j.ImportFromJiraQuickAccess(); imported > 0 {
		return
	}
}

// ImportFromJiraQuickAccess reads ~/.jira-quick-access/config.json and imports all configured Jira instances & JQL queries.
func (j *JiraModuleState) ImportFromJiraQuickAccess() int {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return 0
	}
	jqaPath := filepath.Join(home, ".jira-quick-access", "config.json")
	raw, err := os.ReadFile(jqaPath)
	if err != nil {
		return 0
	}
	var legacy struct {
		Instances []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			BaseURL  string `json:"base_url"`
			Email    string `json:"email"`
			APIToken string `json:"api_token"`
			JQLQuery string `json:"jql_query"`
		} `json:"instances"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil || len(legacy.Instances) == 0 {
		return 0
	}
	var out []JiraInstanceConfig
	for idx, inst := range legacy.Instances {
		if strings.TrimSpace(inst.BaseURL) == "" {
			continue
		}
		id := inst.ID
		if id == "" {
			id = fmt.Sprintf("inst-%d", idx+1)
		}
		jql := strings.TrimSpace(inst.JQLQuery)
		if jql == "" {
			jql = defaultJiraJQL
		}
		out = append(out, JiraInstanceConfig{
			ID:       id,
			Name:     inst.Name,
			BaseURL:  strings.TrimRight(strings.TrimSpace(inst.BaseURL), "/"),
			Email:    strings.TrimSpace(inst.Email),
			APIToken: strings.TrimSpace(inst.APIToken),
			JQLQuery: jql,
			Enabled:  true,
		})
	}
	if len(out) > 0 {
		j.Instances = out
		_ = j.Save()
	}
	return len(out)
}

// Save writes the instances to jira_instances.json and their API tokens to the Keychain
// (secrets.go); the file holds a token only while the Keychain cannot be used.
func (j *JiraModuleState) Save() error {
	if j.readOnly {
		return errVaultReadOnly
	}
	if err := os.MkdirAll(filepath.Dir(j.ConfigPath), 0o700); err != nil {
		return err
	}
	j.mu.RLock()
	list := append([]JiraInstanceConfig(nil), j.Instances...)
	j.mu.RUnlock()
	tokens := make(map[string]string, len(list))
	for _, inst := range list {
		tokens[inst.ID] = inst.APIToken
	}
	j.StorageErr = ""
	if err := secretStore.putAll("jira:", tokens); err != nil {
		j.StorageErr = err.Error()
	} else {
		for i := range list {
			list[i].APIToken = ""
		}
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(j.ConfigPath, data, 0o600)
}

// RefreshJiraPanel queries all enabled Jira instances concurrently and populates both j.Issues and the PanelSpec summary.
func (j *JiraModuleState) RefreshJiraPanel(ctx context.Context, p *PanelSpec) {
	j.mu.RLock()
	instances := make([]JiraInstanceConfig, len(j.Instances))
	copy(instances, j.Instances)
	j.mu.RUnlock()

	type instRes struct {
		id     string
		name   string
		issues []JiraIssue
		err    error
	}

	var activeInsts []JiraInstanceConfig
	for _, inst := range instances {
		if inst.Enabled && strings.TrimSpace(inst.BaseURL) != "" && strings.TrimSpace(inst.APIToken) != "" {
			activeInsts = append(activeInsts, inst)
		}
	}

	if len(activeInsts) == 0 {
		// Provide realistic demo tickets so the Board & List UI are immediately usable even before credentials are set
		demo := defaultDemoJiraIssues()
		j.mu.Lock()
		j.Issues = demo
		j.InstCounts = map[string]int{"demo": len(demo)}
		j.InstErrors = map[string]string{}
		j.LastSync = time.Now().Format("15:04:05")
		j.mu.Unlock()
		j.syncPanelSpecFromIssues(p, demo, 0)
		return
	}

	ch := make(chan instRes, len(activeInsts))
	for _, inst := range activeInsts {
		go func(target JiraInstanceConfig) {
			iss, err := j.fetchInstanceJQL(ctx, target)
			ch <- instRes{id: target.ID, name: target.Name, issues: iss, err: err}
		}(inst)
	}

	var allIssues []JiraIssue
	counts := make(map[string]int)
	errs := make(map[string]string)
	errCount := 0

	for range activeInsts {
		res := <-ch
		if res.err != nil {
			errs[res.id] = res.err.Error()
			errCount++
			continue
		}
		counts[res.id] = len(res.issues)
		allIssues = append(allIssues, res.issues...)
	}

	j.mu.Lock()
	j.Issues = allIssues
	j.InstCounts = counts
	j.InstErrors = errs
	j.LastSync = time.Now().Format("15:04:05")
	j.mu.Unlock()

	j.syncPanelSpecFromIssues(p, allIssues, errCount)
}

func (j *JiraModuleState) syncPanelSpecFromIssues(p *PanelSpec, issues []JiraIssue, errCount int) {
	if p == nil {
		return
	}
	todoCnt, progCnt, doneCnt := 0, 0, 0
	for _, iss := range issues {
		switch iss.ColumnCategory() {
		case 1:
			progCnt++
		case 2:
			doneCnt++
		default:
			todoCnt++
		}
	}
	total := len(issues)
	p.LastUpdated = time.Now().Format("15:04:05")
	p.BadgeText = fmt.Sprintf(T("%d Tickets (%d Prog)"), total, progCnt)
	if errCount > 0 && total == 0 {
		p.Status = "warn"
	} else {
		p.Status = "ok"
	}
	p.Metrics = []PanelMetric{
		{Label: T("Gesamt (JQL)"), Value: fmt.Sprintf("%d", total), Unit: "Tickets", Status: "info", Progress: float64(minInt(total*5, 100))},
		{Label: T("To Do / In Arbeit"), Value: fmt.Sprintf("%d / %d", todoCnt, progCnt), Unit: fmt.Sprintf("%d Done", doneCnt), Status: "ok", Progress: float64(minInt(progCnt*20, 100))},
	}
	var rows []PanelRow
	for idx, iss := range issues {
		if idx >= 5 {
			break
		}
		st := "info"
		switch iss.ColumnCategory() {
		case 1:
			st = "warn"
		case 2:
			st = "ok"
		}
		rows = append(rows, PanelRow{
			Left:   fmt.Sprintf("[%s] %s", iss.Key, truncateStr(iss.Summary, 38)),
			Right:  iss.InstanceName + " ↗",
			Badge:  strings.ToUpper(truncateStr(iss.StatusName, 14)),
			Status: st,
			URL:    iss.URL,
		})
	}
	p.Rows = rows
}

func (j *JiraModuleState) fetchInstanceJQL(ctx context.Context, inst JiraInstanceConfig) ([]JiraIssue, error) {
	jql := strings.TrimSpace(inst.JQLQuery)
	if jql == "" {
		jql = defaultJiraJQL
	}
	found, err := j.searchJQL(ctx, inst, jql, 50)
	if err != nil {
		return nil, err
	}
	out := make([]JiraIssue, 0, len(found))
	for _, f := range found {
		out = append(out, f.JiraIssue)
	}
	return out, nil
}

// jiraAuthHeader is Basic auth (e-mail + API token, Cloud) or Bearer (PAT, Data Center).
func jiraAuthHeader(inst JiraInstanceConfig) string {
	if inst.Email != "" {
		creds := strings.TrimSpace(inst.Email) + ":" + strings.TrimSpace(inst.APIToken)
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(creds))
	}
	return "Bearer " + strings.TrimSpace(inst.APIToken)
}

// foundIssue is a JQL hit with the dates the week board sorts by (zero when unset).
type foundIssue struct {
	JiraIssue
	Due      time.Time // duedate, a day without time, local
	Resolved time.Time
}

// searchJQL runs jql on one instance: Cloud's /rest/api/3/search/jql, else Data Center's /rest/api/2/search.
func (j *JiraModuleState) searchJQL(ctx context.Context, inst JiraInstanceConfig, jql string, max int) ([]foundIssue, error) {
	found, err := j.searchJQLOnce(ctx, inst, jql, max)
	if ctx.Err() == nil {
		logOutcome("jira", inst.Name+" search", err)
	}
	return found, err
}

func (j *JiraModuleState) searchJQLOnce(ctx context.Context, inst JiraInstanceConfig, jql string, max int) ([]foundIssue, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(inst.BaseURL), "/")
	payload, _ := json.Marshal(map[string]any{
		"jql":        jql,
		"maxResults": max,
		"fields":     []string{"summary", "status", "priority", "issuetype", "updated", "duedate", "resolutiondate"},
	})

	endpoints := []string{
		baseURL + "/rest/api/3/search/jql",
		baseURL + "/rest/api/2/search",
	}

	var lastErr error
	for _, ep := range endpoints {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, ep, bytes.NewReader(payload))
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		req.Header.Set("Authorization", jiraAuthHeader(inst))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")

		resp, err := j.httpCli.Do(req)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		cancel()

		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusMethodNotAllowed {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}

		var parsed struct {
			Issues []struct {
				Key    string `json:"key"`
				Fields struct {
					Summary string `json:"summary"`
					Status  struct {
						Name           string `json:"name"`
						StatusCategory struct {
							Key string `json:"key"`
						} `json:"statusCategory"`
					} `json:"status"`
					Priority *struct {
						Name string `json:"name"`
					} `json:"priority"`
					IssueType struct {
						Name string `json:"name"`
					} `json:"issuetype"`
					Updated        string `json:"updated"`
					DueDate        string `json:"duedate"`
					ResolutionDate string `json:"resolutiondate"`
				} `json:"fields"`
			} `json:"issues"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}

		var out []foundIssue
		for _, raw := range parsed.Issues {
			f := raw.Fields
			iss := JiraIssue{
				InstanceID:   inst.ID,
				InstanceName: inst.Name,
				BaseURL:      baseURL,
				Key:          raw.Key,
				Summary:      f.Summary,
				StatusName:   f.Status.Name,
				CategoryKey:  f.Status.StatusCategory.Key,
				IssueType:    f.IssueType.Name,
				Updated:      parseJiraTime(f.Updated),
				URL:          fmt.Sprintf("%s/browse/%s", baseURL, url.PathEscape(raw.Key)),
			}
			if f.Priority != nil {
				iss.Priority = f.Priority.Name
			}
			fi := foundIssue{JiraIssue: iss, Resolved: parseJiraTime(f.ResolutionDate)}
			if d, err := time.ParseInLocation("2006-01-02", f.DueDate, time.Local); err == nil {
				fi.Due = d
			}
			out = append(out, fi)
		}
		return out, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("no supported search endpoint on %s", baseURL)
}

// parseJiraTime reads Jira's "2026-11-09T15:36:20.527+0100" (and RFC 3339) as local time; zero when empty.
func parseJiraTime(s string) time.Time {
	for _, layout := range []string{"2006-01-02T15:04:05.000-0700", "2006-01-02T15:04:05-0700", time.RFC3339Nano} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Local()
		}
	}
	return time.Time{}
}

func (j *JiraModuleState) FilteredIssues() []JiraIssue {
	j.mu.RLock()
	defer j.mu.RUnlock()

	q := ""
	if j.SearchQuery != nil {
		q = strings.ToLower(strings.TrimSpace(j.SearchQuery.Peek()))
	}
	var out []JiraIssue
	for _, iss := range j.Issues {
		if j.FilterInstanceID != "" && iss.InstanceID != j.FilterInstanceID {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(iss.Key), q) &&
				!strings.Contains(strings.ToLower(iss.Summary), q) &&
				!strings.Contains(strings.ToLower(iss.StatusName), q) &&
				!strings.Contains(strings.ToLower(iss.InstanceName), q) {
				continue
			}
		}
		out = append(out, iss)
	}
	return out
}

func defaultDemoJiraIssues() []JiraIssue {
	return []JiraIssue{
		{
			InstanceID:   "demo",
			InstanceName: T("Privat"),
			BaseURL:      "https://example.atlassian.net",
			Key:          "OMACOVE-101",
			Summary:      T("Jira Quick-Access & Atlassian Status als native System-Module integrieren"),
			StatusName:   "In Progress",
			CategoryKey:  "indeterminate",
			Priority:     "High",
			IssueType:    "Story",
			URL:          "https://example.atlassian.net/browse/OMACOVE-101",
		},
		{
			InstanceID:   "demo",
			InstanceName: T("Kunde A"),
			BaseURL:      "https://kunde-a.atlassian.net",
			Key:          "CLOUD-402",
			Summary:      T("JQL Counter & 3-Spalten Kanban-Board direkt im Popover bereitstellen"),
			StatusName:   "To Do",
			CategoryKey:  "new",
			Priority:     "Medium",
			IssueType:    "Task",
			URL:          "https://kunde-a.atlassian.net/browse/CLOUD-402",
		},
		{
			InstanceID:   "demo",
			InstanceName: T("Kunde B"),
			BaseURL:      "https://kunde-b.atlassian.net",
			Key:          "UAT-88",
			Summary:      T("Automatischer Import aus ~/.jira-quick-access/config.json abgeschlossen"),
			StatusName:   "Done",
			CategoryKey:  "done",
			Priority:     "High",
			IssueType:    "Task",
			URL:          "https://kunde-b.atlassian.net/browse/UAT-88",
		},
	}
}

// RefreshAtlassianStatusPanel fetches live status across https://status.atlassian.com and all 8 product statuspages.
func RefreshAtlassianStatusPanel(ctx context.Context, p *PanelSpec) {
	if p == nil {
		return
	}
	cli := &http.Client{Timeout: 8 * time.Second}

	type svcStat struct {
		idx       int
		name      string
		url       string
		indicator string
		desc      string
		incidents int
		ok        bool
	}

	ch := make(chan svcStat, len(DefaultAtlassianEndpoints))
	for i, ep := range DefaultAtlassianEndpoints {
		go func(idx int, endpoint AtlassianServiceEndpoint) {
			reqCtx, cancel := context.WithTimeout(ctx, 7*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint.URL+"/api/v2/summary.json", nil)
			if err != nil {
				ch <- svcStat{idx: idx, name: endpoint.Name, url: endpoint.URL}
				return
			}
			req.Header.Set("User-Agent", "OmaCove-AtlassianStatusMonitor/1.2")
			resp, err := cli.Do(req)
			if err != nil {
				ch <- svcStat{idx: idx, name: endpoint.Name, url: endpoint.URL}
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				ch <- svcStat{idx: idx, name: endpoint.Name, url: endpoint.URL}
				return
			}
			var sum statuspageSummary
			if err := json.NewDecoder(resp.Body).Decode(&sum); err != nil {
				ch <- svcStat{idx: idx, name: endpoint.Name, url: endpoint.URL}
				return
			}
			ind := strings.ToLower(strings.TrimSpace(sum.Status.Indicator))
			if ind == "" {
				ind = "none"
			}
			ch <- svcStat{
				idx:       idx,
				name:      endpoint.Name,
				url:       endpoint.URL,
				indicator: ind,
				desc:      sum.Status.Description,
				incidents: len(sum.Incidents),
				ok:        true,
			}
		}(i, ep)
	}

	results := make([]svcStat, 0, len(DefaultAtlassianEndpoints))
	for range DefaultAtlassianEndpoints {
		results = append(results, <-ch)
	}
	sort.Slice(results, func(i, j int) bool { return results[i].idx < results[j].idx })

	operationalCnt := 0
	unreachableCnt := 0
	totalIncidents := 0
	worstStatus := "ok"
	var rows []PanelRow

	for _, r := range results {
		if !r.ok {
			unreachableCnt++
			rows = append(rows, PanelRow{
				Left:   r.name,
				Right:  T("nicht erreichbar ↗"),
				Badge:  T("UNBEKANNT"),
				Status: "info",
				URL:    r.url,
			})
			continue
		}
		totalIncidents += r.incidents
		rowStatus := "ok"
		badge := "OPERATIONAL"
		switch r.indicator {
		case "none":
			operationalCnt++
		case "minor", "maintenance":
			rowStatus = "warn"
			badge = strings.ToUpper(r.indicator)
			if worstStatus == "ok" {
				worstStatus = "warn"
			}
		case "major", "critical":
			rowStatus = "crit"
			badge = strings.ToUpper(r.indicator)
			worstStatus = "crit"
		default:
			operationalCnt++
		}
		right := "Statuspage ↗"
		if r.incidents > 0 {
			right = fmt.Sprintf("%d Incident(s) ↗", r.incidents)
		} else if rowStatus != "ok" && r.desc != "" {
			right = truncateStr(r.desc, 28) + " ↗"
		}
		rows = append(rows, PanelRow{
			Left:   r.name,
			Right:  right,
			Badge:  badge,
			Status: rowStatus,
			URL:    r.url,
		})
	}

	p.LastUpdated = time.Now().Format("15:04:05")
	p.Status = worstStatus
	if totalIncidents > 0 {
		p.BadgeText = fmt.Sprintf("⚠ %d Incident(s)", totalIncidents)
	} else if unreachableCnt == len(DefaultAtlassianEndpoints) {
		p.BadgeText = "Offline?"
		p.Status = "info"
	} else {
		p.BadgeText = fmt.Sprintf("%d/%d Operational", operationalCnt, len(DefaultAtlassianEndpoints))
	}
	p.Metrics = []PanelMetric{
		{
			Label:    T("Atlassian Cloud Dienste"),
			Value:    fmt.Sprintf("%d / %d", operationalCnt, len(DefaultAtlassianEndpoints)),
			Unit:     "OK",
			Status:   worstStatus,
			Progress: float64(operationalCnt) / float64(len(DefaultAtlassianEndpoints)) * 100,
		},
		{
			Label:    T("Aktive Störungen"),
			Value:    fmt.Sprintf("%d", totalIncidents),
			Unit:     "Incidents",
			Status:   map[bool]string{true: "warn", false: "ok"}[totalIncidents > 0],
			Progress: map[bool]float64{true: 100, false: 5}[totalIncidents > 0],
		},
	}
	p.Rows = rows
}

// OpenEmbeddedTicketWindow opens a native WebKit window for the selected Jira issue,
// stripping bloated Atlassian navigation headers just like jira-quick-access.
func (a *App) OpenEmbeddedTicketWindow(iss JiraIssue) {
	if a.Jira == nil {
		return
	}
	if a.Jira.ticketWin != nil && !a.Jira.ticketWin.IsDestroyed() {
		a.Jira.ticketWin.Destroy()
		a.Jira.ticketWin = nil
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:     fmt.Sprintf("%s — %s (%s)", iss.Key, iss.Summary, iss.InstanceName),
		Width:     860,
		Height:    640,
		MinWidth:  640,
		MinHeight: 460,
	})
	a.Jira.ticketWin = win
	win.Page().LoadURL(iss.URL)
	win.Page().OnDOMReady(func() {
		// Hide bulky top Jira navigation bars for clean focus on the ticket
		_, _ = win.Page().Eval(`
			(function(){
				const style = document.createElement('style');
				style.textContent = 'header[role="banner"], #ak-main-navigation { display: none !important; }';
				document.head.appendChild(style);
			})();
		`)
	})
}

// OpenFullJiraBoardWindow opens a dedicated wide 3-column Kanban Board window (To Do / In Progress / Done).
func (a *App) OpenFullJiraBoardWindow(p *PanelSpec) {
	if a.Jira == nil {
		return
	}
	if a.Jira.boardWin != nil && !a.Jira.boardWin.IsDestroyed() {
		// Its live sections follow the app's state: showing it is enough.
		a.Jira.boardWin.Show()
		a.Jira.boardWin.Focus()
		return
	}
	a.Jira.ViewMode.Set(1) // Board mode
	a.Jira.boardWin = mygo.NewWindow(mygo.WindowOptions{
		Title:     "OmaCove — Jira Quick-Access Board (To Do • In Progress • Done)",
		Width:     1080,
		Height:    680,
		MinWidth:  820,
		MinHeight: 500,
		Content: ui.View(Localized(func() {
			a.renderJiraQuickAccessModule(p, nil)
		})),
	})
}

// renderJiraQuickAccessModule renders the built-in Jira Quick-Access module (Multi-Instance JQL Counter, List, 3-Column Board & Settings).
// It keeps its own live sections: the search field and the JQL inputs stay outside them,
// and so do the scroll views, so a background refresh keeps the focus and the scroll offset.
func (a *App) renderJiraQuickAccessModule(p *PanelSpec, onClose func()) {
	j := a.Jira
	if j == nil {
		return
	}

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Gap(8)).Children(func() {
		// Header Row
		a.panelHeader(ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)), p).Children(func() {
			a.live(func() {
				sBg, sFg := statusColors(paletteTheme, p.Status)
				ui.Text(p.Icon+" "+T(p.Title)).Style(style.FontSize(14), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(120), style.SingleLine(true))
				pillBadge(p.BadgeText, sBg, sFg)
			})
			ui.Button("⤢").Key("jira-open-board-win").Tooltip(T("Board in großem Fenster öffnen")).OnClick(func() {
				a.OpenFullJiraBoardWindow(p)
			})
			ui.Button("↻").Key("jira-refresh-btn").Tooltip(T("Alle Jira-Instanzen (JQL) jetzt abfragen")).OnClick(func() {
				go func() {
					j.RefreshJiraPanel(context.Background(), p)
					a.updateUI(func() {
						a.syncAllPanelRuntimes()
						a.toast(T("Jira JQL für alle Instanzen aktualisiert"))
					})
				}()
			})
			closeButton("jira-close-btn", onClose)
		})

		// Instance Beacons / Filter Pills + View Mode Segmented Control
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
			a.live(func() {
				j.mu.RLock()
				totalIssues := len(j.Issues)
				instCounts := make(map[string]int, len(j.InstCounts))
				for k, v := range j.InstCounts {
					instCounts[k] = v
				}
				instErrors := make(map[string]string, len(j.InstErrors))
				for k, v := range j.InstErrors {
					instErrors[k] = v
				}
				lastSync := j.LastSync
				instances := append([]JiraInstanceConfig(nil), j.Instances...)
				j.mu.RUnlock()

				instancePill("jira-inst-all", fmt.Sprintf(T("Alle (%d)"), totalIssues), j.FilterInstanceID == "", a.do(func() {
					j.FilterInstanceID = ""
				}))
				for _, inst := range instances {
					if !inst.Enabled {
						continue
					}
					id := inst.ID
					lbl := fmt.Sprintf("%s (%d)", inst.Name, instCounts[id])
					if instErrors[id] != "" {
						lbl = inst.Name + " (⚠)"
					}
					instancePill("jira-inst-"+id, lbl, j.FilterInstanceID == id, a.do(func() {
						if j.FilterInstanceID == id {
							j.FilterInstanceID = ""
						} else {
							j.FilterInstanceID = id
						}
					}))
				}

				ui.Spacer()
				if lastSync != "" {
					ui.Text(T("Stand ")+lastSync).Style(style.FontSize(10.5), style.TextColor(style.Palette.TextMuted))
				}
			})
			ui.Segmented(j.ViewMode, T("📋 Liste"), "🗂️ Board", "⚙️ JQL").Key("jira-view-mode")
		})

		ui.DynamicOn(j.ViewMode.Get, func(mode int) {
			switch mode {
			case 0:
				// Mode 0: Ticket List + Search + Direct Ticket/Branch/Browser Actions
				ui.TextInput(j.SearchQuery).
					Placeholder(T("Tickets filtern nach Key, Titel, Status oder Instanz...")).Key("jira-search-in").
					Style(style.Width(style.Fill))

				ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						liveOn(a, j.SearchQuery.Get, func(string) { a.renderJiraIssueList(j.FilteredIssues()) })
					})
				})

			case 1:
				// Mode 1: 3-Column Kanban Board (To Do / In Progress / Done)
				colTitles := [3]string{"To Do", "In Progress", "Done"}
				colColors := [3]style.Color{style.Palette.Accent, style.Palette.Warning, style.Palette.Success}
				column := func(cIdx int) []JiraIssue {
					var out []JiraIssue
					for _, iss := range j.FilteredIssues() {
						if iss.ColumnCategory() == cIdx {
							out = append(out, iss)
						}
					}
					return out
				}

				ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Gap(8)).Children(func() {
					for colIdx := 0; colIdx < 3; colIdx++ {
						cIdx := colIdx
						colCol := colColors[cIdx]

						ui.Column().Key(fmt.Sprintf("jira-board-col-%d", cIdx)).
							Style(style.Grow(1), style.Height(style.Fill), style.Padding(8), style.Radius(8), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Surface), style.Gap(6)).Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
								ui.Text(colTitles[cIdx]).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(colCol), style.Grow(1))
								a.live(func() {
									pillBadge(fmt.Sprintf("%d", len(column(cIdx))), colCol.Alpha(0.20), colCol)
								})
							})
							ui.Divider()
							ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
								ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
									a.live(func() {
										for _, iss := range column(cIdx) {
											a.renderJiraBoardCard(iss, colCol)
										}
									})
								})
							})
						})
					}
				})

			case 2:
				// Mode 2: Multi-Instance & JQL Configuration + 1-Click ~/.jira-quick-access Import
				ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Children(func() { a.renderJiraInstanceEditor("jira") })
			}
		})
	})
}

// renderJiraIssueList is the list of Jira Quick-Access: a card per ticket with copy/branch/browser actions.
func (a *App) renderJiraIssueList(issues []JiraIssue) {
	if len(issues) == 0 {
		ui.Text(T("Keine Tickets für diesen Filter gefunden.")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	}
	for _, iss := range issues {
		issCopy := iss
		colCat := issCopy.ColumnCategory()
		catBadgeCol := style.Palette.Accent
		if colCat == 1 {
			catBadgeCol = style.Palette.Warning
		} else if colCat == 2 {
			catBadgeCol = style.Palette.Success
		}

		ui.Column().Key("jira-row-"+issCopy.InstanceID+"-"+issCopy.Key).
			Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Surface), style.Gap(4), style.Cursor(style.CursorPointer)).
			OnClick(func() {
				a.OpenEmbeddedTicketWindow(issCopy)
			}).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
				pillBadge(issCopy.Key, style.Palette.Accent.Alpha(0.20), style.Palette.Accent)
				pillBadge(issCopy.InstanceName, style.Palette.Border.Alpha(0.6), style.Palette.TextMuted)
				pillBadge(strings.ToUpper(issCopy.StatusName), catBadgeCol.Alpha(0.20), catBadgeCol)
				ui.Spacer()
				ui.Button("📋 Key").Key("jira-key-" + issCopy.Key).Tooltip(T("Ticket-Key kopieren")).OnClick(func() {
					copyText(issCopy.Key)
					a.toast(T("Kopiert: ") + issCopy.Key)
				})
				ui.Button("🌿 Branch").Key("jira-br-" + issCopy.Key).Tooltip(T("Git-Branch-Namen kopieren: ") + issCopy.GitBranchName()).OnClick(func() {
					br := issCopy.GitBranchName()
					copyText(br)
					a.toast(T("Git-Branch kopiert: ") + br)
				})
				ui.Button("↗").Key("jira-ext-" + issCopy.Key).Tooltip(T("Im Standard-Browser öffnen")).OnClick(func() {
					_ = mygo.Shell.OpenExternal(issCopy.URL)
				})
			})
			ui.Text(issCopy.Summary).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true))
		})
	}
}

// renderJiraBoardCard is a ticket in a column of the Jira Quick-Access board.
func (a *App) renderJiraBoardCard(iss JiraIssue, colCol style.Color) {
	ui.Column().Key(fmt.Sprintf("jira-bd-card-%s-%s", iss.InstanceID, iss.Key)).
		Style(style.Width(style.Fill), style.Padding(7, 8), style.Radius(6), style.BorderWidth(1), style.BorderColor(colCol.Alpha(0.45)), style.Background(style.Palette.Background), style.Gap(3), style.Cursor(style.CursorPointer)).
		OnClick(func() {
			a.OpenEmbeddedTicketWindow(iss)
		}).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4)).Children(func() {
			ui.Text(iss.Key).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(colCol), style.Grow(1), style.SingleLine(true))
			ui.Text(iss.InstanceName).Style(style.FontSize(10), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			ui.Button("↗").Key("bd-open-" + iss.Key).OnClick(func() {
				_ = mygo.Shell.OpenExternal(iss.URL)
			})
		})
		ui.Text(iss.Summary).Style(style.FontSize(11), style.MaxLines(2))
	})
}

// instancesShape names the instances as the editor lists them: when it changes, the list is made anew.
func (j *JiraModuleState) instancesShape() string {
	j.mu.RLock()
	defer j.mu.RUnlock()
	var b strings.Builder
	for _, inst := range j.Instances {
		fmt.Fprintf(&b, "%s|%s|%s|%t\n", inst.ID, inst.Name, inst.BaseURL, inst.Enabled)
	}
	return b.String()
}

// updateInstance changes the instance id under the lock.
func (j *JiraModuleState) updateInstance(id string, fn func(inst *JiraInstanceConfig)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for i := range j.Instances {
		if j.Instances[i].ID == id {
			fn(&j.Instances[i])
			return
		}
	}
}

// renderJiraInstanceEditor manages the Jira instances all Jira modules use: switch, JQL of
// Jira Quick-Access, remove, add, import. It sits in Jira Quick-Access (⚙️ JQL) and in the settings.
// It keeps its own live sections; its text inputs are outside them (callers need not wrap it).
func (a *App) renderJiraInstanceEditor(key string) {
	j := a.Jira
	a.live(func() { storageNote(j.StorageErr, T("API-Tokens"), "jira_instances.json") })
	ui.Column().Style(style.Width(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text(T("Konfigurierte Jira-Instanzen & JQL")).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.Grow(1))
				ui.Button(T("🔄 Aus ~/.jira-quick-access importieren")).Key(key + "-reimport-jqa").OnClick(a.do(func() {
					cnt := j.ImportFromJiraQuickAccess()
					a.jiraInstancesChanged(fmt.Sprintf(T("%d Jira-Instanzen aus ~/.jira-quick-access importiert!"), cnt))
				}))
			})

			// The rows are made anew when instances come, go or are switched; their JQL
			// inputs keep the focus while the counts refresh.
			ui.DynamicOn(func() string { a.rev.Get(); return j.instancesShape() }, func(string) {
				j.mu.RLock()
				list := append([]JiraInstanceConfig(nil), j.Instances...)
				j.mu.RUnlock()
				for idx, inst := range list {
					a.renderJiraInstanceRow(key, idx, inst)
				}
			})

			// Add a new Jira instance (Cloud: E-Mail + API-Token, Data Center: only PAT)
			ui.Column().Key(key+"-new-inst").
				Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.BorderWidth(1), style.BorderColor(style.Palette.Accent.Alpha(0.45)), style.Background(style.Palette.Surface), style.Gap(6)).Children(func() {
				ui.Text(T("➕ Neue Jira-Instanz")).Style(style.FontSize(12), style.FontWeight(style.Bold))
				infoBox(func() {
					ui.Text(T("Cloud: E-Mail des Atlassian-Kontos und ein API-Token. Data Center: E-Mail leer lassen und einen Personal Access Token eintragen. ")+
						T("Der Token kommt in den macOS-Schlüsselbund, nie in eine Datei oder zur KI. Aus dem Namen wird $JIRA_<NAME>_URL/_EMAIL/_API_TOKEN für eigene Panels.")).
						Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
					ui.Link(T("API-Token bei Atlassian erstellen ↗"), "https://id.atlassian.com/manage-profile/security/api-tokens").Key(key + "-token-link").Style(style.FontSize(11))
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					ui.TextInput(j.NewInstName).Placeholder(T("Name (z. B. Firma)")).Key(key + "-new-name").Style(style.Grow(1))
					ui.TextInput(j.NewInstURL).Placeholder(T("https://firma.atlassian.net")).Key(key + "-new-url").Style(style.Grow(2))
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					ui.TextInput(j.NewInstEmail).Placeholder(T("E-Mail (leer = Data Center PAT)")).Key(key + "-new-email").Style(style.Grow(1))
					ui.TextInput(j.NewInstToken).Placeholder(T("API-Token / PAT")).Password(true).Key(key + "-new-token").Style(style.Grow(1))
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.TextInput(j.NewInstJQL).Placeholder(defaultJiraJQL).Key(key + "-new-jql").Style(style.Grow(1))
					ui.PrimaryButton(T("Hinzufügen")).Key(key + "-new-add").
						Disabled(func() bool {
							return strings.TrimSpace(j.NewInstURL.Get()) == "" || strings.TrimSpace(j.NewInstToken.Get()) == ""
						}).OnClick(a.do(func() {
						name := strings.TrimSpace(j.NewInstName.Peek())
						baseURL := strings.TrimRight(strings.TrimSpace(j.NewInstURL.Peek()), "/")
						if name == "" {
							if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
								name = strings.Split(u.Host, ".")[0]
							} else {
								name = baseURL
							}
						}
						jql := strings.TrimSpace(j.NewInstJQL.Peek())
						if jql == "" {
							jql = defaultJiraJQL
						}
						j.mu.Lock()
						j.Instances = append(j.Instances, JiraInstanceConfig{
							ID:       fmt.Sprintf("inst-%d", time.Now().UnixNano()),
							Name:     name,
							BaseURL:  baseURL,
							Email:    strings.TrimSpace(j.NewInstEmail.Peek()),
							APIToken: strings.TrimSpace(j.NewInstToken.Peek()),
							JQLQuery: jql,
							Enabled:  true,
						})
						j.mu.Unlock()
						_ = j.Save()
						for _, sig := range []*ui.Signal[string]{j.NewInstName, j.NewInstURL, j.NewInstEmail, j.NewInstToken, j.NewInstJQL} {
							sig.Set("")
						}
						a.jiraInstancesChanged(T("Jira-Instanz '") + name + T("' hinzugefügt"))
					}))
				})
			})
		})
	})
}

// renderJiraInstanceRow is one instance in the editor: switch, name, count or error, JQL, remove, save.
func (a *App) renderJiraInstanceRow(key string, idx int, inst JiraInstanceConfig) {
	j := a.Jira
	id := inst.ID
	enabled := ui.NewSignal(inst.Enabled)
	jql := ui.NewSignal(inst.JQLQuery)
	ui.Column().Key(key+fmt.Sprintf("-cfg-inst-%d", idx)).
		Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Surface), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Switch(enabled, "").Key(key + fmt.Sprintf("-inst-sw-%d", idx)).OnChange(a.do(func() {
				j.updateInstance(id, func(in *JiraInstanceConfig) { in.Enabled = enabled.Peek() })
				_ = j.Save()
				a.jiraInstancesChanged("")
			}))
			ui.Text(inst.Name+" ("+inst.BaseURL+")").Style(style.FontSize(12), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
			a.live(func() {
				j.mu.RLock()
				errTxt, cnt := j.InstErrors[id], j.InstCounts[id]
				j.mu.RUnlock()
				if errTxt != "" {
					pillBadge(T("FEHLER: ")+truncateStr(errTxt, 24), style.Palette.Danger.Alpha(0.2), style.Palette.Danger)
				} else {
					pillBadge(fmt.Sprintf(T("%d Tickets"), cnt), style.Palette.Success.Alpha(0.2), style.Palette.Success)
				}
			})
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text("JQL Quick-Access:").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
			ui.TextInput(jql).OnChange(func() {
				j.updateInstance(id, func(in *JiraInstanceConfig) { in.JQLQuery = jql.Peek() })
			}).Key(key + fmt.Sprintf("-inst-jql-%d", idx)).Style(style.Grow(1))
			ui.Button("🗑").Key(key + fmt.Sprintf("-inst-del-%d", idx)).Tooltip(T("Instanz entfernen")).OnClick(a.do(func() {
				j.mu.Lock()
				removedName, found := "", false
				for i := range j.Instances {
					if j.Instances[i].ID == id {
						removedName, found = j.Instances[i].Name, true
						j.Instances = append(j.Instances[:i:i], j.Instances[i+1:]...)
						break
					}
				}
				j.mu.Unlock()
				if !found {
					return
				}
				_ = j.Save()
				a.toast(T("Jira-Instanz '") + removedName + T("' entfernt"))
				a.jiraInstancesChanged("")
			}))
			ui.Button(T("Speichern")).Key(key + fmt.Sprintf("-inst-save-%d", idx)).OnClick(a.do(func() {
				_ = j.Save()
				a.jiraInstancesChanged(T("JQL für '") + inst.Name + T("' gespeichert & aktualisiert"))
			}))
		})
	})
}

// jiraInstancesChanged reloads every Jira module after the instances changed.
func (a *App) jiraInstancesChanged(msg string) {
	for _, p := range a.panels {
		if strings.HasPrefix(p.BuiltinKind, "jira-") {
			a.refreshPanelAsync(p, "")
		}
	}
	if msg != "" {
		a.toast(msg)
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// jiraCredVar is one variable a Jira instance provides to panel commands.
type jiraCredVar struct {
	Name, Value, Description string
}

// credentialVars lists, per Jira instance, $JIRA_<NAME>_URL, _EMAIL and _API_TOKEN,
// so panels can call the Jira and Atlassian REST APIs without a second copy of the
// token in the vault. Instance names that normalize to the same name get _2, _3, ….
func (j *JiraModuleState) credentialVars() []jiraCredVar {
	if j == nil {
		return nil
	}
	j.mu.RLock()
	defer j.mu.RUnlock()
	var out []jiraCredVar
	used := map[string]int{}
	for _, inst := range j.Instances {
		if strings.TrimSpace(inst.BaseURL) == "" {
			continue
		}
		host := strings.TrimPrefix(strings.TrimPrefix(strings.TrimRight(inst.BaseURL, "/"), "https://"), "http://")
		name := NormalizeEnvVarName(inst.Name)
		if name == "" {
			name = NormalizeEnvVarName(strings.SplitN(host, ".", 2)[0])
		}
		prefix := "JIRA_" + name
		if used[prefix]++; used[prefix] > 1 {
			prefix = fmt.Sprintf("%s_%d", prefix, used[prefix])
		}
		label := fmt.Sprintf(T("Jira-Instanz „%s“ (%s)"), inst.Name, host)
		out = append(out, jiraCredVar{prefix + "_URL", strings.TrimRight(inst.BaseURL, "/"), label + T(": Basis-URL für /rest/api/3/…")})
		if inst.Email != "" {
			out = append(out, jiraCredVar{prefix + "_EMAIL", inst.Email, label + T(": E-Mail für Basic Auth")})
		}
		if inst.APIToken != "" {
			out = append(out, jiraCredVar{prefix + "_API_TOKEN", inst.APIToken, label + T(": Atlassian-API-Token für Basic Auth (E-Mail:Token)")})
		}
	}
	return out
}

// CredentialEnv returns the Jira instances' variables as KEY=VALUE pairs.
func (j *JiraModuleState) CredentialEnv() []string {
	var env []string
	for _, v := range j.credentialVars() {
		env = append(env, v.Name+"="+v.Value)
	}
	return env
}

// CredentialCatalog describes the Jira variables for the AI – names and purpose, never values.
func (j *JiraModuleState) CredentialCatalog() []CredentialMeta {
	var metas []CredentialMeta
	for _, v := range j.credentialVars() {
		metas = append(metas, CredentialMeta{Name: v.Name, Description: v.Description})
	}
	return metas
}
