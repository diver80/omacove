package omacove

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestQuotaErrorDetectionAndClaudeFallback(t *testing.T) {
	if !IsQuotaError(errors.New("429 RESOURCE_EXHAUSTED: Your AI credits balance is too low")) {
		t.Fatal("expected quota error to be detected")
	}
	if IsQuotaError(errors.New("connection refused")) {
		t.Fatal("ordinary network error flagged as quota error")
	}
	if !strings.Contains(friendlyAIError(errors.New("RESOURCE_EXHAUSTED")), "429") {
		t.Fatalf("unexpected friendly message: %s", friendlyAIError(errors.New("RESOURCE_EXHAUSTED")))
	}

	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	fakeClaude := filepath.Join(tmp, "claude")
	if err := os.WriteFile(fakeClaude, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(tmp, "config.json")
	cfg := DefaultConfig()
	cfg.PanelsDir = filepath.Join(tmp, "panels")
	cfg.ActiveProvider = ProviderGemini
	cfg.GeminiAuthMode = GeminiAuthAntigravity
	cfg.ClaudeCLIPath = fakeClaude
	cfg.OnboardingDismissed = true
	_ = SaveConfig(cfgPath, cfg)

	if !CanFallbackToClaudeCLI(cfg) {
		t.Fatal("expected CanFallbackToClaudeCLI to be true")
	}

	app, err := NewApp(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	retried := false
	app.lastAIRetry = func() { retried = true }
	app.showAIRun.Set(true)
	app.switchToClaudeCLIAndRetry()

	if !retried {
		t.Fatal("expected lastAIRetry to be invoked")
	}
	if app.Config.ActiveProvider != ProviderClaude || app.Config.ClaudeAuthMode != ClaudeAuthCLI {
		t.Fatalf("config not switched: provider=%s auth=%s", app.Config.ActiveProvider, app.Config.ClaudeAuthMode)
	}
	if CanFallbackToClaudeCLI(app.Config) {
		t.Fatal("CanFallbackToClaudeCLI should be false when already using Claude CLI")
	}
}

// A widget that fails its check goes back to the AI once with the error.
func TestWidgetRepairRound(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		reply := "```jsx\nexport const meta = { title: \"Broken\" }\nexport const render = () => <div>{\n```"
		if calls%2 == 0 {
			reply = "```jsx\nexport const meta = { title: \"Repaired\" }\nexport const render = () => <div>ok</div>\n```"
		}
		body, _ := json.Marshal(map[string]any{"candidates": []any{map[string]any{
			"content": map[string]any{"parts": []any{map[string]any{"text": reply}}}}}})
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	target, _ := url.Parse(srv.URL)

	cfg := offlineGeminiConfig(t)
	cfg.GeminiAPIKey = "test-key"
	ai := NewAIEngine(cfg)
	ai.HTTPClient = &http.Client{Transport: rewriteTransport{target}}

	w, _, _, err := ai.GenerateWidget(context.Background(), "Test repair")
	if err != nil || w == nil || w.Title != "Repaired" || calls != 2 {
		t.Fatalf("repair failed: %v %v (calls=%d)", w, err, calls)
	}
	calls = 0
	refined, _, _, err := ai.RefineWidget(context.Background(), w, "change title")
	if err != nil || refined == nil || refined.Title != "Repaired" || calls != 2 {
		t.Fatalf("RefineWidget repair failed: refined=%v err=%v calls=%d", refined, err, calls)
	}
}

func TestPromptHistorySnapshotAndRestore(t *testing.T) {
	v1src := "export const meta = { title: \"Disk v1\" }\nexport const render = () => <div>v1</div>"
	v2src := "export const meta = { title: \"Disk v2\" }\nexport const render = () => <div>v2</div>"
	replies := []string{"```jsx\n" + v1src + "\n```", "```jsx\n" + v2src + "\n```"}
	idx := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rep := replies[min(idx, len(replies)-1)]
		idx++
		body, _ := json.Marshal(map[string]any{"candidates": []any{map[string]any{
			"content": map[string]any{"parts": []any{map[string]any{"text": rep}}}}}})
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	target, _ := url.Parse(srv.URL)

	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	cfgPath := filepath.Join(tmp, "config.json")
	cfg := DefaultConfig()
	cfg.PanelsDir = filepath.Join(tmp, "panels")
	cfg.ActiveProvider = ProviderGemini
	cfg.GeminiAuthMode = GeminiAuthAPIKey
	cfg.GeminiAPIKey = "test-key"
	cfg.OnboardingDismissed = true
	_ = SaveConfig(cfgPath, cfg)

	app, err := NewApp(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	app.AI.HTTPClient = &http.Client{Transport: rewriteTransport{target}}

	v1, _, _, err := app.AI.GenerateWidget(context.Background(), "Disk")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if len(v1.PromptHistory) != 1 || v1.PromptHistory[0].Snapshot == nil {
		t.Fatalf("expected step 1 snapshot, got %+v", v1.PromptHistory)
	}

	v2, _, _, err := app.AI.RefineWidget(context.Background(), v1, "v2")
	if err != nil || v2.Title != "Disk v2" || len(v2.PromptHistory) != 2 {
		t.Fatalf("refine failed: v2=%+v err=%v", v2, err)
	}
	app.panels = append(app.panels, v2)
	app.approved.allow(v2)
	_ = SavePanel(cfg.PanelsDir, v2)

	app.restorePromptSnapshot(v2, v2.PromptHistory[0])
	if strings.TrimSpace(v2.Source) != v1src {
		t.Fatalf("restore failed: source %q", v2.Source)
	}
	if raw, _ := os.ReadFile(filepath.Join(cfg.PanelsDir, v2.ID+WidgetExt)); strings.TrimSpace(string(raw)) != v1src {
		t.Fatalf("restore not written to the file: %q", raw)
	}
}

func TestPanelFilter(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	cfgPath := filepath.Join(tmp, "config.json")
	cfg := DefaultConfig()
	cfg.PanelsDir = filepath.Join(tmp, "panels")
	cfg.OnboardingDismissed = true
	_ = SaveConfig(cfgPath, cfg)

	app, err := NewApp(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	app.activeTab.Set(TabOverview)
	app.panelFilter.Set("weath")
	if got := app.filteredPanels(); len(got) != 1 || got[0].ID != "weather" {
		t.Fatalf("filteredPanels = %d panels, want weather", len(got))
	}
}

func TestLaunchAtLoginPlist(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	oldGOOS := goos
	goos = "darwin"
	defer func() { goos = oldGOOS }()

	plistPath := launchAgentPath()
	if err := writeLaunchAgentPlist(plistPath, "/Applications/OmaCove.app/Contents/MacOS/OmaCove"); err != nil {
		t.Fatal(err)
	}
	if !IsLaunchAtLoginEnabled() {
		t.Fatal("expected IsLaunchAtLoginEnabled to be true")
	}
	raw, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, "/usr/bin/open") || !strings.Contains(s, "/Applications/OmaCove.app") || !strings.Contains(s, "de.diver80.omacove") {
		t.Fatalf("unexpected plist contents:\n%s", s)
	}
	if err := SetLaunchAtLogin(false); err != nil {
		t.Fatal(err)
	}
	if IsLaunchAtLoginEnabled() {
		t.Fatal("expected IsLaunchAtLoginEnabled to be false after removal")
	}
}

func TestDiscoverMacAppsIncludesUserAppsAndExtra(t *testing.T) {
	tmp := t.TempDir()
	sysApps := filepath.Join(tmp, "sys")
	userApps := filepath.Join(tmp, "user")
	finder := filepath.Join(tmp, "CoreServices", "Finder.app")
	for _, d := range []string{
		filepath.Join(sysApps, "Safari.app"),
		filepath.Join(userApps, "CustomTool.app"),
		filepath.Join(userApps, "Safari.app"), // duplicate should be skipped
		finder,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	apps := discoverMacAppsFrom([]string{sysApps, userApps}, finder)
	if len(apps) != 3 {
		t.Fatalf("expected 3 unique apps, got %d (%+v)", len(apps), apps)
	}
	if apps[0].Title != "CustomTool" || apps[1].Title != "Finder" || apps[2].Title != "Safari" {
		t.Fatalf("unexpected order/names: %+v", apps)
	}
}

func TestRenderLongPopoverAndStatusNotification(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	cfgPath := filepath.Join(tmp, "config.json")
	cfg := DefaultConfig()
	cfg.PanelsDir = filepath.Join(tmp, "panels")
	_ = SaveConfig(cfgPath, cfg)

	app, err := NewApp(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	p := &PanelSpec{
		ID:                   "long-test",
		Title:                "Long Panel",
		Icon:                 "📦",
		Status:               "ok",
		BadgeText:            "15 items",
		NotifyOnStatusChange: true,
		Metrics: []PanelMetric{
			{Label: "Usage", Value: "65%", Progress: 65, Status: "warn"},
		},
		Actions: []PanelAction{{Label: "Open", URL: "https://example.com", Style: "primary"}},
	}
	for i := 0; i < 15; i++ {
		p.Rows = append(p.Rows, PanelRow{Left: "Row", Right: "Val", Badge: "OK", Status: "ok"})
	}
	img := ui.Render(func() {
		app.renderNativePanelPopover(p, nil, nil)
	}, 380, 270, 1.0)
	if img == nil || img.Bounds().Dx() != 380 {
		t.Fatal("failed to render scrollable popover")
	}

	// Ensure status transition notification helper runs cleanly without panic
	p.Status = "crit"
	app.maybeNotifyStatusChange(p, "ok")
}

func TestSettingsResponsiveWidthLayout(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	app, err := NewApp(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	app.activeTab.Set(TabSettings)
	app.Jira.Instances = append(app.Jira.Instances, JiraInstanceConfig{
		ID:       "inst-1",
		Name:     "Demo",
		BaseURL:  "https://demo.atlassian.net",
		JQLQuery: defaultJiraJQL,
		Enabled:  true,
	})
	_ = app.Vault.Set("MYDEALZ_KEYWORD", "3D Printer", "Filter keyword for mydealz")

	for _, sz := range [][2]int{{1320, 880}, {2200, 1000}} {
		img := ui.Render(app.RenderStudioView, sz[0], sz[1], 1.0)
		if img == nil || img.Bounds().Dx() != sz[0] || img.Bounds().Dy() != sz[1] {
			t.Fatalf("unexpected image bounds for %dx%d: %v", sz[0], sz[1], img.Bounds())
		}
	}
}
