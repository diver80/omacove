package omacove

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// The widgets folder holds one <id>.jsx per widget: the code, which agents and editors
// change. What OmaCove keeps about a widget (where it shows, its tile, its AI history)
// lives in .omacove/<id>.json, beside the built-in modules' settings. Panels of the
// format before (<id>.json with metrics, rows or HTML) are converted to widgets as
// OmaCove starts; the originals go to .omacove/migrated/.

const stateDirName = ".omacove"

func stateDir(dir string) string { return filepath.Join(dir, stateDirName) }

//go:embed templates/*.jsx
var widgetTemplates embed.FS

// TemplateSource returns the code of the template name (system, clock, …).
func TemplateSource(name string) string {
	b, err := widgetTemplates.ReadFile("templates/" + name + WidgetExt)
	if err != nil {
		return ""
	}
	return string(b)
}

// templateNames lists the templates, in the order the gallery shows them.
var templateNames = []string{"system", "clock", "weather", "battery", "focus"}

// starterWidgets are put on a new installation: the desktop shows them at once.
var starterWidgets = []string{"system", "clock", "weather"}

// mobileUnsupportedTemplates need shell commands (sysctl, pmset, /sys/class/power_supply)
// that do not exist on Android/iOS.
func templateWorksOnCurrentPlatform(id string) bool {
	if isMobile() {
		return id != "system" && id != "battery"
	}
	return true
}

func activeStarterWidgets() []string {
	var out []string
	for _, name := range starterWidgets {
		if templateWorksOnCurrentPlatform(name) {
			out = append(out, name)
		}
	}
	return out
}

// templateSpec is the widget of a template, as the gallery adds it.
func templateSpec(name string) *PanelSpec {
	src := TemplateSource(name)
	if src == "" {
		return nil
	}
	p := &PanelSpec{ID: name, Title: humanizeID(name), Type: PanelTypeJSX, Source: src}
	applyStaticMeta(os.TempDir(), p)
	p.Normalize()
	return p
}

// humanizeID makes a title of a file name: "github-prs" → "Github prs".
func humanizeID(id string) string {
	s := strings.NewReplacer("-", " ", "_", " ").Replace(id)
	s = strings.TrimSpace(s)
	if s == "" {
		return id
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// applyStaticMeta reads a widget's meta (title, icon, …) without running its commands:
// the list shows the right names before the engine runs.
func applyStaticMeta(dir string, p *PanelSpec) {
	m, ok := widgetMetaOf(dir, p.ID, p.Source)
	if !ok {
		return
	}
	if !p.Renamed {
		if m.Title != "" {
			p.Title = m.Title
		}
		if m.Icon != "" {
			p.Icon = m.Icon
		}
	}
	if m.Subtitle != "" {
		p.Subtitle = m.Subtitle
	}
	if m.Size != "" && p.DashboardSize == "" {
		p.DashboardSize = m.Size
	}
	if m.Width >= 200 {
		p.Width = m.Width
	}
	if m.Height >= 120 {
		p.Height = m.Height
	}
}

var metaCache = struct {
	sync.Mutex
	m map[string]metaResult // by dir + id + source fingerprint
}{m: map[string]metaResult{}}

type metaResult struct {
	m  widgetMeta
	ok bool
}

// widgetMetaOf evaluates a widget's top-level code once per code (cached by its fingerprint)
// for its meta: a widget whose top level hangs costs the guard's timeout once, not on every
// look. Its vault grant is never taken from here (staticVault).
func widgetMetaOf(dir, id, src string) (widgetMeta, bool) {
	key := dir + "\x00" + id + "\x00" + sourceFingerprint(src)
	metaCache.Lock()
	if r, ok := metaCache.m[key]; ok {
		metaCache.Unlock()
		return r.m, r.ok
	}
	metaCache.Unlock()
	var r metaResult
	if c := compileWidget(dir, id+WidgetExt, src); c.Err == nil {
		if l, err := loadWidgetLogic(id, c.Code, nil); err == nil {
			r = metaResult{m: l.meta(), ok: true}
			l.close()
		}
	}
	metaCache.Lock()
	if len(metaCache.m) > 300 {
		metaCache.m = map[string]metaResult{}
	}
	metaCache.m[key] = r
	metaCache.Unlock()
	return r.m, r.ok
}

// migration remembers the commands of converted panels, so that what the user allowed
// stays allowed in the widget (loadApprovals): id → [old fingerprint, new fingerprint].
var migration = struct {
	sync.Mutex
	fps map[string][2]string
}{fps: map[string][2]string{}}

// LoadPanels reads the widgets and modules of dir, converting panels of the format
// before; a new installation gets the built-in modules and the starter widgets.
func LoadPanels(dir string) ([]*PanelSpec, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	_, statErr := os.Stat(stateDir(dir))
	fresh := errors.Is(statErr, fs.ErrNotExist)
	if err := os.MkdirAll(stateDir(dir), 0o755); err != nil {
		return nil, err
	}
	if migrateLegacyPanels(dir) > 0 {
		fresh = false
	}

	states := map[string]*PanelSpec{}
	if entries, err := os.ReadDir(stateDir(dir)); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(stateDir(dir), e.Name()))
			if err != nil {
				continue
			}
			var p PanelSpec
			if json.Unmarshal(raw, &p) == nil {
				p.ID = strings.TrimSuffix(e.Name(), ".json")
				states[p.ID] = &p
			}
		}
	}

	var panels []*PanelSpec
	sources := readWidgetSources(dir)
	for _, id := range sortedKeys(sources) {
		p := states[id]
		if p == nil {
			p = newWidgetSpec(id)
		}
		delete(states, id)
		p.ID = id
		p.Type = PanelTypeJSX
		p.Source = sources[id]
		applyStaticMeta(dir, p)
		p.Normalize()
		panels = append(panels, p)
	}
	seen := map[string]bool{}
	for _, p := range panels {
		seen[p.ID] = true
	}
	for id, p := range states {
		if p.Type == PanelTypeJSX || p.BuiltinKind == "" {
			_ = os.Remove(filepath.Join(stateDir(dir), id+".json")) // its file was deleted
			continue
		}
		p.Normalize()
		panels = append(panels, p)
		seen[id] = true
	}
	for _, bp := range BuiltinSystemPanels() {
		if !seen[bp.ID] {
			_ = SavePanel(dir, bp)
			panels = append(panels, bp)
		}
	}
	if fresh && len(sources) == 0 {
		for _, name := range activeStarterWidgets() {
			if p := templateSpec(name); p != nil {
				if !isMobile() {
					p.PinnedFloating = true // on the desktop
				}
				_ = SavePanel(dir, p)
				panels = append(panels, p)
			}
		}
	}
	sort.SliceStable(panels, func(i, j int) bool { return panels[i].ID < panels[j].ID })
	return panels, nil
}

