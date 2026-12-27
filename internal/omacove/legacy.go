package omacove

// The one-time move from OmaMac (1.x) to OmaCove 2.0. OmaCove knows its old name only
// here: the first start of 2.0 takes the data from the old places – the configuration
// folder, the secret store, the bar modules, the login item, the app's preferences and
// window states – and leaves nothing with the old name behind. Afterwards every step
// finds nothing to do. Nothing else of the old name is supported any more: no omamac
// command, no .omamac files, no import from "omamac".

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	legacyName       = "omamac"            // command, folders, module ids
	legacyTitle      = "OmaMac"            // the app's name (bundle, user data, logs)
	legacyIdentifier = "de.diver80.omamac" // bundle id, Keychain service, LaunchAgent label
)

// legacyVaultService held one Keychain item per vault value before 1.8.1.
const legacyVaultService = legacyIdentifier + ".vault"

// MigrateFromOmaMac moves OmaMac's data to OmaCove's places. Call it once at the start,
// before NewApp, and only for the default configuration. It returns what the user should
// read (a merge with conflicts); everything it does goes to the log as well.
func MigrateFromOmaMac() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	notes := migrateConfigDir(home)
	migrateSecrets(home)
	switch goos {
	case "linux":
		migrateWaybar(home)
		migrateOmarchyShell(home)
		migrateLinuxInstall(home)
	case "darwin":
		migrateMacOS(home)
	}
	migrateUserData()
	for _, n := range notes {
		logf("migrate", "%s", n)
	}
	return notes
}

// ---- the configuration folder ----

// migrateConfigDir moves ~/.config/omamac to ~/.config/omacove. When both exist (a 2.0
// test run made the new one), the old one is merged in: what the new folder lacks moves
// over, and the old version of every file both have goes to a folder from-1.x-<date> in
// the new one, which the returned note names.
func migrateConfigDir(home string) []string {
	oldDir := filepath.Join(home, ".config", legacyName)
	newDir := filepath.Join(home, ".config", "omacove")
	fi, err := os.Lstat(oldDir)
	if err != nil {
		return nil
	}
	if fi.Mode()&os.ModeSymlink != 0 { // the link an earlier 2.0 build left
		_ = os.Remove(oldDir)
		return nil
	}
	if !fi.IsDir() {
		return nil
	}
	var notes []string
	if _, err := os.Lstat(newDir); errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(oldDir, newDir); err != nil {
			return []string{fmt.Sprintf(T("OmaCove konnte %s nicht nach %s verschieben: %v"), oldDir, newDir, err)}
		}
		logf("migrate", "%s → %s", oldDir, newDir)
	} else {
		conflicts := filepath.Join(newDir, "from-1.x-"+time.Now().Format("20060102-150405"))
		moved, kept, err := mergeDir(oldDir, newDir, conflicts)
		if err == nil {
			err = removeEmptyDirs(oldDir)
		}
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf(T("OmaCove hat %s nur zum Teil nach %s übernommen (%v); der Rest liegt noch dort."), oldDir, newDir, err))
		case kept > 0:
			_ = os.WriteFile(filepath.Join(conflicts, "README.txt"), []byte(fmt.Sprintf(
				"OmaCove 2.0 merged %s (OmaMac 1.x) into %s.\nThese are the 1.x versions of files that existed in both;\n%s kept its own. Copy back what you need, then delete this folder.\n",
				oldDir, newDir, newDir)), 0o600)
			notes = append(notes, fmt.Sprintf(T("OmaCove hat %s mit %s zusammengeführt: %d übernommen, %d gab es schon – deren alte Fassungen liegen in %s."), oldDir, newDir, moved, kept, conflicts))
		default:
			notes = append(notes, fmt.Sprintf(T("OmaCove hat %s mit %s zusammengeführt (%d übernommen)."), oldDir, newDir, moved))
		}
	}
	// Files that only the old app used.
	for _, name := range []string{filepath.Join("bin", legacyName), legacyName + ".log", legacyName + ".log.1"} {
		_ = os.Remove(filepath.Join(newDir, name))
	}
	rewriteConfigPaths(filepath.Join(newDir, "config.json"), oldDir, newDir)
	return notes
}

