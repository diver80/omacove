package omacove

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// PanelType distinguishes between GPU-rendered mygo/ui declarative panels ("native")
// and free-form HTML/CSS/JS WebView micro-panels ("html").
type PanelType string

const (
	PanelTypeNative PanelType = "native"
	PanelTypeHTML   PanelType = "html"
	// PanelTypeJSX is a widget: a .jsx file in the widgets folder (widget_engine.go).
	// The native and HTML panels of before are converted to it as OmaCove starts.
	PanelTypeJSX PanelType = "jsx"
)

// PanelMetric represents a KPI / gauge card inside a native status panel.
type PanelMetric struct {
	Label    string  `json:"label"`
	Value    string  `json:"value"`
	Unit     string  `json:"unit,omitempty"`
	Trend    string  `json:"trend,omitempty"`
	Status   string  `json:"status,omitempty"`   // "ok", "warn", "crit", "info"
	Progress float64 `json:"progress,omitempty"` // 0..100 optional progress bar
}

// PanelRow represents a structured status row inside a native status panel.
type PanelRow struct {
	Left   string `json:"left"`
	Right  string `json:"right"`
	Badge  string `json:"badge,omitempty"`
	Status string `json:"status,omitempty"` // "ok", "warn", "crit", "info"
	URL    string `json:"url,omitempty"`    // Optional clickable link (e.g. mydealz/Idealo offer URL)
}

// PanelAction represents an interactive action button inside a status panel.
type PanelAction struct {
	Label   string `json:"label"`
	Command string `json:"command,omitempty"` // Shell command executed on click
	URL     string `json:"url,omitempty"`     // Optional URL opened on click
	Style   string `json:"style,omitempty"`   // "primary", "danger", "default"
}

// PanelSnapshot keeps the restorable parts of a PanelSpec for Undo in PromptHistory.
type PanelSnapshot struct {
	Title          string        `json:"title,omitempty"`
	Subtitle       string        `json:"subtitle,omitempty"`
	Icon           string        `json:"icon,omitempty"`
	BadgeText      string        `json:"badge_text,omitempty"`
	Status         string        `json:"status,omitempty"`
	Type           PanelType     `json:"type,omitempty"`
	RefreshSeconds int           `json:"refresh_seconds,omitempty"`
	Command        string        `json:"command,omitempty"`
	Metrics        []PanelMetric `json:"metrics,omitempty"`
	Rows           []PanelRow    `json:"rows,omitempty"`
	Actions        []PanelAction `json:"actions,omitempty"`
	HTML           string        `json:"html,omitempty"`
	Source         string        `json:"source,omitempty"` // a widget's .jsx file
}

// PromptStep records each prompt in the 2-Prompt (Create -> Refine) workflow.
type PromptStep struct {
	Step      int            `json:"step"`
	Prompt    string         `json:"prompt"`
	Provider  string         `json:"provider"`
	Model     string         `json:"model"`
	Timestamp string         `json:"timestamp"`
	Snapshot  *PanelSnapshot `json:"snapshot,omitempty"`
}

