package omacove

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The first start of 2.0 takes ~/.config/omamac over, moves the widget folder's path with
// it and leaves nothing of the old name behind – no link, no old command, no old log.
func TestMigrateConfigDirMoves(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	oldDir := filepath.Join(home, ".config", legacyName)
	writeTree(t, oldDir, map[string]string{
		"panels/a.jsx":                      "a",
		"bin/" + legacyName:                 "#!/bin/sh",
		legacyName + ".log":                 "log",
		"config.json.vault.json":            `{"entries":[]}`,
		"panels/." + legacyName + "/a.json": "{}",
	})
	cfg := DefaultConfig()
	cfg.PanelsDir = filepath.Join(oldDir, "panels")
	if err := SaveConfig(filepath.Join(oldDir, "config.json"), cfg); err != nil {
		t.Fatal(err)
	}

	if notes := migrateConfigDir(home); len(notes) != 0 {
		t.Fatalf("a plain move needs no notice: %q", notes)
	}
	newDir := filepath.Join(home, ".config", "omacove")
	if _, err := os.Lstat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("~/.config/%s is still there: %v", legacyName, err)
	}
	for _, gone := range []string{"bin/" + legacyName, legacyName + ".log"} {
		if _, err := os.Stat(filepath.Join(newDir, gone)); err == nil {
			t.Fatalf("%s survived", gone)
		}
	}
	got, err := LoadConfig(filepath.Join(newDir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(newDir, "panels"); got.PanelsDir != want {
		t.Fatalf("PanelsDir = %q, want %q", got.PanelsDir, want)
	}
	raw, _ := os.ReadFile(filepath.Join(newDir, "config.json"))
	if bytes.Contains(raw, []byte(legacyName)) {
		t.Fatalf("config.json still names the old folder:\n%s", raw)
	}

	// The widget folder's state folder follows on the app's start.
	migrateStateDir(got.PanelsDir)
	if _, err := os.Stat(filepath.Join(got.PanelsDir, stateDirName, "a.json")); err != nil {
		t.Fatalf("state not moved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(got.PanelsDir, "."+legacyName)); !os.IsNotExist(err) {
		t.Fatal("old state folder left")
	}

	if notes := migrateConfigDir(home); notes != nil { // a second start changes nothing
		t.Fatalf("second start: %q", notes)
	}
}

// A ~/.config/omacove from a test run of 2.0 is not a reason to ignore the 1.x data: it is
// merged in, and what both have is kept aside with a notice (review: config.go:126).
func TestMigrateConfigDirMerges(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	oldDir := filepath.Join(home, ".config", legacyName)
	newDir := filepath.Join(home, ".config", "omacove")
	writeTree(t, oldDir, map[string]string{
		"panels/old-only.jsx": "old",
		"panels/both.jsx":     "old version",
		"jira_instances.json": "[]",
	})
	writeTree(t, newDir, map[string]string{
		"panels/both.jsx": "new version",
		"panels/new.jsx":  "new",
	})

	notes := migrateConfigDir(home)
	if len(notes) != 1 || !strings.Contains(notes[0], "from-1.x-") || !strings.Contains(notes[0], oldDir) {
		t.Fatalf("notice: %q", notes)
	}
	if _, err := os.Lstat(oldDir); !os.IsNotExist(err) {
		t.Fatal("the old folder is still there")
	}
	for path, want := range map[string]string{
		"panels/old-only.jsx": "old",
		"panels/both.jsx":     "new version",
		"panels/new.jsx":      "new",
		"jira_instances.json": "[]",
	} {
		if got, _ := os.ReadFile(filepath.Join(newDir, path)); string(got) != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	kept, _ := filepath.Glob(filepath.Join(newDir, "from-1.x-*", "panels", "both.jsx"))
	if len(kept) != 1 {
		t.Fatalf("the 1.x version of both.jsx is not kept: %v", kept)
	}
	if got, _ := os.ReadFile(kept[0]); string(got) != "old version" {
		t.Fatalf("kept %q", got)
	}
}

// The link an earlier 2.0 build left at the old place goes.
func TestMigrateConfigDirRemovesOldLink(t *testing.T) {
	home := t.TempDir()
	newDir := filepath.Join(home, ".config", "omacove")
	_ = os.MkdirAll(newDir, 0o755)
	oldDir := filepath.Join(home, ".config", legacyName)
	if err := os.Symlink(newDir, oldDir); err != nil {
		t.Fatal(err)
	}
	migrateConfigDir(home)
	if _, err := os.Lstat(oldDir); !os.IsNotExist(err) {
		t.Fatal("link left")
	}
	if _, err := os.Stat(newDir); err != nil {
		t.Fatal("the folder went with the link")
	}
}

// Widgets that import from the old module name are rewritten once.
func TestMigrateStateDirRewritesImports(t *testing.T) {
	dir := t.TempDir()
	src := `import { run } from "` + legacyName + `";` + "\nconst x = require('" + legacyName + "');\nexport const command = \"echo " + legacyName + "\";\n"
	writeTree(t, dir, map[string]string{"w.jsx": src})
	migrateStateDir(dir)
	got, _ := os.ReadFile(filepath.Join(dir, "w.jsx"))
	want := `import { run } from "omacove";` + "\nconst x = require('omacove');\nexport const command = \"echo " + legacyName + "\";\n"
	if string(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// The secrets of the old service move into OmaCove's item – what OmaCove has wins – and
// the old items are deleted.
func TestMoveSecrets(t *testing.T) {
	oldItem := &memSecrets{items: map[string][]byte{secretsKey: []byte(`{"vault:A":"old-a","jira:i1":"tok"}`)}}
	oldVault := &memSecrets{items: map[string][]byte{"B": []byte("old-b"), "OTHER": []byte("x")}}
	current := &memSecrets{items: map[string][]byte{secretsKey: []byte(`{"vault:A":"new-a"}`)}}
	if _, err := moveSecrets(oldItem, oldVault, current, []string{"A", "B"}); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	_ = json.Unmarshal(current.items[secretsKey], &got)
	if got["vault:A"] != "new-a" || got["jira:i1"] != "tok" || got["vault:B"] != "old-b" || got[legacySecretPrefix+"vault:A"] != "old-a" || len(got) != 4 {
		t.Fatalf("merged: %v", got)
	}
	if _, ok := oldItem.items[secretsKey]; ok {
		t.Fatal("old item left")
	}
	if _, ok := oldVault.items["B"]; ok {
		t.Fatal("old per-value item left")
	}
	if _, err := moveSecrets(oldItem, oldVault, current, []string{"A", "B"}); err != nil { // again: nothing
		t.Fatal(err)
	}

	// An unreadable item of OmaCove's is never overwritten.
	broken := &memSecrets{items: map[string][]byte{secretsKey: []byte("{")}}
	oldItem = &memSecrets{items: map[string][]byte{secretsKey: []byte(`{"vault:A":"a"}`)}}
	if _, err := moveSecrets(oldItem, &memSecrets{items: map[string][]byte{}}, broken, nil); err == nil || string(broken.items[secretsKey]) != "{" {
		t.Fatal("overwrote an unreadable item")
	}
	if _, ok := oldItem.items[secretsKey]; !ok {
		t.Fatal("deleted the old item without moving it")
	}
}

// OmaMac's Waybar modules become OmaCove's in place: renamed, not added a second time.
func TestMigrateWaybarDir(t *testing.T) {
	dir := t.TempDir()
	oldModules := filepath.Join(dir, legacyName+".jsonc")
	cfg := `{
  "include": ["` + oldModules + `", "/x/other.jsonc"],
  "modules-right": ["custom/` + legacyName + `-1", "custom/` + legacyName + `-2", "custom/` + legacyName + `", "clock"]
}`
	css := "window { }\n" + legacyWaybarCSSStart + "\n#custom-" + legacyName + " {\n  margin: 0 7.5px;\n}\n" + legacyWaybarCSSEnd + "\n.after { }\n"
	writeTree(t, dir, map[string]string{"config.jsonc": cfg, legacyName + ".jsonc": "{}", "style.css": css})

	changed, err := migrateWaybarDir(dir, "/usr/bin/omacove")
	if err != nil || !changed {
		t.Fatalf("changed %v, err %v", changed, err)
	}
	gotCfg, _ := os.ReadFile(filepath.Join(dir, "config.jsonc"))
	gotCSS, _ := os.ReadFile(filepath.Join(dir, "style.css"))
	for name, text := range map[string][]byte{"config": gotCfg, "style.css": gotCSS} {
		if bytes.Contains(text, []byte(legacyName)) {
			t.Fatalf("%s still names the old modules:\n%s", name, text)
		}
	}
	if strings.Count(string(gotCfg), `"custom/omacove"`) != 1 || !strings.Contains(string(gotCfg), filepath.Join(dir, waybarModulesFile)) {
		t.Fatalf("config:\n%s", gotCfg)
	}
	if !strings.Contains(string(gotCSS), waybarCSSStart) || !strings.Contains(string(gotCSS), ".after { }") {
		t.Fatalf("style.css:\n%s", gotCSS)
	}
	if _, err := os.Stat(oldModules); !os.IsNotExist(err) {
		t.Fatal("old modules file left")
	}
	if mods, _ := os.ReadFile(filepath.Join(dir, waybarModulesFile)); !bytes.Contains(mods, []byte("'/usr/bin/omacove' waybar 1")) {
		t.Fatalf("modules file:\n%s", mods)
	}
	// What install then does finds OmaCove there already.
	if again, _ := addToWaybarConfig(string(gotCfg), filepath.Join(dir, waybarModulesFile)); again != string(gotCfg) {
		t.Fatalf("install would add the modules again:\n%s", again)
	}
	if changed, err := migrateWaybarDir(dir, "/usr/bin/omacove"); changed || err != nil {
		t.Fatalf("second run: %v %v", changed, err)
	}
}

// Where OmaCove's modules are there already, OmaMac's are taken out, not renamed into
// doubles.
func TestMigrateWaybarDirBoth(t *testing.T) {
	dir := t.TempDir()
	oldModules := filepath.Join(dir, legacyName+".jsonc")
	newModules := filepath.Join(dir, waybarModulesFile)
	cfg := `{
  "include": ["` + newModules + `", "` + oldModules + `"],
  "modules-right": ["custom/omacove-1", "custom/omacove", "custom/` + legacyName + `-1", "custom/` + legacyName + `", "clock"]
}`
	writeTree(t, dir, map[string]string{"config.jsonc": cfg, legacyName + ".jsonc": "{}"})
	if _, err := migrateWaybarDir(dir, "omacove"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "config.jsonc"))
	if bytes.Contains(got, []byte(legacyName)) || strings.Count(string(got), `"custom/omacove"`) != 1 {
		t.Fatalf("config:\n%s", got)
	}
}

// OmaMac's entries on Omarchy's bar keep their place under OmaCove's ids.
func TestLegacyOmarchyJQ(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("no jq")
	}
	in := `{"bar":{"layout":{"right":[{"id":"` + legacyName + `-1","type":"command"},{"id":"clock"},{"id":"` + legacyName + `","type":"command"}]}}}`
	cmd := exec.Command("jq", "-c", legacyOmarchyJQ)
	cmd.Stdin = strings.NewReader(in)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"bar":{"layout":{"right":[{"id":"omacove-1","type":"command"},{"id":"clock"},{"id":"omacove","type":"command"}]}}}`
	if !sameJSON(out, []byte(want)) {
		t.Fatalf("got %s", out)
	}
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
