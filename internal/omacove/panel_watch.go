package omacove

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// Coding agents write widgets straight into the widgets folder. OmaCove watches it: a new
// file arrives as a widget switched off, a changed one replaces its widget. Code nobody has
// allowed yet – new, changed outside OmaCove, written or changed by OmaCove's own AI, or
// imported – does not run at all until the user allows exactly that code in the main
// window, where it is shown: not its command, not its run() calls, not its JavaScript in
// OmaCove's engine or in the web views (which could fetch()). Only OmaCove's own templates
// are allowed as delivered.
//
// A widget gets only the vault variables allowed with its code: the ones its meta.vault
// declares, or – for a widget without that declaration – the ones its code names, worked
// out when it is allowed (or once, when the approvals of before are taken over) and kept
// with the approval. A widget that runs without approval (the setting that trusts the
// folder) gets none.

// ownWrites remembers what SavePanel wrote, so the watch can tell OmaCove's own changes.
var ownWrites = struct {
	mu   sync.Mutex
	sums map[string][32]byte
}{sums: map[string][32]byte{}}

func noteOwnWrite(path string, data []byte) {
	ownWrites.mu.Lock()
	ownWrites.sums[path] = sha256.Sum256(data)
	ownWrites.mu.Unlock()
}

func isOwnWrite(path string, data []byte) bool {
	ownWrites.mu.Lock()
	defer ownWrites.mu.Unlock()
	sum, ok := ownWrites.sums[path]
	return ok && sum == sha256.Sum256(data)
}

