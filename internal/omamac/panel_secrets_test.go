package omamac

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// secretsTestApp is an app in a temporary home with two vault values; tests never
// touch the user's Keychain.
func secretsTestApp(t *testing.T) (*App, string) {
	t.Helper()
	useMemSecrets(t)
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
	app.Vault = &Vault{
		FilePath: filepath.Join(tmp, "vault.json"),
		Entries:  []CredentialMeta{{Name: "OMA_USED_TOKEN"}, {Name: "OMA_OTHER_TOKEN"}},
		values:   map[string]string{"OMA_USED_TOKEN": "used-value", "OMA_OTHER_TOKEN": "other-value"},
	}
	app.AI.Vault = app.Vault
	return app, tmp
}

// A panel's script gets only the vault variables its commands name, not the whole vault.
func TestPanelCommandGetsOnlyItsVariables(t *testing.T) {
	app, _ := secretsTestApp(t)
	// printenv reads OMA_OTHER_TOKEN without naming it as $VAR: it must not be there.
	p := &PanelSpec{ID: "env-test", Title: "Env",
		Command: `printf '{"badge_text":"%s|%s"}' "$OMA_USED_TOKEN" "$(printenv OMA_OTHER_TOKEN)"`}
	p.Normalize()
	app.approved.allow(p)
	app.refreshPanelData(context.Background(), p)
	if p.BadgeText != "used-value|" {
		t.Fatalf("badge = %q (out %q); want only the named variable: %q", p.BadgeText, p.LastCommandOut, "used-value|")
	}
	if got := strings.Join(app.panelEnvFor(p), ","); got != "OMA_USED_TOKEN=used-value" {
		t.Fatalf("panelEnvFor = %q", got)
	}
	// $NAMES in the HTML are not the commands': the user did not allow them with the command.
	p.HTML = "<p>$OMA_OTHER_TOKEN</p>"
	if got := strings.Join(app.panelEnvFor(p), ","); got != "OMA_USED_TOKEN=used-value" {
		t.Fatalf("panelEnvFor with HTML = %q", got)
	}
}

// fakeGemini answers each AI call with the next reply.
func fakeGemini(t *testing.T, app *App, replies ...string) {
	t.Helper()
	idx := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rep := replies[min(idx, len(replies)-1)]
		idx++
		body, _ := json.Marshal(map[string]any{"candidates": []any{map[string]any{
			"content": map[string]any{"parts": []any{map[string]any{"text": rep}}}}}})
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	app.AI.HTTPClient = &http.Client{Transport: rewriteTransport{target}}
}

// A command the AI writes – new or changed – runs neither while the AI works nor in the
// check, and waits for the user's OK; only then it runs, with the variables it names.
func TestAICommandWaitsForApproval(t *testing.T) {
	app, tmp := secretsTestApp(t)
	created := filepath.Join(tmp, "created-ran")
	changed := filepath.Join(tmp, "changed-ran")
	cmd := func(marker string) string {
		return `printenv > '` + marker + `'; printf '{"badge_text":"%s"}' "$OMA_USED_TOKEN"`
	}
	createReply, _ := json.Marshal([]map[string]any{{"title": "Disk", "command": cmd(created)}})
	refineReply, _ := json.Marshal(map[string]any{"title": "Disk", "command": cmd(changed)})
	fakeGemini(t, app, string(createReply), string(refineReply))
	ctx := context.Background()

	panels, _, err := app.AI.GeneratePanels(ctx, "Disk", "native", 1)
	if err != nil || len(panels) != 1 {
		t.Fatalf("create: %d panels, %v", len(panels), err)
	}
	p := panels[0]
	if err := app.checkAIPanel(ctx, p); err != nil {
		t.Fatalf("check: %v", err)
	}
	if _, err := os.Stat(created); err == nil {
		t.Fatal("the AI's new command ran before the user allowed it")
	}
	if !app.isHeld(p) {
		t.Fatal("the AI's new command must wait for the user's OK")
	}

	app.approved.allow(p) // the user's "Allow"
	if err := app.checkAIPanel(ctx, p); err != nil {
		t.Fatalf("check after OK: %v", err)
	}
	env, err := os.ReadFile(created)
	if err != nil {
		t.Fatal("the allowed command did not run")
	}
	if !strings.Contains(string(env), "OMA_USED_TOKEN=used-value") || strings.Contains(string(env), "other-value") {
		t.Fatalf("allowed command's environment: want only OMA_USED_TOKEN of the vault, got:\n%s", env)
	}
	if p.BadgeText != "used-value" {
		t.Fatalf("badge = %q", p.BadgeText)
	}

	updated, _, err := app.AI.RefinePanel(ctx, p, "change it")
	if err != nil {
		t.Fatalf("refine: %v", err)
	}
	if err := app.checkAIPanel(ctx, updated); err != nil {
		t.Fatalf("check refined: %v", err)
	}
	if _, err := os.Stat(changed); err == nil {
		t.Fatal("the AI's changed command ran before the user allowed it")
	}
	if !app.isHeld(updated) {
		t.Fatal("the AI's changed command must wait for the user's OK")
	}
}
