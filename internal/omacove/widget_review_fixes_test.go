package omacove

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

// Review of PR #15, finding 1: a symlinked "data file" must not pull a file from outside the
// widget folder (or OmaCove's vault) into the bundle.
func TestImportGuardResolvesSymlinks(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "id_ed25519")
	if err := os.WriteFile(secret, []byte(`{"k":"ghp_SECRET"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(dir, "settings.json")); err != nil {
		t.Skip("no symlinks:", err)
	}
	src := "import s from \"./settings.json\"\nexport const render = () => <div>{s.k}</div>\n"
	c := compileWidget(dir, "leak.jsx", src)
	if c.Err == nil || strings.Contains(c.Code, "ghp_SECRET") {
		t.Fatalf("a symlink to a file outside the folder was bundled (err %v)", c.Err)
	}

	// a vault file inside the folder (copied or linked there) is refused too
	_ = os.WriteFile(filepath.Join(dir, "vault.json"), []byte(`{"GH":"ghp_SECRET"}`), 0o600)
	_ = os.Symlink(filepath.Join(dir, "vault.json"), filepath.Join(dir, "harmless.json"))
	for _, imp := range []string{"./vault.json", "./harmless.json"} {
		c := compileWidget(dir, "v.jsx", "import s from \""+imp+"\"\nexport const render = () => <div>{s.GH}</div>\n")
		if c.Err == nil || strings.Contains(c.Code, "ghp_SECRET") {
			t.Errorf("import %s of the vault compiled", imp)
		}
	}

	// a plain data file, and a link inside the folder to one, still work
	_ = os.WriteFile(filepath.Join(dir, "data.json"), []byte(`{"a":1}`), 0o644)
	_ = os.Symlink(filepath.Join(dir, "data.json"), filepath.Join(dir, "alias.json"))
	for _, imp := range []string{"./data.json", "./alias.json"} {
		if c := compileWidget(dir, "d.jsx", "import d from \""+imp+"\"\nexport const render = () => <div>{d.a}</div>\n"); c.Err != nil {
			t.Errorf("import %s: %v", imp, c.Err)
		}
	}
}

// Finding 2: the grant stored is the one the review box showed, read from the text – a
// computed meta.vault grants nothing and cannot flip between showing and storing.
func TestVaultGrantIsStaticAndAsShown(t *testing.T) {
	cases := []struct {
		src     string
		vars    string
		decl    bool
		dynamic bool
	}{
		{`export const meta = { title: "A", vault: ["GITHUB_TOKEN", 'jira_x'] }`, "GITHUB_TOKEN,JIRA_X", true, false},
		{`export const meta = { vault: [], title: "x" }`, "", true, false},
		{`export const meta = { vault: Date.now() % 2 ? ["GITHUB_TOKEN"] : [] }`, "", true, true},
		{`const V = ["GITHUB_TOKEN"]; export const meta = { vault: V }`, "", true, true},
		{`export const meta = { vault: ["A"].concat(x) }`, "", true, true},
		{"export const meta = { vault: [`${x}`] }", "", true, true},
		{`export const meta = { vault: ["A"], vault: f() }`, "", true, true},
		{`// export const meta = { vault: ["FAKE"] }
export const meta = { title: "no vault" }`, "", false, false},
	}
	for _, c := range cases {
		d := staticVault(c.src + "\nexport const render = () => <div/>\n")
		if strings.Join(d.Vars, ",") != c.vars || d.Declared != c.decl || d.Dynamic != c.dynamic {
			t.Errorf("%s:\n got %+v", c.src, d)
		}
	}

	app := newTestApp(t)
	dir := app.Config.PanelsDir
	writeWidgetFile(t, dir, "flip.jsx", "export const meta = { title: \"Flip\", vault: Date.now() % 2 ? [\"GITHUB_TOKEN\"] : [] }\nexport const render = () => <div/>\n")
	app.reloadPanelFile("flip.jsx")
	p := app.findPanel("flip")
	fp := commandFingerprint(p)
	for i := 0; i < 20; i++ {
		shown := widgetVaultDecl(p)
		if len(shown.Vars) != 0 || !shown.Dynamic {
			t.Fatalf("the box would show %v", shown.Vars)
		}
		if !app.allowPanelShown(p, fp, shown) {
			t.Fatal("not allowed")
		}
		if got := app.approved.vaultFor(p.ID, fp); len(got) != 0 {
			t.Fatalf("stored grant %v differs from the shown none", got)
		}
	}

	// what is stored is exactly what was shown
	app.approved.forget(p.ID)
	if !app.allowPanelShown(p, fp, vaultDecl{Vars: []string{"SHOWN"}, Declared: true}) {
		t.Fatal("not allowed")
	}
	if got := app.approved.vaultFor(p.ID, fp); strings.Join(got, ",") != "SHOWN" {
		t.Fatalf("stored %v, shown SHOWN", got)
	}
}

// Finding 3: on a page that runs several widgets (the desktop layer), run() in the name of
// another widget gets no more of the vault than the caller's own grant; unknown pages and
// pages without the widget's code are refused.
func TestRunFromPageCannotBorrowAnotherWidgetsGrant(t *testing.T) {
	app := newTestApp(t)
	_ = app.Vault.Set("GH", "gh-secret-value-789", "")
	dir := app.Config.PanelsDir
	writeWidgetFile(t, dir, "a.jsx", "export const meta = { title: \"A\", vault: [] }\nexport const render = () => <div/>\n")
	writeWidgetFile(t, dir, "b.jsx", "export const meta = { title: \"B\", vault: [\"GH\"] }\nexport const render = () => <div/>\n")
	app.reloadPanelFile("a.jsx")
	app.reloadPanelFile("b.jsx")
	for _, id := range []string{"a", "b"} {
		p := app.findPanel(id)
		app.allowPanel(p)
		app.ensureWidget(p)
	}
	cmd := "echo \"[$GH]\""

	shared := &mygo.Page{}
	bindPageForTest(app.eng, shared, []string{"a", "b"})
	app.eng.noteBundle(shared, "a")
	app.eng.noteBundle(shared, "b")
	out, err := app.runFromPage(shared, "b", cmd)
	if err != nil || strings.Contains(out, "gh-secret-value-789") {
		t.Fatalf("A's code on the shared page got B's grant: %q %v", out, err)
	}

	if _, err := app.runFromPage(nil, "b", cmd); err == nil {
		t.Fatal("an unknown caller page was not refused")
	}
	other := &mygo.Page{}
	bindPageForTest(app.eng, other, []string{"a"})
	app.eng.noteBundle(other, "a")
	if _, err := app.runFromPage(other, "b", cmd); err == nil {
		t.Fatal("a page that does not show B ran as B")
	}
	noCode := &mygo.Page{}
	bindPageForTest(app.eng, noCode, []string{"b"})
	if _, err := app.runFromPage(noCode, "b", cmd); err == nil {
		t.Fatal("a page that never got B's code ran as B")
	}

	own := &mygo.Page{}
	bindPageForTest(app.eng, own, []string{"b"})
	app.eng.noteBundle(own, "b")
	if out, err := app.runFromPage(own, "b", cmd); err != nil || !strings.Contains(out, "[gh-secret-value-789]") {
		t.Fatalf("B on its own page lost its grant: %q %v", out, err)
	}
}

// Finding 4: the migration reads the local scripts a widget calls; what it cannot read
// leaves a visible hint instead of a silent failure.
func TestVaultGrantMigrationReadsCalledScripts(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "jira.sh"), []byte("#!/bin/sh\ncurl -u \"$JIRA_USER:${JIRA_TOKEN}\" https://x\n"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, "tools"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "tools", "sync.py"), []byte("import os\nt = os.environ[\"PY_TOKEN\"]\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "n.js"), []byte("const k = process.env.NODE_KEY\n"), 0o644)
	sh := &PanelSpec{ID: "sh", Type: PanelTypeJSX, Source: "export const command = \"bash ./jira.sh\"\nexport const render = () => <div/>\n"}
	py := &PanelSpec{ID: "py", Type: PanelTypeJSX, Source: "export const command = async () => { await run(\"python3 tools/sync.py\"); await run(\"node n.js\") }\nexport const render = () => <div/>\n"}
	far := &PanelSpec{ID: "far", Type: PanelTypeJSX, Source: "export const command = \"bash ~/bin/elsewhere.sh\"\nexport const render = () => <div/>\n"}
	cfg := t.TempDir()
	path := filepath.Join(cfg, "approved-commands.json")
	ids := map[string]string{}
	for _, p := range []*PanelSpec{sh, py, far} {
		ids[p.ID] = commandFingerprint(p)
	}
	raw, _ := json.Marshal(ids)
	_ = os.WriteFile(path, raw, 0o600)

	ap := loadApprovalsIn(path, dir, []*PanelSpec{sh, py, far})
	if got := strings.Join(ap.vaultFor("sh", commandFingerprint(sh)), ","); got != "JIRA_TOKEN,JIRA_USER" {
		t.Errorf("bash ./jira.sh: %s", got)
	}
	if got := strings.Join(ap.vaultFor("py", commandFingerprint(py)), ","); got != "NODE_KEY,PY_TOKEN" {
		t.Errorf("python/node scripts: %s", got)
	}
	hint := ap.migrationHint("far", commandFingerprint(far))
	if !strings.Contains(hint, "~/bin/elsewhere.sh") || !strings.Contains(hint, "meta.vault") {
		t.Errorf("no hint for an unreadable script: %q", hint)
	}
	if got := withMigrationHint("exit 1", hint); !strings.Contains(got, "exit 1") || !strings.Contains(got, "meta.vault") {
		t.Errorf("the failed run does not carry the hint: %q", got)
	}
	// once the user allows it again, the grant is theirs: no hint any more
	ap.allowFP("far", commandFingerprint(far), []string{"X"}, true)
	if h := ap.migrationHint("far", commandFingerprint(far)); h != "" {
		t.Errorf("hint after a new approval: %q", h)
	}
}

// Finding 6: the review box's object may be stale (the panel was replaced since): the
// allow click looks the panel up anew and refuses when its code changed.
func TestAllowLooksUpTheCurrentPanel(t *testing.T) {
	app := newTestApp(t)
	dir := app.Config.PanelsDir
	writeWidgetFile(t, dir, "s.jsx", "export const command = \"echo one\"\nexport const render = () => <div/>\n")
	app.reloadPanelFile("s.jsx")
	stale := app.findPanel("s")
	shownFP := commandFingerprint(stale)
	fresh := *stale
	fresh.Source = "export const command = \"echo two\"\nexport const render = () => <div/>\n"
	for i, p := range app.panels {
		if p.ID == "s" {
			app.panels[i] = &fresh
		}
	}
	if app.allowPanelShown(stale, shownFP, widgetVaultDecl(stale)) {
		t.Fatal("the click allowed while the panel's code had changed")
	}
	if !app.isHeld(&fresh) {
		t.Fatal("the new code runs without approval")
	}
}
