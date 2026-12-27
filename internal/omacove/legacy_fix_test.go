package omacove

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

// A ~/.config/omamac that links to the user's dotfiles is the 1.x data, not a leftover of
// 2.0: its folder is copied over, and neither the link nor the folder is touched
// (review PR #16, finding 1).
func TestMigrateConfigDirKeepsDotfilesLink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	target := filepath.Join(home, "dotfiles", legacyName)
	writeTree(t, target, map[string]string{
		"panels/a.jsx":        "a",
		"jira_instances.json": "[]",
	})
	cfg := DefaultConfig()
	cfg.PanelsDir = filepath.Join(home, ".config", legacyName, "panels")
	if err := SaveConfig(filepath.Join(target, "config.json"), cfg); err != nil {
		t.Fatal(err)
	}
	oldDir := filepath.Join(home, ".config", legacyName)
	newDir := filepath.Join(home, ".config", "omacove")
	_ = os.MkdirAll(filepath.Dir(oldDir), 0o755)
	if err := os.Symlink(target, oldDir); err != nil {
		t.Fatal(err)
	}

	notes := migrateConfigDir(home)
	if len(notes) != 1 || !strings.Contains(notes[0], target) {
		t.Fatalf("notes: %q", notes)
	}
	if fi, err := os.Lstat(oldDir); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the user's link went: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(target, "panels", "a.jsx")); string(got) != "a" {
		t.Fatal("the user's folder changed")
	}
	if got, _ := os.ReadFile(filepath.Join(newDir, "panels", "a.jsx")); string(got) != "a" {
		t.Fatal("not copied into the new folder")
	}
	got, err := LoadConfig(filepath.Join(newDir, "config.json"))
	if err != nil || got.PanelsDir != filepath.Join(newDir, "panels") {
		t.Fatalf("PanelsDir %q, %v", got.PanelsDir, err)
	}
	if legacyDataPresent() {
		t.Fatal("the CLI would still ask for a start")
	}
	if notes := migrateConfigDir(home); notes != nil { // once
		t.Fatalf("second start: %q", notes)
	}
}

// A 1.x secret that differs from OmaCove's own value is kept beside it, and the notice
// names the key, never the value (finding 2).
func TestMigrateSecretsKeepsDifferent1xValue(t *testing.T) {
	oldItem := &memSecrets{items: map[string][]byte{secretsKey: []byte(`{"jira:i1":"old-token-123"}`)}}
	oldVault := &memSecrets{items: map[string][]byte{"A": []byte("old-vault-456")}}
	current := &memSecrets{items: map[string][]byte{secretsKey: []byte(`{"jira:i1":"new","vault:A":"new"}`)}}
	notes, err := moveSecrets(oldItem, oldVault, current, []string{"A"})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	_ = json.Unmarshal(current.items[secretsKey], &got)
	if got["jira:i1"] != "new" || got["vault:A"] != "new" ||
		got[legacySecretPrefix+"jira:i1"] != "old-token-123" || got[legacySecretPrefix+"vault:A"] != "old-vault-456" {
		t.Fatalf("merged: %v", got)
	}
	all := strings.Join(notes, "\n")
	if len(notes) != 1 || !strings.Contains(all, legacySecretPrefix+"jira:i1") || !strings.Contains(all, legacySecretPrefix+"vault:A") {
		t.Fatalf("notes: %q", notes)
	}
	if strings.Contains(all, "old-token-123") || strings.Contains(all, "old-vault-456") {
		t.Fatal("the notice shows a secret")
	}
	// Again: nothing new, no second copy.
	if notes, err := moveSecrets(oldItem, oldVault, current, []string{"A"}); err != nil || notes != nil {
		t.Fatalf("second run: %q %v", notes, err)
	}
	_ = json.Unmarshal(current.items[secretsKey], &got)
	if len(got) != 4 {
		t.Fatalf("second run changed the item: %v", got)
	}
}

// lostSecrets accepts every write and keeps none of them.
type lostSecrets struct{ memSecrets }

func (l *lostSecrets) Set(string, []byte, ...mygo.SecretOptions) error { return nil }

// The old entries are deleted only when OmaCove's item reads back with every value.
func TestMigrateSecretsVerifiesWrite(t *testing.T) {
	oldItem := &memSecrets{items: map[string][]byte{secretsKey: []byte(`{"jira:i1":"tok"}`)}}
	oldVault := &memSecrets{items: map[string][]byte{"A": []byte("v")}}
	current := &lostSecrets{memSecrets{items: map[string][]byte{}}}
	if _, err := moveSecrets(oldItem, oldVault, current, []string{"A"}); err == nil {
		t.Fatal("no error for a write that did not stick")
	}
	if _, ok := oldItem.items[secretsKey]; !ok {
		t.Fatal("old item deleted although the new one lacks it")
	}
	if _, ok := oldVault.items["A"]; !ok {
		t.Fatal("old vault value deleted although the new item lacks it")
	}
}

// fakeDefaults records the calls of /usr/bin/defaults; import fails when failImport.
func fakeDefaults(t *testing.T, failImport bool) *[]string {
	var calls []string
	old := runDefaults
	runDefaults = func(_ []byte, args ...string) ([]byte, error) {
		calls = append(calls, args[0])
		if args[0] == "import" && failImport {
			return nil, errors.New("import failed")
		}
		return []byte("<plist/>"), nil
	}
	t.Cleanup(func() { runDefaults = old })
	return &calls
}