// mergeDir moves what is in src into dst: entries dst lacks move, folders both have are
// merged, and of files both have the one in src goes to conflicts (same relative path).
func mergeDir(src, dst, conflicts string) (moved, kept int, err error) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return 0, 0, err
	}
	for _, e := range entries {
		from, to := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		toInfo, statErr := os.Lstat(to)
		switch {
		case errors.Is(statErr, os.ErrNotExist):
			if err := os.MkdirAll(dst, 0o700); err != nil {
				return moved, kept, err
			}
			if err := os.Rename(from, to); err != nil {
				return moved, kept, err
			}
			moved++
		case statErr != nil:
			return moved, kept, statErr
		case e.Type().IsDir() && toInfo.IsDir():
			m, k, err := mergeDir(from, to, filepath.Join(conflicts, e.Name()))
			moved, kept = moved+m, kept+k
			if err != nil {
				return moved, kept, err
			}
		default:
			if err := os.MkdirAll(conflicts, 0o700); err != nil {
				return moved, kept, err
			}
			if err := os.Rename(from, filepath.Join(conflicts, e.Name())); err != nil {
				return moved, kept, err
			}
			kept++
		}
	}
	return moved, kept, nil
}

// removeEmptyDirs removes dir and the empty folders in it; a file left in it is an error.
func removeEmptyDirs(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			return fmt.Errorf("%s is not empty", dir)
		}
		if err := removeEmptyDirs(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return os.Remove(dir)
}

// rewriteConfigPaths points the folders of the configuration at path that were in oldDir
// to newDir.
func rewriteConfigPaths(path, oldDir, newDir string) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		return
	}
	moved := movedPath(cfg.PanelsDir, oldDir, newDir)
	if moved == cfg.PanelsDir {
		return
	}
	cfg.PanelsDir = moved
	if err := SaveConfig(path, cfg); err != nil {
		logf("migrate", "%s not updated: %v", path, err)
	}
}

// movedPath is path with the folder oldDir replaced by newDir.
func movedPath(path, oldDir, newDir string) string {
	if path == oldDir {
		return newDir
	}
	if rest, ok := strings.CutPrefix(path, oldDir+string(filepath.Separator)); ok {
		return filepath.Join(newDir, rest)
	}
	return path
}

// ---- the widget folder ----

var reLegacyImport = regexp.MustCompile(`((?:from|import)\s*|require\(\s*)(["'])` + legacyName + `(["'])`)

// migrateStateDir moves the state folder .omamac of the widget folder dir to .omacove
// (merged like the configuration folder) and rewrites the widgets that import from
// "omamac" to import from "omacove".
func migrateStateDir(dir string) {
	oldDir := filepath.Join(dir, "."+legacyName)
	if fi, err := os.Lstat(oldDir); err == nil && fi.IsDir() {
		newDir := filepath.Join(dir, stateDirName)
		if _, err := os.Lstat(newDir); errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(oldDir, newDir); err != nil {
				logf("migrate", "%s not moved: %v", oldDir, err)
			}
		} else {
			conflicts := filepath.Join(newDir, "from-1.x-"+time.Now().Format("20060102-150405"))
			moved, kept, err := mergeDir(oldDir, newDir, conflicts)
			if err == nil {
				err = removeEmptyDirs(oldDir)
			}
			logf("migrate", "%s merged into %s: %d moved, %d in %s, err %v", oldDir, newDir, moved, kept, conflicts, err)
		}
	}
	widgets, _ := filepath.Glob(filepath.Join(dir, "*.jsx"))
	for _, w := range widgets {
		src, err := os.ReadFile(w)
		if err != nil || !reLegacyImport.Match(src) {
			continue
		}
		out := reLegacyImport.ReplaceAll(src, []byte(`${1}${2}omacove${3}`))
		if err := writeFileAtomicMode(w, out, 0o644); err != nil {
			logf("migrate", "%s not rewritten: %v", w, err)
		}
	}
}

// ---- the secret store ----

// secretItems is the part of a credential store the migration needs (Keychain, Secret
// Service; a map in tests).
type secretItems interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte, opts ...mygo.SecretOptions) error
	Delete(key string) error
}