// newWidgetSpec is a widget file OmaCove has not seen: on the dashboard, nowhere else,
// until the user switches it on.
func newWidgetSpec(id string) *PanelSpec {
	return &PanelSpec{ID: id, Title: humanizeID(id), Type: PanelTypeJSX, Kind: "widget", Status: "info"}
}

// SavePanel writes a widget's code to <id>.jsx (when it changed) and what OmaCove keeps
// about it, or a module's settings, to .omacove/<id>.json.
func SavePanel(dir string, p *PanelSpec) error {
	p.Normalize()
	if err := os.MkdirAll(stateDir(dir), 0o755); err != nil {
		return err
	}
	if p.Type == PanelTypeJSX && strings.TrimSpace(p.Source) != "" {
		path := filepath.Join(dir, p.ID+WidgetExt)
		cur, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(cur, []byte(p.Source)) {
			if err := writeFileAtomicMode(path, []byte(p.Source), 0o644); err != nil {
				return err
			}
			noteOwnWrite(path, []byte(p.Source)) // the folder watch then knows this change is OmaCove's own
		}
	}
	st := *p
	st.Source = ""
	st.LastCommandOut = ""
	if st.Type == PanelTypeJSX {
		st.Command, st.HTML, st.Metrics, st.Rows, st.Actions = "", "", nil, nil, nil
		for i := range st.PromptHistory {
			if st.PromptHistory[i].Snapshot != nil {
				snap := *st.PromptHistory[i].Snapshot
				st.PromptHistory[i].Snapshot = &snap
			}
		}
	}
	data, err := json.MarshalIndent(&st, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(stateDir(dir), p.ID+".json")
	if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, data) {
		return nil
	}
	return writeFileAtomicMode(path, data, 0o644)
}

// DeletePanel removes a widget's file and what OmaCove kept about it.
func DeletePanel(dir, id string) error {
	err := os.Remove(filepath.Join(dir, id+WidgetExt))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if e := os.Remove(filepath.Join(stateDir(dir), id+".json")); e != nil && !errors.Is(e, fs.ErrNotExist) && err == nil {
		err = e
	}
	return err
}

// ---- converting the panels of before ----