// PanelSpec defines a complete OmaCove status panel, desktop widget, or mini-app
// (inspired by Omarchy & OmaLauncher: supports both "native" mygo/ui and "html" WebView).
type PanelSpec struct {
	ID                   string        `json:"id"`
	Title                string        `json:"title"`
	Subtitle             string        `json:"subtitle"`
	Kind                 string        `json:"kind,omitempty"`          // "widget" (desktop tile), "app" (interactive view), "panel" (menubar popover)
	GridSize             string        `json:"grid_size,omitempty"`     // e.g. "3x3" (half width) or "6x2" (full width) like OmaLauncher
	RequiresBrew         []string      `json:"requires_brew,omitempty"` // Homebrew packages required by command (macOS equivalent of requires { pacman: [...] })
	Icon                 string        `json:"icon"`                    // Emoji or short symbol for Menubar Tray / Tile
	BadgeText            string        `json:"badge_text"`              // Text shown next to Icon in macOS Menubar
	MenuBarText          string        `json:"menubar_text,omitempty"`  // the user's own menu bar text; "{status}" stands for BadgeText
	Status               string        `json:"status"`                  // "ok", "warn", "crit", "info"
	Type                 PanelType     `json:"type"`                    // "native" (mygo/ui) or "html" (WebView)
	IsBuiltin            bool          `json:"is_builtin,omitempty"`    // True for pre-delivered system modules (not AI-editable)
	BuiltinKind          string        `json:"builtin_kind,omitempty"`  // "atlassian-status", "jira-quick-access", "jira-activity", "jira-week"
	Enabled              bool          `json:"enabled"`                 // Show in macOS Menubar as Tray + Flyout
	PinnedFloating       bool          `json:"pinned_floating"`         // Also pin as floating desktop HUD / Home-Screen Widget tile
	RefreshSeconds       int           `json:"refresh_seconds"`         // Auto-refresh interval in seconds (0 AI tokens used!)
	Width                int           `json:"width"`
	Height               int           `json:"height"`
	Command              string        `json:"command,omitempty"` // Optional shell script to refresh data dynamically
	Metrics              []PanelMetric `json:"metrics,omitempty"`
	Rows                 []PanelRow    `json:"rows,omitempty"`
	Actions              []PanelAction `json:"actions,omitempty"`
	HTML                 string        `json:"html,omitempty"` // Used when Type == "html" (or hybrid preview)
	PromptHistory        []PromptStep  `json:"prompt_history,omitempty"`
	LastUpdated          string        `json:"last_updated,omitempty"`
	LastCommandOut       string        `json:"last_command_out,omitempty"`
	LastCheckMsg         string        `json:"last_check_msg,omitempty"`          // Output from omacove-check (owl-check equivalent)
	Config               *ModuleConfig `json:"config,omitempty"`                  // settings of a built-in module (module_config.go)
	DashboardOff         bool          `json:"dashboard_off,omitempty"`           // not a tile on the dashboard (the third switch)
	DashboardSize        string        `json:"dashboard_size,omitempty"`          // its tile: "small", "medium", "tall" or "wide" ("" chooses)
	NotifyOnStatusChange bool          `json:"notify_on_status_change,omitempty"` // send a macOS notification when status changes

	// Widgets (Type "jsx"): the code lives in <id>.jsx, the rest in .omacove/<id>.json.
	Source         string     `json:"source,omitempty"`          // the widget's code (in .omacove bundles and the AI's answers; not in the state file)
	Renamed        bool       `json:"renamed,omitempty"`         // the user named it: its meta.title no longer does
	DesktopPos     *widgetPos `json:"desktop_pos,omitempty"`     // where the user put it on the desktop (⌥-drag)
	DesktopDisplay int        `json:"desktop_display,omitempty"` // the display it shows on, 0 = the main one
	Sidebar        *bool      `json:"sidebar,omitempty"`         // its icon in the sidebar; nil: widgets yes, modules when shown elsewhere (inSidebar)

	// LastRunError says why the last run of Command failed ("" when it worked); the panel
	// then shows as failed. Not saved: the next run tells again.
	LastRunError string `json:"-"`
}

// Snapshot copies the restorable content of p so a later refinement can be undone.
func (p *PanelSpec) Snapshot() *PanelSnapshot {
	if p == nil {
		return nil
	}
	s := &PanelSnapshot{
		Title:          p.Title,
		Subtitle:       p.Subtitle,
		Icon:           p.Icon,
		BadgeText:      p.BadgeText,
		Status:         p.Status,
		Type:           p.Type,
		RefreshSeconds: p.RefreshSeconds,
		Command:        p.Command,
		HTML:           p.HTML,
		Source:         p.Source,
	}
	if len(p.Metrics) > 0 {
		s.Metrics = append([]PanelMetric(nil), p.Metrics...)
	}
	if len(p.Rows) > 0 {
		s.Rows = append([]PanelRow(nil), p.Rows...)
	}
	if len(p.Actions) > 0 {
		s.Actions = append([]PanelAction(nil), p.Actions...)
	}
	return s
}

