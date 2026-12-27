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
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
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
	notes = append(notes, migrateSecrets(home)...)
	switch goos {
	case "linux":
		migrateWaybar(home)
		migrateOmarchyShell(home)
		migrateLinuxInstall(home)
	case "darwin":
		notes = append(notes, migrateMacOS(home)...)
	}
	migrateUserData()
	for _, n := range notes {
		logf("migrate", "%s", n)
	}
	return notes
}

// migrateFromOmaMac is what a start of the app runs; tests swap it.
var migrateFromOmaMac = MigrateFromOmaMac

// MigrateForStart runs the migration for a start of the app (gui) with the default
// configuration and returns its notices for the main window. A command line start (check,
// vars, log …) never migrates – no Keychain prompt during an agent's run, no notice that
// nobody sees – and only says on stderr that the app should be started once.
func MigrateForStart(configPath string, gui bool, stderr io.Writer) []string {
	if configPath != DefaultConfigPath() {
		return nil
	}
	if gui {
		return migrateFromOmaMac()
	}
	if legacyDataPresent() {
		fmt.Fprintln(stderr, T("OmaCove: Daten von OmaMac 1.x gefunden – starte die App einmal, damit sie übernommen werden."))
	}
	return nil
}

// legacyDataPresent tells whether OmaMac's configuration folder is still there (without
// asking the Keychain).
func legacyDataPresent() bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	fi, err := os.Lstat(filepath.Join(home, ".config", legacyName))
	if err != nil {
		return false
	}
	if fi.Mode()&os.ModeSymlink != 0 { // a dotfiles link stays; its folder was copied once
		_, err := os.Stat(filepath.Join(home, ".config", "omacove", fromLinkMarker))
		return err != nil
	}
	return true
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
	if fi.Mode()&os.ModeSymlink != 0 {
		return migrateConfigLink(oldDir, newDir)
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

// fromLinkMarker in the new folder records that the folder behind a link at the old place
// was copied over, so the copy happens once.
const fromLinkMarker = ".from-1.x-link"

// migrateConfigLink handles ~/.config/omamac as a link. The link an earlier 2.0 build left
// (to ~/.config/omacove) goes. Any other link – dotfiles, stow – points at the user's 1.x
// data: that folder is copied into the new one (merged like a folder at the old place),
// and neither the link nor its target are touched.
func migrateConfigLink(oldDir, newDir string) []string {
	target, err := filepath.EvalSymlinks(oldDir)
	if err != nil {
		logf("migrate", "%s: dangling link left alone: %v", oldDir, err)
		return nil
	}
	if resolvedNew, err := filepath.EvalSymlinks(newDir); err == nil && resolvedNew == target {
		_ = os.Remove(oldDir) // the link an earlier 2.0 build left
		return nil
	}
	if fi, err := os.Stat(target); err != nil || !fi.IsDir() {
		logf("migrate", "%s: link to %s left alone (no folder)", oldDir, target)
		return nil
	}
	if _, err := os.Stat(filepath.Join(newDir, fromLinkMarker)); err == nil {
		return nil // copied on an earlier start
	}
	conflicts := filepath.Join(newDir, "from-1.x-"+time.Now().Format("20060102-150405"))
	copied, kept, err := copyMergeDir(target, newDir, conflicts)
	if err != nil {
		return []string{fmt.Sprintf(T("OmaCove hat %s (Link auf %s) nur zum Teil nach %s kopiert: %v"), oldDir, target, newDir, err)}
	}
	_ = os.WriteFile(filepath.Join(newDir, fromLinkMarker), []byte(target+"\n"), 0o600)
	for _, name := range []string{filepath.Join("bin", legacyName), legacyName + ".log", legacyName + ".log.1"} {
		_ = os.Remove(filepath.Join(newDir, name))
	}
	cfgPath := filepath.Join(newDir, "config.json")
	rewriteConfigPaths(cfgPath, oldDir, newDir)
	rewriteConfigPaths(cfgPath, target, newDir)
	note := fmt.Sprintf(T("OmaCove hat %s aus %s (Link %s) übernommen: %d kopiert."), newDir, target, oldDir, copied)
	if kept > 0 {
		note = fmt.Sprintf(T("OmaCove hat %s aus %s (Link %s) übernommen: %d kopiert, %d gab es schon – deren alte Fassungen liegen in %s."), newDir, target, oldDir, copied, kept, conflicts)
	}
	return []string{note + " " + fmt.Sprintf(T("Der Link und %s bleiben unverändert; entferne sie selbst, wenn du sie nicht mehr brauchst."), target)}
}

// copyMergeDir is mergeDir by copying: src stays as it is.
func copyMergeDir(src, dst, conflicts string) (copied, kept int, err error) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return 0, 0, err
	}
	for _, e := range entries {
		from, to := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		toInfo, statErr := os.Lstat(to)
		switch {
		case errors.Is(statErr, os.ErrNotExist):
			if err := copyTree(from, to); err != nil {
				return copied, kept, err
			}
			copied++
		case statErr != nil:
			return copied, kept, statErr
		case e.IsDir() && toInfo.IsDir():
			c, k, err := copyMergeDir(from, to, filepath.Join(conflicts, e.Name()))
			copied, kept = copied+c, kept+k
			if err != nil {
				return copied, kept, err
			}
		default:
			if err := copyTree(from, filepath.Join(conflicts, e.Name())); err != nil {
				return copied, kept, err
			}
			kept++
		}
	}
	return copied, kept, nil
}