// migrateLegacyPanels converts the <id>.json panels in dir and returns how many it did.
func migrateLegacyPanels(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		src := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(src)
		if err != nil {
			continue
		}
		var p PanelSpec
		if err := json.Unmarshal(raw, &p); err != nil || (p.Title == "" && p.BuiltinKind == "" && p.Command == "") {
			continue // not a panel (an agent's own JSON file, say)
		}
		p.ID = strings.TrimSuffix(e.Name(), ".json")
		oldFP := commandFingerprint(&p)
		if p.BuiltinKind == "" && p.Type != PanelTypeJSX {
			if err := convertLegacyPanel(dir, &p); err != nil {
				logf("migrate", "%s: not converted: %v", p.ID, err)
				continue
			}
			migration.Lock()
			migration.fps[p.ID] = [2]string{oldFP, sourceFingerprint(p.Source)}
			migration.Unlock()
		}
		if err := SavePanel(dir, &p); err != nil {
			logf("migrate", "%s: not saved: %v", p.ID, err)
			continue
		}
		done := filepath.Join(stateDir(dir), "migrated")
		_ = os.MkdirAll(done, 0o755)
		if err := os.Rename(src, filepath.Join(done, e.Name())); err != nil {
			logf("migrate", "%s: original not moved: %v", p.ID, err)
		}
		logf("migrate", "%s: converted to %s", e.Name(), p.ID+WidgetExt)
		n++
	}
	return n
}

// convertLegacyPanel turns p (a native or HTML panel) into a widget with the same
// command, look and menu bar text.
func convertLegacyPanel(dir string, p *PanelSpec) error {
	if _, err := os.Stat(filepath.Join(dir, p.ID+WidgetExt)); err == nil {
		b, err := os.ReadFile(filepath.Join(dir, p.ID+WidgetExt))
		if err != nil {
			return err
		}
		p.Source = string(b) // converted before; keep that one
	} else {
		p.Source = legacyPanelToJSX(p)
	}
	p.Type = PanelTypeJSX
	p.Kind = "widget"
	return nil
}

func jsLiteral(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return strings.TrimSpace(buf.String())
}

// legacyPanelToJSX writes the widget of a panel of the format before.
func legacyPanelToJSX(p *PanelSpec) string {
	base := map[string]any{
		"title": p.Title, "icon": p.Icon, "subtitle": p.Subtitle, "badge_text": p.BadgeText, "status": p.Status,
		"metrics": p.Metrics, "rows": p.Rows, "actions": p.Actions,
	}
	meta := map[string]any{"title": p.Title, "icon": p.Icon, "subtitle": p.Subtitle, "width": p.Width, "height": p.Height}
	refresh := p.RefreshSeconds
	if refresh <= 0 {
		refresh = 30
	}
	var b strings.Builder
	fmt.Fprintf(&b, "// %s – converted by OmaCove %s from the panel %s.json (the original is in .omacove/migrated/).\n",
		p.Title, appVersion(), p.ID)
	b.WriteString("// It shows what the command prints: a JSON object with badge_text, status, metrics, rows\n")
	b.WriteString("// (or KEY=VALUE lines), drawn by OmaCove's Panel component. Change it freely.\n")
	if p.Type == PanelTypeHTML {
		b.WriteString("import { HTMLFrame, panelState } from \"omacove\"\n\n")
	} else {
		b.WriteString("import { Panel, panelState } from \"omacove\"\n\n")
	}
	fmt.Fprintf(&b, "export const meta = %s\n\n", jsLiteral(meta))
	if c := strings.TrimSpace(p.Command); c != "" {
		fmt.Fprintf(&b, "export const command = %s\n\n", jsLiteral(c))
	}
	fmt.Fprintf(&b, "export const refreshFrequency = %d\n\n", refresh*1000)
	fmt.Fprintf(&b, "const base = %s\n\n", jsLiteral(base))
	b.WriteString("const panel = (state) => panelState(base, state.output)\n\n")
	b.WriteString("export const menubar = (state) => `${meta.icon} ${panel(state).badge_text || meta.title}`\n\n")
	b.WriteString("export const status = (state) =>\n  state.error && !String(state.output || \"\").trim() ? \"crit\" : panel(state).status || \"ok\"\n\n")
	if p.Type == PanelTypeHTML {
		doc := p.HTML
		if strings.TrimSpace(doc) == "" {
			doc = synthesizeHTMLForPanel(p)
		}
		fmt.Fprintf(&b, "const html = %s\n\n", jsLiteral(doc))
		h := p.Height
		if h < 200 {
			h = 340
		}
		fmt.Fprintf(&b, "export const render = (state) => <HTMLFrame html={html} data={panel(state)} height={%d} />\n", h-40)
	} else {
		b.WriteString("export const render = (state) => <Panel {...panel(state)} />\n")
	}
	return b.String()
}

// migratedFingerprint tells loadApprovals what a converted panel's approval becomes.
func migratedFingerprint(id string) (old, new string, ok bool) {
	migration.Lock()
	defer migration.Unlock()
	f, ok := migration.fps[id]
	return f[0], f[1], ok
}

// writeFileAtomicMode replaces path with data through a temporary file in the same folder
// (a hidden name the folder watch ignores) and a rename: a crash or a full disk in the
// middle leaves the old file whole, never half a widget.
func writeFileAtomicMode(path string, data []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, perm)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