// RestoreSnapshot applies a saved PanelSnapshot back onto p, keeping user placement/history.
func (p *PanelSpec) RestoreSnapshot(s *PanelSnapshot) {
	if p == nil || s == nil {
		return
	}
	if p.Type == PanelTypeJSX { // a widget is its file; a step from before JSX can't come back
		if s.Source != "" {
			p.Source = s.Source
			p.LastRunError = ""
		}
		return
	}
	p.Title = s.Title
	p.Subtitle = s.Subtitle
	p.Icon = s.Icon
	p.BadgeText = s.BadgeText
	p.Status = s.Status
	p.Type = s.Type
	p.RefreshSeconds = s.RefreshSeconds
	p.Command = s.Command
	p.HTML = s.HTML
	p.Metrics = append([]PanelMetric(nil), s.Metrics...)
	p.Rows = append([]PanelRow(nil), s.Rows...)
	p.Actions = append([]PanelAction(nil), s.Actions...)
	p.LastRunError = ""
	p.Normalize()
}

// commandTimeout is how long a panel's command may run before it is stopped.
const commandTimeout = 18 * time.Second

// DynamicCommandOutput allows a panel's shell Command to return JSON that dynamically overrides
// badge_text, status, metrics, or rows on every refresh cycle.
type DynamicCommandOutput struct {
	BadgeText string        `json:"badge_text,omitempty"`
	Status    string        `json:"status,omitempty"`
	Subtitle  string        `json:"subtitle,omitempty"`
	Metrics   []PanelMetric `json:"metrics,omitempty"`
	Rows      []PanelRow    `json:"rows,omitempty"`
}

// Normalize ensures valid dimensions, defaults, and IDs.
func (p *PanelSpec) Normalize() {
	if p.ID == "" {
		p.ID = Slugify(p.Title)
		if p.ID == "" {
			p.ID = fmt.Sprintf("panel-%d", time.Now().Unix())
		}
	}
	// Only OmaCove's own modules are built in, and they run Go code, no script: a widget
	// file, a made-up kind (from the AI, a file in the folder or an import) or a script on a
	// module would otherwise pass as built in and skip the approval.
	if p.Type == PanelTypeJSX || !isKnownBuiltinKind(p.BuiltinKind) {
		p.BuiltinKind, p.IsBuiltin = "", false
	}
	if p.BuiltinKind != "" {
		p.Command = ""
		for i := range p.Actions {
			p.Actions[i].Command = ""
		}
	}
	if p.BuiltinKind == BuiltinAgentUsage && p.Height < agentUsageHeight() {
		p.Height = agentUsageHeight() // Antigravity installed since: room for its section
	}
	if p.BuiltinKind != "" {
		p.IsBuiltin = true
		p.Type = PanelTypeNative // system modules render natively (board, ticket viewer)
	}
	if p.Kind == "" {
		p.Kind = "panel"
	}
	if p.GridSize == "" {
		if p.Kind == "widget" {
			p.GridSize = "3x3"
		} else {
			p.GridSize = "6x2"
		}
	}
	if p.Type != PanelTypeHTML && p.Type != PanelTypeJSX {
		p.Type = PanelTypeNative
	}
	if p.Icon == "" {
		p.Icon = "⚡"
	}
	if p.Status == "" {
		p.Status = "ok"
	}
	if p.RefreshSeconds <= 0 {
		p.RefreshSeconds = 30
	}
	if p.Width < 280 {
		p.Width = 380
	}
	if p.Height < 220 {
		p.Height = 360
	}
}