// copyTree copies the file, link or folder src to dst (modes kept, links as links).
func copyTree(src, dst string) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		link, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(link, dst)
	case fi.IsDir():
		if err := os.MkdirAll(dst, fi.Mode().Perm()|0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	case fi.Mode().IsRegular():
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, fi.Mode().Perm())
	}
	return nil // sockets and the like: nothing to keep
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
// the old items. Values OmaCove has already keep theirs; a different 1.x value is kept
// beside it (see moveSecrets).
func migrateSecrets(home string) []string {
	if envVar("NO_KEYCHAIN") == "1" {
		return nil
	}
	oldItem, oldVault, current := legacySecretStores()
	names := vaultNames(filepath.Join(home, ".config", "omacove"))
	notes, err := moveSecrets(oldItem, oldVault, current, names)
	if err != nil {
		logf("migrate", "secrets not moved: %v", err)
		notes = append(notes, fmt.Sprintf(T("OmaCove konnte die Geheimnisse von OmaMac nicht übernehmen (%v); sie bleiben im alten Schlüsselbund-Eintrag."), err))
	}
	return notes
}

// legacySecretPrefix marks a 1.x value kept beside a different one of OmaCove's.
const legacySecretPrefix = "from-1.x:"

// keepLegacySecret puts the 1.x value v of key into merged: under key when OmaCove has
// none, beside it under from-1.x:key (or from-1.x-N:key) when OmaCove has a different
// one. It returns whether merged changed and the name a different value is kept under.
func keepLegacySecret(merged map[string]string, key, v string) (changed bool, keptAs string) {
	if v == "" {
		return false, ""
	}
	cur, ok := merged[key]
	if !ok {
		merged[key] = v
		return true, ""
	}
	if cur == v {
		return false, ""
	}
	for i := 1; ; i++ {
		name := legacySecretPrefix + key
		if i > 1 {
			name = fmt.Sprintf("from-1.x-%d:%s", i, key)
		}
		have, ok := merged[name]
		if !ok {
			merged[name] = v
			return true, name
		}
		if have == v {
			return false, "" // kept on an earlier run
		}
	}
}