// commandFingerprint identifies what a panel runs: a widget's whole code, or a panel's
// command and its actions' commands. It is "" for a panel that runs nothing – and for the
// built-in modules, which run OmaCove's Go code, never a script (Normalize strips any).
func commandFingerprint(p *PanelSpec) string {
	if p == nil {
		return ""
	}
	if p.Type == PanelTypeJSX {
		return sourceFingerprint(p.Source) // all of a widget's code runs: any change counts
	}
	if isKnownBuiltinKind(p.BuiltinKind) && !hasCommands(p) {
		return ""
	}
	var parts []string
	if c := strings.TrimSpace(p.Command); c != "" {
		parts = append(parts, c)
	}
	for _, a := range p.Actions {
		if c := strings.TrimSpace(a.Command); c != "" {
			parts = append(parts, "action:"+c)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// hasCommands reports whether p carries a shell command of its own (main or action).
func hasCommands(p *PanelSpec) bool {
	if strings.TrimSpace(p.Command) != "" {
		return true
	}
	for _, a := range p.Actions {
		if strings.TrimSpace(a.Command) != "" {
			return true
		}
	}
	return false
}

// widgetVaultVars is what p may take from the vault when it is allowed: its meta.vault
// (declared; a computed meta.vault grants nothing), else the variables its code names.
// It is read from the text, never by running the code (staticVault).
func widgetVaultVars(p *PanelSpec) (vars []string, declared bool) {
	d := widgetVaultDecl(p)
	return d.Vars, d.Declared
}

// widgetVaultDecl is widgetVaultVars with the reason (Dynamic: meta.vault is not a literal).
func widgetVaultDecl(p *PanelSpec) vaultDecl {
	if p == nil {
		return vaultDecl{}
	}
	if p.Type == PanelTypeJSX {
		if d := staticVault(p.Source); d.Declared {
			if d.Vars == nil {
				d.Vars = []string{}
			}
			return d
		}
	}
	return vaultDecl{Vars: panelVariables(p)}
}

// approvals are the commands the user allowed, by panel ID, and the vault variables each
// may get. They live next to the configuration, outside the panels folder the agents work in.
type approvals struct {
	mu        sync.Mutex
	path      string
	vaultPath string
	ids       map[string]string     // panel ID → commandFingerprint
	vault     map[string]vaultGrant // panel ID → the vault variables allowed with that code
	shipped   map[string]string     // the templates' own: delivered with OmaCove, always allowed
}

// vaultGrant is what a widget may read from the vault: Vars, as long as its code is FP.
type vaultGrant struct {
	FP       string   `json:"fp"`
	Vars     []string `json:"vars"`
	Declared bool     `json:"declared,omitempty"` // from meta.vault, not worked out from the code
	// Migrated: taken over from the approvals of before (when every widget got the whole
	// vault), worked out from the code and the local scripts it calls. Unresolved are the
	// scripts it calls that could not be read (outside the folder, missing): their variables
	// may be missing, which the widget then says when it fails.
	Migrated   bool     `json:"migrated,omitempty"`
	Unresolved []string `json:"unresolved,omitempty"`
}

func approvalsPath(configPath string) string {
	if configPath == "" {
		configPath = DefaultConfigPath()
	}
	return filepath.Join(filepath.Dir(configPath), "approved-commands.json")
}

func vaultGrantsPath(approvalsPath string) string {
	return filepath.Join(filepath.Dir(approvalsPath), "approved-vault.json")
}

func newApprovals(path string) *approvals {
	ap := &approvals{path: path, vaultPath: vaultGrantsPath(path), ids: map[string]string{}, vault: map[string]vaultGrant{}, shipped: map[string]string{}}
	for _, name := range templateNames {
		if fp := sourceFingerprint(TemplateSource(name)); fp != "" {
			ap.shipped[name] = fp
		}
	}
	return ap
}

// readApprovals reads the allowed commands and vault grants without writing anything: for
// `omacove check`, which only asks whether a file is allowed. A missing file allows nothing.
func readApprovals(path string) *approvals {
	ap := newApprovals(path)
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &ap.ids)
	}
	if raw, err := os.ReadFile(ap.vaultPath); err == nil {
		_ = json.Unmarshal(raw, &ap.vault)
	}
	return ap
}

// loadApprovals reads the allowed commands. Without the file (OmaCove before 1.10) every
// panel there is counts as allowed: they all ran before.
func loadApprovals(path string, panels []*PanelSpec) *approvals {
	return loadApprovalsIn(path, "", panels)
}

// loadApprovalsIn is loadApprovals for the widgets folder dir: a migration also reads the
// local scripts the widgets call there for the variables they need.
func loadApprovalsIn(path, dir string, panels []*PanelSpec) *approvals {
	ap := newApprovals(path)
	ap.loadIDs(panels)
	ap.loadVaultGrants(dir, panels)
	return ap
}

func (ap *approvals) loadIDs(panels []*PanelSpec) {
	raw, err := os.ReadFile(ap.path)
	if err == nil && json.Unmarshal(raw, &ap.ids) == nil {
		// Panels converted to widgets keep what the user allowed.
		changed := false
		for id, fp := range ap.ids {
			if old, nw, ok := migratedFingerprint(id); ok && (old == fp || old == "") && nw != "" {
				ap.ids[id] = nw
				changed = true
			}
		}
		for _, p := range panels {
			if old, nw, ok := migratedFingerprint(p.ID); ok && old == "" && nw != "" && ap.ids[p.ID] == "" {
				ap.ids[p.ID] = nw // it ran nothing before: its converted code is OmaCove's own
				changed = true
			}
		}
		if changed {
			ap.saveLocked()
		}
		return
	}
	ap.ids = map[string]string{}
	for _, p := range panels {
		if fp := commandFingerprint(p); fp != "" {
			ap.ids[p.ID] = fp
		}
	}
	ap.saveLocked()
}

// loadVaultGrants reads what each widget may take from the vault. Without the file (OmaCove
// before the grants, when every widget got the whole vault) every allowed widget keeps the
// variables its meta.vault declares or its code names: worked out once, kept, and shown
// with the widget.
func (ap *approvals) loadVaultGrants(dir string, panels []*PanelSpec) {
	raw, err := os.ReadFile(ap.vaultPath)
	if err == nil && json.Unmarshal(raw, &ap.vault) == nil {
		if ap.vault == nil {
			ap.vault = map[string]vaultGrant{}
		}
		return
	}
	ap.vault = map[string]vaultGrant{}
	for _, p := range panels {
		fp := commandFingerprint(p)
		if fp == "" || ap.ids[p.ID] != fp {
			continue
		}
		g := migratedGrant(dir, p, fp)
		ap.vault[p.ID] = g
		logf("watch", "%s: vault variables taken over from its code and scripts: %v", p.ID, g.Vars)
		if len(g.Unresolved) > 0 {
			logf("watch", "%s: calls scripts OmaCove could not read (%s) – variables they need are missing until meta.vault names them", p.ID, strings.Join(g.Unresolved, ", "))
		}
	}
	ap.saveVaultLocked()
}

// migratedGrant is the grant a widget allowed before the per-widget vault keeps: the names
// its meta.vault declares, else the names its code uses plus the ones the local scripts it
// calls (bash ./jira.sh, python3 sync.py, …) read.
func migratedGrant(dir string, p *PanelSpec, fp string) vaultGrant {
	d := widgetVaultDecl(p)
	g := vaultGrant{FP: fp, Vars: append([]string{}, d.Vars...), Declared: d.Declared, Migrated: true}
	if d.Declared || dir == "" {
		return g
	}
	svars, unresolved := scriptVariables(dir, p.Source+"\n"+p.Command)
	g.Vars = normalizeVarNames(append(g.Vars, svars...))
	g.Unresolved = unresolved
	return g
}

// migrationHint is what a widget taken over from before says when a run of it fails: it
// may lack a vault variable it got before (when every widget got the whole vault).
func (ap *approvals) migrationHint(id, fp string) string {
	if ap == nil {
		return ""
	}
	ap.mu.Lock()
	g, ok := ap.vault[id]
	ap.mu.Unlock()
	if !ok || !g.Migrated || g.Declared || g.FP != fp {
		return ""
	}
	got := T("keine Variable")
	if len(g.Vars) > 0 {
		got = "$" + strings.Join(g.Vars, ", $")
	}
	hint := fmt.Sprintf(T("Hinweis: Seit dem Update bekommt dieses Widget nur noch %s aus dem Tresor."), got)
	if len(g.Unresolved) > 0 {
		hint += " " + fmt.Sprintf(T("Nicht gelesene Skripte: %s."), strings.Join(g.Unresolved, ", "))
	}
	return hint + " " + T("Fehlt eine Variable, nenne sie in meta.vault und gib das Widget neu frei.")
}

func (ap *approvals) saveLocked() {
	raw, _ := json.MarshalIndent(ap.ids, "", "  ")
	if err := os.WriteFile(ap.path, raw, 0o600); err != nil {
		logf("watch", "approvals not saved: %v", err)
	}
}

func (ap *approvals) saveVaultLocked() {
	raw, _ := json.MarshalIndent(ap.vault, "", "  ")
	if err := os.WriteFile(ap.vaultPath, raw, 0o600); err != nil {
		logf("watch", "vault grants not saved: %v", err)
	}
}

// allowed reports whether p's commands may run.
func (ap *approvals) allowed(p *PanelSpec) bool {
	fp := commandFingerprint(p)
	if fp == "" || ap == nil {
		return fp == ""
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	return ap.ids[p.ID] == fp || ap.shipped[p.ID] == fp
}

// allowedFP reports whether the widget id may run the code with fingerprint fp.
func (ap *approvals) allowedFP(id, fp string) bool {
	if fp == "" {
		return true // no code: nothing runs
	}
	if ap == nil {
		return false
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	return ap.ids[id] == fp || ap.shipped[id] == fp
}

// vaultFor returns the vault variables widget id may get while it runs the code fp: none
// unless the user allowed exactly that code.
func (ap *approvals) vaultFor(id, fp string) []string {
	if ap == nil || fp == "" {
		return nil
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if g, ok := ap.vault[id]; ok && g.FP == fp && ap.ids[id] == fp {
		return append([]string(nil), g.Vars...)
	}
	return nil
}

// grantOf returns the stored grant of id (for the detail view).
func (ap *approvals) grantOf(id string) (vaultGrant, bool) {
	if ap == nil {
		return vaultGrant{}, false
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	g, ok := ap.vault[id]
	return g, ok && ap.ids[id] == g.FP
}

// allow lets p's current code run, with the vault variables it declares or names. For
// code the user saw in the review box use App.allowPanelShown, which stores what was shown.
func (ap *approvals) allow(p *PanelSpec) {
	if ap == nil {
		return
	}
	fp := commandFingerprint(p)
	d := widgetVaultDecl(p)
	ap.allowFP(p.ID, fp, d.Vars, d.Declared)
}

// allowFP lets widget id run the code fp with the vault variables vars.
func (ap *approvals) allowFP(id, fp string, vars []string, declared bool) {
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if fp == "" {
		if _, ok := ap.ids[id]; ok {
			delete(ap.ids, id)
			ap.saveLocked()
		}
		if _, ok := ap.vault[id]; ok {
			delete(ap.vault, id)
			ap.saveVaultLocked()
		}
		return
	}
	if ap.ids[id] != fp {
		ap.ids[id] = fp
		ap.saveLocked()
	}
	ap.vault[id] = vaultGrant{FP: fp, Vars: append([]string{}, vars...), Declared: declared}
	ap.saveVaultLocked()
}

func (ap *approvals) forget(id string) {
	if ap == nil {
		return
	}
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if _, ok := ap.ids[id]; ok {
		delete(ap.ids, id)
		ap.saveLocked()
	}
	if _, ok := ap.vault[id]; ok {
		delete(ap.vault, id)
		ap.saveVaultLocked()
	}
}

// isHeld reports whether p waits for the user to allow its commands.
func (a *App) isHeld(p *PanelSpec) bool {
	if a.Config != nil && a.Config.TrustWidgetFolder && p.Type == PanelTypeJSX {
		return false // the user trusts the folder, as Übersicht does (without the vault)
	}
	return !a.approved.allowed(p)
}

// widgetAllowed reports whether widget id may run the code with fingerprint fp.
func (a *App) widgetAllowed(id, fp string) bool {
	if a.Config != nil && a.Config.TrustWidgetFolder {
		return true
	}
	return a.approved.allowedFP(id, fp)
}

// widgetVaultEnv is the part of the vault (and the Jira credentials) widget id gets while it
// runs the code fp: only what was allowed with exactly that code.
func (a *App) widgetVaultEnv(id, fp string) []string {
	full := panelEnv(a.Vault, a.Jira) // also tells the log which values to mask
	return onlyVariables(full, a.approved.vaultFor(id, fp))
}

// allowPanel is the user's OK for p's code as it is now. Prefer allowPanelShown, which
// checks that this is the code the user saw.
func (a *App) allowPanel(p *PanelSpec) {
	a.allowPanelShown(p, commandFingerprint(p), widgetVaultDecl(p))
}

// allowPanelShown is the user's OK in the review box: shownFP is the code the box showed,
// shown the vault grant it showed – exactly that is stored, nothing worked out anew. When
// the code changed since (an agent rewrote the file), nothing is allowed: the box shows the
// new code and asks again. p may be the object the box was made with: the panel is looked
// up anew by its ID.
func (a *App) allowPanelShown(p *PanelSpec, shownFP string, shown vaultDecl) bool {
	if p == nil {
		return false
	}
	if cur := a.findPanel(p.ID); cur != nil {
		p = cur
	}
	if shownFP == "" || commandFingerprint(p) != shownFP {
		logf("watch", "%s: the code changed while it was shown – not allowed", p.ID)
		a.toast(fmt.Sprintf(T("„%s“ hat sich geändert – bitte den neuen Code prüfen"), p.Title))
		return false
	}
	vars := shown.Vars
	if shown.Dynamic {
		vars = nil // a computed meta.vault grants nothing (the box said so)
	}
	a.approved.allowFP(p.ID, shownFP, vars, shown.Declared)
	logf("watch", "%s: code allowed by the user (vault: %v)", p.ID, a.approved.vaultFor(p.ID, shownFP))
	if p.Type == PanelTypeJSX {
		a.syncAllPanelRuntimes() // starts the widget: until now its code was not even loaded
		a.refreshWidget(p.ID)
		a.toast(fmt.Sprintf(T("„%s“ freigegeben"), p.Title))
		return true
	}
	a.refreshPanelAsync(p, fmt.Sprintf(T("„%s“ freigegeben"), p.Title))
	return true
}

// watchPanels follows the panels folder while the app runs.
func (a *App) watchPanels() {
	dir := a.Config.PanelsDir
	w, err := mygo.WatchFiles(context.Background(), dir, mygo.FileWatchOptions{Debounce: 250 * time.Millisecond})
	if err != nil {
		logf("watch", "cannot watch %s: %v", dir, err)
		return
	}
	go func() {
		for {
			events, err := w.Next(context.Background())
			if err != nil {
				logf("watch", "watch of %s ended: %v", dir, err)
				return
			}
			names := map[string]bool{}
			for _, e := range events {
				for _, path := range []string{e.Path, e.OldPath} {
					if strings.HasSuffix(path, WidgetExt) && !strings.Contains(path, "/") && !strings.HasPrefix(path, ".") && !e.IsDir {
						names[path] = true
					}
				}
			}
			if len(names) == 0 {
				continue
			}
			sorted := make([]string, 0, len(names))
			for n := range names {
				sorted = append(sorted, n)
			}
			sort.Strings(sorted)
			a.updateUI(func() {
				for _, n := range sorted {
					a.reloadPanelFile(n)
				}
			})
		}
	}()
}

// reloadPanelFile takes over a widget file changed outside OmaCove (name is its file name in
// the widgets folder): a new file is a new widget on the dashboard, a changed one shows its
// new version at once (hot reload), a deleted one goes. Runs on the main thread.
func (a *App) reloadPanelFile(name string) {
	dir := a.Config.PanelsDir
	path := filepath.Join(dir, name)
	id := strings.TrimSuffix(name, WidgetExt)
	existing := a.findPanel(id)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if existing != nil && existing.Type == PanelTypeJSX {
			_ = DeletePanel(dir, id)
			a.removePanel(id)
			a.approved.forget(id)
			logf("watch", "%s: file removed, widget removed", id)
			a.toast(fmt.Sprintf(T("„%s“ entfernt – die Datei wurde gelöscht"), existing.Title))
		}
		return
	}
	if err != nil || isOwnWrite(path, data) {
		return
	}
	if a.externalAt == nil {
		a.externalAt = map[string]time.Time{}
	}
	a.externalAt[id] = time.Now() // for the result of an agent's run

	if existing == nil {
		p := newWidgetSpec(id)
		p.Source = string(data)
		applyStaticMeta(dir, p)
		p.Normalize()
		_ = SavePanel(dir, p)
		a.panels = append(a.panels, p)
		logf("watch", "%s: new widget from the folder (held: %v)", id, a.isHeld(p))
		a.selectPanel(id)
		a.syncAllPanelRuntimes()
		a.announceExternal(p, fmt.Sprintf(T("Neues Widget „%s“ – auf dem Dashboard; Desktop und Menüleiste schaltest du in OmaCove ein"), p.Title))
		return
	}
	if existing.Type != PanelTypeJSX {
		return
	}
	existing.Source = string(data)
	applyStaticMeta(dir, existing)
	existing.LastRunError = ""
	a.syncAllPanelRuntimes()
	held := a.isHeld(existing)
	logf("watch", "%s: changed in the folder (held: %v)", id, held)
	if held {
		a.selectPanel(id)
		a.announceExternal(existing, fmt.Sprintf(T("„%s“ geändert – läuft erst nach deiner Freigabe in OmaCove"), existing.Title))
		return
	}
	a.toast(fmt.Sprintf(T("„%s“ neu geladen"), existing.Title))
}

// announceExternal tells about a panel an agent wrote: in the window, and as a system
// notification when its commands wait, since the user is in the agent's terminal then.
func (a *App) announceExternal(p *PanelSpec, msg string) {
	a.toast(msg)
	if !a.desktop || !a.isHeld(p) {
		return
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:    reviewNotificationPrefix + p.ID,
		Title: "OmaCove",
		Body:  msg,
		Group: "omamac-review",
	})
	go func() { _ = n.Show() }()
}

const (
	reviewNotificationPrefix      = "omamac-review-"
	panelStatusNotificationPrefix = "omamac-status-"
)

// onNotificationClick opens the main window at the panel a notification is about.
func (a *App) onNotificationClick(id string) {
	panelID, ok := strings.CutPrefix(id, reviewNotificationPrefix)
	if !ok {
		panelID, ok = strings.CutPrefix(id, panelStatusNotificationPrefix)
	}
	if !ok {
		return
	}
	a.updateUI(func() {
		if a.findPanel(panelID) != nil {
			a.selectPanel(panelID)
		}
		a.setTab(TabOverview)
		a.showStudio()
	})
}

// removePanel takes a panel out of the app (its file is already gone or removed by the caller).
func (a *App) removePanel(id string) {
	var next []*PanelSpec
	for _, item := range a.panels {
		if item.ID != id {
			next = append(next, item)
		}
	}
	a.panels = next
	if a.selectedPanelID.Peek() == id && len(a.panels) > 0 {
		a.selectPanel(a.panels[0].ID)
	}
	a.syncAllPanelRuntimes()
}