// CheckPanelSpec is the macOS equivalent of OmaLauncher's `owl-check <file>`:
// It verifies required Homebrew dependencies (`requires_brew`), runs a live data refresh,
// and validates that the widget/app/panel layout has valid metrics/rows or HTML.
func (p *PanelSpec) CheckPanelSpec(ctx context.Context, extraEnv ...string) ([]string, error) {
	p.Normalize()
	var notes []string

	for _, pkg := range p.RequiresBrew {
		pkg = strings.TrimSpace(pkg)
		if pkg == "" {
			continue
		}
		if _, err := exec.LookPath(pkg); err != nil {
			notes = append(notes, fmt.Sprintf("brew package %q not in PATH (install via: brew install %s)", pkg, pkg))
		} else {
			notes = append(notes, fmt.Sprintf("brew dependency %q verified OK", pkg))
		}
	}

	if err := p.RunDataRefresh(ctx, extraEnv...); err != nil {
		return notes, fmt.Errorf("command execution failed: %w", err)
	}

	if p.Type == PanelTypeHTML && strings.TrimSpace(p.HTML) == "" {
		return notes, fmt.Errorf("panel %q has type=html but empty HTML body", p.ID)
	}
	if p.Type == PanelTypeNative && len(p.Metrics) == 0 && len(p.Rows) == 0 {
		notes = append(notes, "warning: native panel has 0 metrics and 0 rows")
	}

	summary := fmt.Sprintf("owl-check OK • kind=%s (%s) • badge=%q • %d metrics, %d rows",
		p.Kind, p.GridSize, p.BadgeText, len(p.Metrics), len(p.Rows))
	p.LastCheckMsg = summary
	return append(notes, summary), nil
}

// TrayLabel returns the compact string displayed in the macOS menu bar for this panel.
func (p *PanelSpec) TrayLabel() string {
	dot := ""
	switch p.Status {
	case "crit":
		dot = "🔴 "
	case "warn":
		dot = "🟠 "
	}
	if p.Type == PanelTypeJSX {
		// A widget's menubar export is the whole text; without one, its icon and title.
		label := strings.TrimSpace(p.BadgeText)
		if own := strings.TrimSpace(p.MenuBarText); own != "" {
			label = strings.TrimSpace(strings.ReplaceAll(own, MenuBarStatusToken, label))
		}
		if label == "" {
			label = strings.TrimSpace(p.Icon + " " + T(p.Title))
		}
		return dot + label
	}
	badge := strings.TrimSpace(p.BadgeText)
	if badge == "" {
		badge = T(p.Title)
	}
	if own := strings.TrimSpace(p.MenuBarText); own != "" {
		badge = strings.TrimSpace(strings.ReplaceAll(own, MenuBarStatusToken, strings.TrimSpace(p.BadgeText)))
	}
	return strings.TrimSpace(fmt.Sprintf("%s%s %s", dot, p.Icon, badge))
}

// MenuBarStatusToken in MenuBarText is replaced by the status text the panel's script reports.
const MenuBarStatusToken = "{status}"