// moveSecrets merges the item "secrets" of oldItem – and, for the vault names given, the
// per-value items of oldVault (before 1.8.1) – into the item of current, then deletes the
// old ones, but only once the new item reads back with every value. A 1.x value that
// differs from OmaCove's is kept under from-1.x:<key>; the notes name such keys, never
// values.
func moveSecrets(oldItem, oldVault, current secretItems, names []string) ([]string, error) {
	merged := map[string]string{}
	raw, err := current.Get(secretsKey)
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &merged); err != nil {
			return nil, fmt.Errorf("OmaCove's item is unreadable: %w", err)
		}
	case !errors.Is(err, mygo.ErrSecretNotFound):
		return nil, err // never overwrite an item we could not read
	}
	changed := false
	var keptAside []string
	keep := func(key, v string) {
		c, as := keepLegacySecret(merged, key, v)
		changed = changed || c
		if as != "" {
			keptAside = append(keptAside, as)
		}
	}
	oldRaw, err := oldItem.Get(secretsKey)
	hadOld := err == nil
	if hadOld {
		var old map[string]string
		if err := json.Unmarshal(oldRaw, &old); err != nil {
			return nil, fmt.Errorf("the old item is unreadable: %w", err)
		}
		keys := make([]string, 0, len(old))
		for k := range old {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			keep(k, old[k])
		}
	} else if !errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, err
	}
	var oldValues []string
	for _, n := range names {
		v, err := oldVault.Get(n)
		if err != nil {
			continue
		}
		oldValues = append(oldValues, n)
		keep("vault:"+n, string(v))
	}
	if changed {
		data, err := json.Marshal(merged)
		if err != nil {
			return nil, err
		}
		if err := current.Set(secretsKey, data); err != nil {
			return nil, err
		}
	}
	// The old entries go only when OmaCove's item reads back with every value.
	if hadOld || len(oldValues) > 0 {
		back, err := current.Get(secretsKey)
		var got map[string]string
		if err == nil {
			err = json.Unmarshal(back, &got)
		}
		if err == nil && !maps.Equal(got, merged) {
			err = errors.New("OmaCove's item does not read back as written")
		}
		if err != nil {
			return nil, fmt.Errorf("old entries kept: %w", err)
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
	if len(keptAside) == 0 {
		return nil, nil
	}
	return []string{fmt.Sprintf(T("OmaCove hatte für einige Geheimnisse schon eigene Werte, die in OmaMac anders lauteten. Die alten Werte liegen im Schlüsselbund-Eintrag %s unter: %s"), secretsService, strings.Join(keptAside, ", "))}, nil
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
				backup := fmt.Sprintf("%s.omacove-backup-%s", css, time.Now().Format("20060102-150405"))
				if err := os.WriteFile(backup, style, 0o644); err != nil {
					return changed, err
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

var (
	reLegacyWaybarModule     = regexp.MustCompile(`"custom/` + legacyName + `(-[0-9]+)?"\s*,\s*`)        // another follows
	reLegacyWaybarModuleLast = regexp.MustCompile(`\s*,\s*"custom/` + legacyName + `(-[0-9]+)?"(\s*\])`) // the last one
	reLegacyWaybarModuleOnly = regexp.MustCompile(`\[\s*"custom/` + legacyName + `(-[0-9]+)?"\s*\]`)     // the only one
)

// removeLegacyWaybarModules takes OmaMac's module names out of a configuration's arrays,
// wherever they stand in them.
func removeLegacyWaybarModules(text string) string {
	text = reLegacyWaybarModule.ReplaceAllString(text, "")
	text = reLegacyWaybarModuleLast.ReplaceAllString(text, "$2")
	return reLegacyWaybarModuleOnly.ReplaceAllString(text, "[]")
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

// The macOS tools the migration calls; tests swap them.
var (
	// runDefaults runs /usr/bin/defaults with args and stdin and returns its output.
	runDefaults = func(stdin []byte, args ...string) ([]byte, error) {
		cmd := exec.Command("defaults", args...)
		if stdin != nil {
			cmd.Stdin = bytes.NewReader(stdin)
		}
		return cmd.Output()
	}
	bootoutLegacyAgent = func() {
		_ = exec.Command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), legacyIdentifier)).Run()
	}
	loginItemEnabled = IsLaunchAtLoginEnabled
	setLoginItem     = SetLaunchAtLogin
)

// migrateMacOS moves the login item and the preferences to OmaCove's identifier and
// removes OmaMac's logs and caches. It returns what the user should read.
func migrateMacOS(home string) []string {
	var notes []string
	notes = append(notes, migrateLoginItem(home)...)
	notes = append(notes, migratePreferences(home)...)
	for _, dir := range []string{
		filepath.Join(home, "Library", "Logs", legacyTitle),
		filepath.Join(home, "Library", "Caches", legacyTitle),
		filepath.Join(home, "Library", "Caches", legacyIdentifier),
	} {
		_ = os.RemoveAll(dir)
	}
	return notes
}

// migrateLoginItem replaces OmaMac's LaunchAgent by OmaCove's. When OmaCove's cannot be
// written, the user is told: the login item is gone otherwise without a word.
func migrateLoginItem(home string) []string {
	oldAgent := filepath.Join(home, "Library", "LaunchAgents", legacyIdentifier+".plist")
	if _, err := os.Stat(oldAgent); err != nil {
		return nil
	}
	bootoutLegacyAgent()
	if err := os.Remove(oldAgent); err != nil {
		logf("migrate", "%s not removed: %v", oldAgent, err)
		return nil
	}
	if !loginItemEnabled() {
		if err := setLoginItem(true); err != nil {
			logf("migrate", "login item not re-created: %v", err)
			return []string{fmt.Sprintf(T("OmaCove konnte den Anmeldestart von OmaMac nicht übernehmen (%v). Schalte „Beim Anmelden starten“ in den Einstellungen wieder ein."), err)}
		}
	}
	logf("migrate", "login item %s → %s", legacyIdentifier, launchAgentLabel)
	return nil
}

// migratePreferences moves OmaMac's preferences domain to OmaCove's. The old domain is
// deleted only when OmaCove has its own already or the import succeeded.
func migratePreferences(home string) []string {
	oldPrefs := filepath.Join(home, "Library", "Preferences", legacyIdentifier+".plist")
	if _, err := os.Stat(oldPrefs); err != nil {
		return nil
	}
	newPrefs := filepath.Join(home, "Library", "Preferences", launchAgentLabel+".plist")
	if _, err := os.Stat(newPrefs); errors.Is(err, os.ErrNotExist) {
		data, err := runDefaults(nil, "export", legacyIdentifier, "-")
		if err == nil {
			_, err = runDefaults(data, "import", launchAgentLabel, "-")
		}
		if err != nil {
			logf("migrate", "preferences not moved, %s kept: %v", oldPrefs, err)
			return []string{fmt.Sprintf(T("OmaCove konnte die Einstellungen von OmaMac nicht übernehmen (%v); %s bleibt erhalten."), err, oldPrefs)}
		}
	}
	_, _ = runDefaults(nil, "delete", legacyIdentifier)
	_ = os.Remove(oldPrefs)
	logf("migrate", "preferences %s → %s", legacyIdentifier, launchAgentLabel)
	return nil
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