// OmaMac's preferences are deleted only after the import into OmaCove's domain worked
// (finding 3).
func TestMigratePreferencesKeepsOnFailedImport(t *testing.T) {
	home := t.TempDir()
	oldPrefs := filepath.Join(home, "Library", "Preferences", legacyIdentifier+".plist")
	writeTree(t, filepath.Dir(oldPrefs), map[string]string{legacyIdentifier + ".plist": "<plist/>"})

	calls := fakeDefaults(t, true)
	if notes := migratePreferences(home); len(notes) != 1 {
		t.Fatalf("notes: %q", notes)
	}
	if _, err := os.Stat(oldPrefs); err != nil {
		t.Fatal("old preferences removed after a failed import")
	}
	for _, c := range *calls {
		if c == "delete" {
			t.Fatal("old domain deleted after a failed import")
		}
	}

	calls = fakeDefaults(t, false)
	if notes := migratePreferences(home); notes != nil {
		t.Fatalf("notes: %q", notes)
	}
	if strings.Join(*calls, " ") != "export import delete" {
		t.Fatalf("calls: %v", *calls)
	}
	if _, err := os.Stat(oldPrefs); !os.IsNotExist(err) {
		t.Fatal("old preferences left after the import")
	}
}

// A login item that cannot be made anew is reported (finding 4).
func TestMigrateLoginItemReportsError(t *testing.T) {
	home := t.TempDir()
	writeTree(t, filepath.Join(home, "Library", "LaunchAgents"), map[string]string{legacyIdentifier + ".plist": "<plist/>"})
	oldBoot, oldEnabled, oldSet := bootoutLegacyAgent, loginItemEnabled, setLoginItem
	t.Cleanup(func() { bootoutLegacyAgent, loginItemEnabled, setLoginItem = oldBoot, oldEnabled, oldSet })
	bootoutLegacyAgent = func() {}
	loginItemEnabled = func() bool { return false }
	setLoginItem = func(bool) error { return errors.New("read-only") }
	if notes := migrateLoginItem(home); len(notes) != 1 || !strings.Contains(notes[0], "read-only") {
		t.Fatalf("notes: %q", notes)
	}
}

// An old module last (or alone) in its array goes as well, and style.css is backed up
// before it is rewritten (findings 5 and 6).
func TestMigrateWaybarDirLastModule(t *testing.T) {
	dir := t.TempDir()
	cfg := `{
  "modules-left": ["custom/` + legacyName + `"],
  "modules-right": ["custom/omacove", "clock", "custom/` + legacyName + `-2"],
  "modules-center": ["clock" , "custom/` + legacyName + `-1" ]
}`
	css := "window { }\n" + legacyWaybarCSSStart + "\n#custom-" + legacyName + " { }\n" + legacyWaybarCSSEnd + "\n"
	writeTree(t, dir, map[string]string{"config.jsonc": cfg, "style.css": css})
	if _, err := migrateWaybarDir(dir, "omacove"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "config.jsonc"))
	if bytes.Contains(got, []byte(legacyName)) {
		t.Fatalf("config:\n%s", got)
	}
	var parsed map[string][]string
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("config no longer JSON: %v\n%s", err, got)
	}
	if len(parsed["modules-left"]) != 0 || strings.Join(parsed["modules-right"], ",") != "custom/omacove,clock" || strings.Join(parsed["modules-center"], ",") != "clock" {
		t.Fatalf("config: %v", parsed)
	}
	backups, _ := filepath.Glob(filepath.Join(dir, "style.css.omacove-backup-*"))
	if len(backups) != 1 {
		t.Fatalf("style.css backups: %v", backups)
	}
	if b, _ := os.ReadFile(backups[0]); string(b) != css {
		t.Fatalf("backup:\n%s", b)
	}
}

// The command line (check, vars, log …) never migrates; it only says to start the app
// once. The app's start migrates (finding 7).
func TestMigrateForStartSkipsCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeTree(t, filepath.Join(home, ".config", legacyName), map[string]string{"config.json": "{}"})
	runs := 0
	old := migrateFromOmaMac
	migrateFromOmaMac = func() []string { runs++; return []string{"done"} }
	t.Cleanup(func() { migrateFromOmaMac = old })

	var stderr bytes.Buffer
	if notes := MigrateForStart(DefaultConfigPath(), false, &stderr); notes != nil || runs != 0 {
		t.Fatalf("the CLI migrated: runs %d, notes %q", runs, notes)
	}
	if lines := strings.Count(stderr.String(), "\n"); lines != 1 || !strings.Contains(stderr.String(), "OmaMac") {
		t.Fatalf("hint: %q", stderr.String())
	}
	stderr.Reset()
	if notes := MigrateForStart(filepath.Join(home, "other.json"), true, &stderr); notes != nil || runs != 0 {
		t.Fatal("migrated for a configuration of its own")
	}
	if notes := MigrateForStart(DefaultConfigPath(), true, &stderr); runs != 1 || len(notes) != 1 || stderr.Len() != 0 {
		t.Fatalf("app start: runs %d, notes %q, stderr %q", runs, notes, stderr.String())
	}
}