// legacySecretStores are the old services and the new one; tests swap them.
var legacySecretStores = func() (oldItem, oldVault, current secretItems) {
	return mygo.Secrets.Service(legacyIdentifier), mygo.Secrets.Service(legacyVaultService), mygo.Secrets.Service(secretsService)
}

// migrateSecrets moves the secrets of the old service into OmaCove's item and deletes
// the old items. Values OmaCove has already keep theirs.
func migrateSecrets(home string) {
	if envVar("NO_KEYCHAIN") == "1" {
		return
	}
	oldItem, oldVault, current := legacySecretStores()
	names := vaultNames(filepath.Join(home, ".config", "omacove"))
	if err := moveSecrets(oldItem, oldVault, current, names); err != nil {
		logf("migrate", "secrets not moved: %v", err)
	}
}

// moveSecrets merges the item "secrets" of oldItem – and, for the vault names given, the
// per-value items of oldVault (before 1.8.1) – into the item of current, then deletes the
// old ones.
func moveSecrets(oldItem, oldVault, current secretItems, names []string) error {
	merged := map[string]string{}
	raw, err := current.Get(secretsKey)
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &merged); err != nil {
			return fmt.Errorf("OmaCove's item is unreadable: %w", err)
		}
	case !errors.Is(err, mygo.ErrSecretNotFound):
		return err // never overwrite an item we could not read
	}
	changed := false
	oldRaw, err := oldItem.Get(secretsKey)
	hadOld := err == nil
	if hadOld {
		var old map[string]string
		if err := json.Unmarshal(oldRaw, &old); err != nil {
			return fmt.Errorf("the old item is unreadable: %w", err)
		}
		for k, v := range old {
			if _, ok := merged[k]; !ok && v != "" {
				merged[k], changed = v, true
			}
		}
	} else if !errors.Is(err, mygo.ErrSecretNotFound) {
		return err
	}
	var oldValues []string
	for _, n := range names {
		v, err := oldVault.Get(n)
		if err != nil {
			continue
		}
		oldValues = append(oldValues, n)
		if _, ok := merged["vault:"+n]; !ok && len(v) > 0 {
			merged["vault:"+n], changed = string(v), true
		}
	}
	if changed {
		data, err := json.Marshal(merged)
		if err != nil {
			return err
		}
		if err := current.Set(secretsKey, data); err != nil {
			return err
		}
	}
	if hadOld {
		_ = oldItem.Delete(secretsKey)
	}
	for _, n := range oldValues {
		_ = oldVault.Delete(n)
	}
	if changed {
		logf("migrate", "secrets moved from %s to %s", legacyIdentifier, secretsService)
	}
	return nil
}

// vaultNames are the variables of the vault files in dir (the names only).
func vaultNames(dir string) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "*vault.json"))
	var names []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var sf vaultStoreFile
		if json.Unmarshal(raw, &sf) != nil {
			continue
		}
		for _, e := range sf.Entries {
			names = append(names, e.Name)
		}
	}
	return names
}

// ---- Waybar and Omarchy's bar (Linux) ----

const (
	legacyWaybarCSSStart = "/* " + legacyName + "-start: written by `" + legacyName + " waybar install` */"
	legacyWaybarCSSEnd   = "/* " + legacyName + "-end */"
)

// migrateWaybar renames OmaMac's modules in the user's Waybar configuration to OmaCove's
// where they are – replaced, not added a second time – and writes the new modules file
// in place of the old one. The app sets the bar up as usual afterwards.
func migrateWaybar(home string) {
	user, _ := waybarSearchDirs(func(k string) string {
		if k == "HOME" {
			return home
		}
		return os.Getenv(k)
	})
	for _, dir := range user {
		changed, err := migrateWaybarDir(dir, omacoveCommand())
		if err != nil {
			logf("migrate", "Waybar in %s: %v", dir, err)
		} else if changed {
			logf("migrate", "Waybar in %s: OmaMac's modules are OmaCove's now", dir)
		}
	}
}