// RunDataRefresh executes the panel's shell Command (with Vault credentials injected as env vars)
// and updates its live fields. It fails when the command is stopped after commandTimeout, or
// exits with an error without printing the panel's JSON; the panel then shows as failed
// (Status "crit", LastRunError) with its last data, and the run is logged.
func (p *PanelSpec) RunDataRefresh(ctx context.Context, extraEnv ...string) error {
	p.LastUpdated = time.Now().Format("15:04:05")
	cmdStr := strings.TrimSpace(p.Command)
	if cmdStr == "" {
		return nil
	}

	runCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	start := time.Now()
	cmd := exec.CommandContext(runCtx, scriptShell(), "-c", cmdStr)
	cmd.Env = append(os.Environ(), extraEnv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr // apart, so a warning on stderr doesn't break the JSON on stdout
	runErr := cmd.Run()
	run := panelRun{At: start, Duration: time.Since(start)}
	if runErr != nil {
		run.Exit = -1
		if ee, ok := runErr.(*exec.ExitError); ok {
			run.Exit = ee.ExitCode()
		}
	}

	raw := strings.TrimSpace(stdout.String())
	errOut := strings.TrimSpace(stderr.String())
	if raw == "" {
		raw = errOut // scripts that print everything to stderr worked before, too
	}
	p.LastCommandOut = raw
	run.Output = maskSecrets(firstLines(raw, 8, 200))
	parsedJSON := p.applyCommandOutput(raw)

	switch {
	case runCtx.Err() == context.DeadlineExceeded:
		run.Err = fmt.Sprintf(T("nach %d s abgebrochen"), int(commandTimeout.Seconds()))
	case ctx.Err() != nil:
		run.Err = T("abgebrochen")
	case runErr != nil && !parsedJSON:
		run.Err = fmt.Sprintf(T("Exit-Code %d"), run.Exit)
		if run.Exit == -1 {
			run.Err = runErr.Error()
		}
		if line := firstLines(errOut, 1, 160); line != "" {
			run.Err += ": " + line
		}
	}
	run.Err = maskSecrets(run.Err)
	recordRun(p.ID, run)
	p.LastRunError = run.Err
	if run.Err != "" {
		p.Status = "crit"
		return errors.New(run.Err)
	}
	return nil
}

// applyCommandOutput takes the command's output into the panel: its JSON object, or
// KEY=VALUE lines. It reports whether the output was the panel's JSON.
func (p *PanelSpec) applyCommandOutput(raw string) bool {
	if raw == "" {
		return false
	}

	// 1. If the command outputs JSON matching DynamicCommandOutput, merge it directly!
	if strings.HasPrefix(raw, "{") {
		var dyn DynamicCommandOutput
		if err := json.Unmarshal([]byte(raw), &dyn); err == nil {
			if dyn.BadgeText != "" {
				p.BadgeText = dyn.BadgeText
			}
			if dyn.Status != "" {
				p.Status = dyn.Status
			}
			if dyn.Subtitle != "" {
				p.Subtitle = dyn.Subtitle
			}
			if len(dyn.Metrics) > 0 {
				p.Metrics = dyn.Metrics
			}
			if len(dyn.Rows) > 0 {
				p.Rows = dyn.Rows
			}
			return true
		}
	}

	// 2. Otherwise parse KEY=VALUE lines or plain lines into rows/badge
	lines := strings.Split(raw, "\n")
	var parsedRows []PanelRow
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "BADGE=") {
			p.BadgeText = strings.TrimPrefix(line, "BADGE=")
			continue
		}
		if strings.HasPrefix(line, "STATUS=") {
			p.Status = strings.ToLower(strings.TrimPrefix(line, "STATUS="))
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && len(k) < 40 {
			parsedRows = append(parsedRows, PanelRow{
				Left:   strings.TrimSpace(k),
				Right:  strings.TrimSpace(v),
				Status: "info",
			})
		}
	}
	if len(parsedRows) > 0 && len(p.Rows) == 0 {
		p.Rows = parsedRows
	}
	return false
}

// Slugify converts a title into a clean filename-safe ID.
func Slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// isKnownBuiltinKind reports whether kind is one of OmaCove's own modules.
func isKnownBuiltinKind(kind string) bool {
	switch kind {
	case BuiltinJiraQuickAccess, BuiltinAtlassianStatus, BuiltinJiraActivity, BuiltinJiraWeek, BuiltinAgentUsage:
		return true
	}
	return false
}