// migrateWaybarDir is migrateWaybar for one folder of Waybar's.
func migrateWaybarDir(dir, bin string) (changed bool, err error) {
	oldModules := filepath.Join(dir, legacyName+".jsonc")
	newModules := filepath.Join(dir, waybarModulesFile)
	for _, name := range []string{"config.jsonc", "config", "config.json"} {
		cfg := filepath.Join(dir, name)
		text, err := os.ReadFile(cfg)
		if err != nil || !bytes.Contains(text, []byte(`"custom/`+legacyName)) && !bytes.Contains(text, []byte(strconv.Quote(oldModules))) {
			continue
		}
		edited := string(text)
		if strings.Contains(edited, `"custom/omacove"`) {
			// OmaCove's modules are there already: OmaMac's only go.
			edited = removeLegacyWaybarModules(edited)
			edited = removeIncludeEntry(edited, strconv.Quote(oldModules))
		} else {
			edited = strings.ReplaceAll(edited, `"custom/`+legacyName, `"custom/omacove`)
			edited = strings.ReplaceAll(edited, strconv.Quote(oldModules), strconv.Quote(newModules))
		}
		backup := fmt.Sprintf("%s.omacove-backup-%s", cfg, time.Now().Format("20060102-150405"))
		if err := os.WriteFile(backup, text, 0o644); err != nil {
			return changed, err
		}
		if err := os.WriteFile(cfg, []byte(edited), 0o644); err != nil {
			return changed, err
		}
		changed = true
	}
	if _, err := os.Stat(oldModules); err == nil {
		if err := os.WriteFile(newModules, []byte(waybarModules(bin)), 0o644); err != nil {
			return changed, err
		}
		if err := os.Remove(oldModules); err != nil {
			return changed, err
		}
		changed = true
	}
	css := filepath.Join(dir, "style.css")
	if style, err := os.ReadFile(css); err == nil {
		s := string(style)
		if i := strings.Index(s, legacyWaybarCSSStart); i >= 0 {
			if j := strings.Index(s[i:], legacyWaybarCSSEnd); j >= 0 {
				end := i + j + len(legacyWaybarCSSEnd)
				if end < len(s) && s[end] == '\n' {
					end++
				}
				repl := waybarCSS()
				if strings.Contains(s, waybarCSSStart) {
					repl = ""
				}
				if err := os.WriteFile(css, []byte(s[:i]+repl+s[end:]), 0o644); err != nil {
					return changed, err
				}
				changed = true
			}
		}
	}
	return changed, nil
}

var reLegacyWaybarModule = regexp.MustCompile(`"custom/` + legacyName + `(-[0-9]+)?",\s*`)

// removeLegacyWaybarModules takes OmaMac's module names out of a configuration.
func removeLegacyWaybarModules(text string) string {
	return reLegacyWaybarModule.ReplaceAllString(text, "")
}

// removeIncludeEntry takes the quoted path inc out of "include".
func removeIncludeEntry(text, inc string) string {
	for _, form := range []string{inc + ", ", ", " + inc, inc} {
		if strings.Contains(text, form) {
			return strings.Replace(text, form, "", 1)
		}
	}
	return text
}

// legacyOmarchyJQ renames OmaMac's entries of Omarchy's shell.json to OmaCove's ids, in
// place; the app's setup then gives them OmaCove's command.
const legacyOmarchyJQ = `
def old: ((.id // "") | tostring | test("^` + legacyName + `(-[0-9]+)?$"));
def arr: if type == "array" then . else [] end;
if (.bar.layout | type) == "object" then
  .bar.layout |= with_entries(.value |= (arr | map(if old then .id |= sub("^` + legacyName + `"; "omacove") else . end)))
else . end
`

// migrateOmarchyShell renames OmaMac's modules on Omarchy's bar.
func migrateOmarchyShell(home string) {
	user := filepath.Join(home, ".config", "omarchy", "shell.json")
	raw, err := os.ReadFile(user)
	if err != nil || !bytes.Contains(raw, []byte(`"`+legacyName)) {
		return
	}
	cmd := exec.Command("jq", legacyOmarchyJQ)
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.Output()
	if err != nil {
		logf("migrate", "shell.json: jq: %v", err)
		return
	}
	if sameJSON(raw, out) {
		return
	}
	backup := fmt.Sprintf("%s.omacove-backup-%s", user, time.Now().Format("20060102-150405"))
	if err := os.WriteFile(backup, raw, 0o644); err != nil {
		return
	}
	if err := writeFileAtomic(user, out); err != nil {
		logf("migrate", "shell.json: %v", err)
		return
	}
	logf("migrate", "shell.json: OmaMac's modules are OmaCove's now")
}

// migrateLinuxInstall removes OmaMac's installation by install.sh (~/.local/omamac.app,
// its command and its desktop entry) once OmaCove runs from somewhere else.
func migrateLinuxInstall(home string) {
	appDir := filepath.Join(home, ".local", legacyName+".app")
	if _, err := os.Stat(appDir); err != nil {
		return
	}
	if exe, err := os.Executable(); err == nil {
		exe, _ = filepath.EvalSymlinks(exe)
		if strings.HasPrefix(exe, appDir+string(filepath.Separator)) {
			return // this is it
		}
	}
	bin := filepath.Join(home, ".local", "bin", legacyName)
	if target, err := os.Readlink(bin); err == nil && strings.Contains(target, legacyName+".app") {
		_ = os.Remove(bin)
	} else if raw, err := os.ReadFile(bin); err == nil && len(raw) < 4096 && bytes.Contains(raw, []byte(legacyName+".app")) {
		_ = os.Remove(bin) // a wrapper script of install.sh
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	_ = os.Remove(filepath.Join(dataHome, "applications", legacyName+".desktop"))
	if err := os.RemoveAll(appDir); err != nil {
		logf("migrate", "%s not removed: %v", appDir, err)
		return
	}
	logf("migrate", "removed OmaMac's installation in %s", appDir)
}

// ---- macOS ----

// migrateMacOS moves the login item and the preferences to OmaCove's identifier and
// removes OmaMac's logs and caches.
func migrateMacOS(home string) {
	oldAgent := filepath.Join(home, "Library", "LaunchAgents", legacyIdentifier+".plist")
	if _, err := os.Stat(oldAgent); err == nil {
		_ = exec.Command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), legacyIdentifier)).Run()
		if err := os.Remove(oldAgent); err == nil {
			if !IsLaunchAtLoginEnabled() {
				_ = SetLaunchAtLogin(true)
			}
			logf("migrate", "login item %s → %s", legacyIdentifier, launchAgentLabel)
		}
	}
	oldPrefs := filepath.Join(home, "Library", "Preferences", legacyIdentifier+".plist")
	if _, err := os.Stat(oldPrefs); err == nil {
		newPrefs := filepath.Join(home, "Library", "Preferences", launchAgentLabel+".plist")
		if _, err := os.Stat(newPrefs); errors.Is(err, os.ErrNotExist) {
			if data, err := exec.Command("defaults", "export", legacyIdentifier, "-").Output(); err == nil {
				imp := exec.Command("defaults", "import", launchAgentLabel, "-")
				imp.Stdin = bytes.NewReader(data)
				_ = imp.Run()
			}
		}
		_ = exec.Command("defaults", "delete", legacyIdentifier).Run()
		_ = os.Remove(oldPrefs)
		logf("migrate", "preferences %s → %s", legacyIdentifier, launchAgentLabel)
	}
	for _, dir := range []string{
		filepath.Join(home, "Library", "Logs", legacyTitle),
		filepath.Join(home, "Library", "Caches", legacyTitle),
		filepath.Join(home, "Library", "Caches", legacyIdentifier),
	} {
		_ = os.RemoveAll(dir)
	}
}

// migrateUserData moves the app's own folder of mygo (window states) from OmaMac's name
// to OmaCove's.
func migrateUserData() {
	base, err := os.UserConfigDir()
	if err != nil {
		return
	}
	oldDir, newDir := filepath.Join(base, legacyTitle), filepath.Join(base, "OmaCove")
	if _, err := os.Stat(oldDir); err != nil {
		return
	}
	if _, err := os.Lstat(newDir); errors.Is(err, os.ErrNotExist) {
		if os.Rename(oldDir, newDir) == nil {
			logf("migrate", "%s → %s", oldDir, newDir)
		}
		return
	}
	_ = os.RemoveAll(oldDir) // only window states: OmaCove's own win
}