// BuiltinSystemPanels returns the pre-delivered, full-featured system modules
// (Jira Quick-Access JQL/Board/Ticket Viewer & Atlassian Cloud Live-Status Monitor)
// that replace the standalone jira-quick-access app. Because their feature scope is richer,
// they are marked IsBuiltin=true (switched on/off via Overview switches, not AI-rewritten).
func BuiltinSystemPanels() []*PanelSpec {
	now := time.Now().Format("15:04:05")
	return []*PanelSpec{
		{
			ID:             "00-jira-quick-access",
			Title:          "Jira Quick-Access",
			Subtitle:       T("JQL-Counter über alle Instanzen • Kanban-Board • Ticket-Viewer"),
			Kind:           "app",
			GridSize:       "6x2",
			Icon:           "🎫",
			BadgeText:      "Jira …",
			Status:         "ok",
			Type:           PanelTypeNative,
			IsBuiltin:      true,
			BuiltinKind:    BuiltinJiraQuickAccess,
			Enabled:        true,
			PinnedFloating: false,
			RefreshSeconds: 60,
			Width:          520,
			Height:         500,
			LastUpdated:    now,
		},
		{
			ID:             "00-atlassian-status",
			Title:          "Atlassian Status",
			Subtitle:       T("Live-Status von 8 Cloud-Diensten (Jira, Confluence, Bitbucket, Rovo …)"),
			Kind:           "panel",
			GridSize:       "6x2",
			Icon:           "🌐",
			BadgeText:      "Atlassian OK (8/8)",
			Status:         "ok",
			Type:           PanelTypeNative,
			IsBuiltin:      true,
			BuiltinKind:    BuiltinAtlassianStatus,
			Enabled:        true,
			PinnedFloating: false,
			RefreshSeconds: 180,
			Width:          440,
			Height:         420,
			Metrics: []PanelMetric{
				{Label: "Atlassian Cloud", Value: "8 / 8 OK", Unit: "operational", Status: "ok", Progress: 100},
				{Label: T("Aktive Störungen"), Value: "0", Unit: "live", Status: "ok", Progress: 100},
			},
			Rows: []PanelRow{
				{Left: "Jira Software", Right: "All Systems Operational", Badge: "OK", Status: "ok", URL: "https://jira-software.status.atlassian.com"},
				{Left: "Jira Service Management", Right: "All Systems Operational", Badge: "OK", Status: "ok", URL: "https://jira-service-management.status.atlassian.com"},
				{Left: "Confluence", Right: "All Systems Operational", Badge: "OK", Status: "ok", URL: "https://confluence.status.atlassian.com"},
				{Left: "Bitbucket", Right: "All Systems Operational", Badge: "OK", Status: "ok", URL: "https://status.bitbucket.org"},
				{Left: "Atlassian Migrations", Right: "All Systems Operational", Badge: "OK", Status: "ok", URL: "https://migrations.status.atlassian.com"},
				{Left: "Atlassian Analytics", Right: "All Systems Operational", Badge: "OK", Status: "ok", URL: "https://analytics.status.atlassian.com"},
				{Left: "Rovo & Rovo Dev", Right: "All Systems Operational", Badge: "OK", Status: "ok", URL: "https://rovo.status.atlassian.com"},
			},
			Actions: []PanelAction{
				{Label: "Atlassian Statuspage ↗", URL: "https://status.atlassian.com", Style: "primary"},
			},
			LastUpdated: now,
		},
		// Added in 1.7: off at first, they need Jira instances of Jira Quick-Access.
		{
			ID:             "00-jira-activity",
			Title:          T("Jira Aktivität"),
			Subtitle:       T("Activity Stream aller Jira-Instanzen, wie das Gadget in Data Center"),
			Kind:           "app",
			GridSize:       "3x3",
			Icon:           "📰",
			BadgeText:      T("Aktivität …"),
			Status:         "info",
			Type:           PanelTypeNative,
			IsBuiltin:      true,
			BuiltinKind:    BuiltinJiraActivity,
			RefreshSeconds: 300,
			Width:          560,
			Height:         620,
			LastUpdated:    now,
		},
		{
			ID:             "00-jira-week",
			Title:          T("Jira Woche"),
			Subtitle:       T("Kanban der Woche über alle Jira-Instanzen – eine Spalte je Tag, Woche für Woche blättern"),
			Kind:           "app",
			GridSize:       "6x2",
			Icon:           "📅",
			BadgeText:      T("Woche …"),
			Status:         "info",
			Type:           PanelTypeNative,
			IsBuiltin:      true,
			BuiltinKind:    BuiltinJiraWeek,
			RefreshSeconds: 300,
			Width:          1040,
			Height:         560,
			LastUpdated:    now,
		},
		// Added in 1.13: on the dashboard where Claude Code is set up, not in the menu bar.
		{
			ID:             "00-agent-usage",
			Title:          T("Agenten-Limits"),
			Subtitle:       T("Wie viel von Session und Woche deines Claude-Code-Abos verbraucht ist"),
			Kind:           "widget",
			GridSize:       "3x2",
			Icon:           "🤖",
			BadgeText:      "Claude …",
			Status:         "info",
			Type:           PanelTypeNative,
			IsBuiltin:      true,
			BuiltinKind:    BuiltinAgentUsage,
			RefreshSeconds: 300,
			Width:          420,
			Height:         agentUsageHeight(),
			DashboardOff:   !claudeCodeSetUp(),
			LastUpdated:    now,
		},
	}
}

// claudeCodeSetUp reports whether Claude Code has been used here (it keeps ~/.claude).
func claudeCodeSetUp() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(home, ".claude"))
	return err == nil
}
