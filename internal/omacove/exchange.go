package omacove

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Exchange with omalauncher (docs/EXCHANGE.md): a "data widget" is a widget whose command prints
// the omacove-data/1 JSON (status, badge, metrics, rows, actions) and whose meta opts in with
// `data: "omacove-data/1"`. Such a widget exports to an OWL file built from one generic template
// that draws that JSON, and an OWL file made from the template imports back as a JSX widget.
// Everything is read from the source text, never by running it (like meta.vault): an export
// loads no widget code and runs no command, and an import only writes a file, which OmaCove asks
// about like any new widget. Vault variables travel as names, never as values.

const exchangeVersion = "omacove-data/1"

// exchangeAction is a button of the exported widget (meta.actions).
type exchangeAction struct {
	ID       string // the key of its label in strings
	Label    string // English
	Command  string // or URL
	URL      string // https only
	Terminal bool   // OWL opens the command in a terminal (terminal()) instead of running it (run())
}

// exchangeWidget is what both formats carry.
type exchangeWidget struct {
	ID       string
	Title    string
	Subtitle string
	Icon     string
	Size     string // small, medium, tall, wide
	Command  string // dedented, without leading/trailing blank lines
	Refresh  int    // seconds
	Vault    []string
	Strings  map[string]map[string]string // language (not en) -> key -> text
	Actions  []exchangeAction
}

var (
	exchangeIDRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	exchangeKeyRe  = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]{0,31}$`)
	exchangeLangRe = regexp.MustCompile(`^[a-z]{2,3}$`)
	jsNumberRe     = regexp.MustCompile(`^-?[0-9][0-9_]*(\.[0-9]+)?([eE][+-]?[0-9]+)?`)
)

// The strings every exported widget has; action ids may not take these names.
var exchangeBaseKeys = []string{"title", "subtitle", "loading", "refresh"}

// OWL tile sizes (grid cells) for meta.size, both ways. Template 2 draws medium at 6x3 (a header,
// two rows of metrics, a few rows and the buttons fit); template 1 drew it at 6x4.
var exchangeSizes = map[string]string{"small": "3x2", "wide": "6x2", "tall": "3x4", "medium": "6x3"}
var exchangeSizesV1 = map[string]string{"small": "3x2", "wide": "6x2", "tall": "3x4", "medium": "6x4"}

// owlTemplate is the version of the OWL layout the exporter writes (the JSON contract stays
// omacove-data/1). The importer reads this one and template 1 (marked without a number).
const owlTemplate = 2

// German texts for the base keys when meta.strings.de leaves them out (an action's label, the
// title and the subtitle stay English: a name reads fine in both).
var owlGermanDefaults = map[string]string{"loading": "…", "refresh": "Aktualisieren"}

// errNotExchange: the widget didn't opt in.
var errNotExchange = errors.New("not a data widget: only widgets with data: \"" + exchangeVersion + "\" in meta export to OWL " +
	"(their command prints the exchange JSON, see docs/EXCHANGE.md); a free render() has no OWL equivalent")

// ---- reading literals from a widget's source (no code runs) ----

type jsDynamic struct{} // a value that isn't a literal

type jsLit struct {
	src  []rune
	toks []jsTok
}

func (p *jsLit) is(i int, text string) bool {
	return i < len(p.toks) && p.toks[i].kind == 'p' && p.toks[i].text == text
}

// skip returns the index of the ',', ';' or closing bracket that ends the expression at i.
func (p *jsLit) skip(i int) int {
	depth := 0
	for ; i < len(p.toks); i++ {
		t := p.toks[i]
		if t.kind != 'p' {
			continue
		}
		switch t.text {
		case "{", "[", "(":
			depth++
		case "}", "]", ")":
			if depth == 0 {
				return i
			}
			depth--
		case ",", ";":
			if depth == 0 {
				return i
			}
		}
	}
	return i
}

// value reads the literal at i: a string, number, bool, nil, []any, map[string]any – or
// jsDynamic{} for anything else. It returns the index after it.
func (p *jsLit) value(i int) (any, int) {
	if i >= len(p.toks) {
		return jsDynamic{}, i
	}
	t := p.toks[i]
	switch {
	case t.kind == 's':
		return t.text, i + 1
	case t.kind == 'i' && (t.text == "true" || t.text == "false"):
		return t.text == "true", i + 1
	case t.kind == 'i' && t.text == "null":
		return nil, i + 1
	case t.kind == 'n' && (t.text == "-" || (t.text >= "0" && t.text <= "9")):
		m := jsNumberRe.FindString(string(p.src[t.pos:min(len(p.src), t.pos+64)]))
		f, err := strconv.ParseFloat(strings.ReplaceAll(m, "_", ""), 64)
		if m == "" || err != nil {
			return jsDynamic{}, p.skip(i)
		}
		end := t.pos + len([]rune(m))
		j := i
		for j < len(p.toks) && p.toks[j].pos < end {
			j++
		}
		return f, j
	case p.is(i, "["):
		var list []any
		j := i + 1
		for !p.is(j, "]") {
			if j >= len(p.toks) {
				return jsDynamic{}, j
			}
			v, k := p.value(j)
			if _, dyn := v.(jsDynamic); dyn || !(p.is(k, ",") || p.is(k, "]")) {
				return jsDynamic{}, p.skip(p.skip(k) + 1)
			}
			list = append(list, v)
			j = k
			if p.is(j, ",") {
				j++
			}
		}
		return list, j + 1
	case p.is(i, "{"):
		obj := map[string]any{}
		j := i + 1
		for !p.is(j, "}") {
			if j >= len(p.toks) {
				return jsDynamic{}, j
			}
			k := p.toks[j]
			if (k.kind != 'i' && k.kind != 's') || !p.is(j+1, ":") {
				// shorthand, spread, method, computed key: the object isn't a plain literal
				return jsDynamic{}, p.skipClose(i)
			}
			v, n := p.value(j + 2)
			if !(p.is(n, ",") || p.is(n, "}")) {
				v, n = jsDynamic{}, p.skip(n)
			}
			obj[k.text] = v // the last one counts, as in JavaScript
			j = n
			if p.is(j, ",") {
				j++
			}
		}
		return obj, j + 1
	}
	return jsDynamic{}, p.skip(i)
}

// skipClose returns the index after the bracket that closes the one at i.
func (p *jsLit) skipClose(i int) int {
	depth := 0
	for ; i < len(p.toks); i++ {
		if p.toks[i].kind != 'p' {
			continue
		}
		switch p.toks[i].text {
		case "{", "[", "(":
			depth++
		case "}", "]", ")":
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return i
}

// export finds `export const <name> = …` at the top level and returns its literal value;
// found is false without one.
func (p *jsLit) export(name string) (v any, found bool) {
	depth := 0
	for i := 0; i < len(p.toks); i++ {
		t := p.toks[i]
		if t.kind == 'p' {
			switch t.text {
			case "{", "[", "(":
				depth++
			case "}", "]", ")":
				depth--
			}
		}
		if depth != 0 || t.kind != 'i' || t.text != "export" || i+3 >= len(p.toks) {
			continue
		}
		if d := p.toks[i+1].text; d != "const" && d != "let" && d != "var" {
			if d == "function" && p.toks[i+2].text == name {
				return jsDynamic{}, true
			}
			continue
		}
		if p.toks[i+2].text != name || !p.is(i+3, "=") {
			continue
		}
		v, j := p.value(i + 4)
		// the statement must end here: `;`, the next statement, or the end
		if j < len(p.toks) && !p.is(j, ";") && p.toks[j].kind != 'i' {
			return jsDynamic{}, true
		}
		return v, true
	}
	return nil, false
}

// ---- JSX → exchangeWidget ----

func litString(m map[string]any, key, what string) (string, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s.%s must be a plain string (no ${…}, no expression)", what, key)
	}
	return s, nil
}

// readExchangeJSX reads a data widget's exchange fields from its source.
func readExchangeJSX(id, src string) (*exchangeWidget, error) {
	if !exchangeIDRe.MatchString(id) {
		return nil, fmt.Errorf("the widget id %q can't name an OWL widget: use letters, digits, - and _", id)
	}
	p := &jsLit{src: []rune(src), toks: lexJS(src)}
	mv, found := p.export("meta")
	if !found {
		return nil, errNotExchange
	}
	meta, ok := mv.(map[string]any)
	if !ok {
		return nil, errors.New("meta must be an object literal (read from the text, never run) to export")
	}
	data, ok := meta["data"]
	if !ok {
		return nil, errNotExchange
	}
	if d, isStr := data.(string); !isStr {
		return nil, errors.New("meta.data must be the plain string \"" + exchangeVersion + "\"")
	} else if d != exchangeVersion {
		return nil, fmt.Errorf("meta.data is %q; this OmaCove exchanges only %q", d, exchangeVersion)
	}
	w := &exchangeWidget{ID: id, Strings: map[string]map[string]string{}}
	var err error
	for key, dst := range map[string]*string{"title": &w.Title, "subtitle": &w.Subtitle, "icon": &w.Icon, "size": &w.Size} {
		if *dst, err = litString(meta, key, "meta"); err != nil {
			return nil, err
		}
	}
	if w.Title == "" {
		w.Title = humanizeID(id)
	}
	if w.Size != "" && exchangeSizes[w.Size] == "" {
		return nil, fmt.Errorf("meta.size %q has no OWL tile size (small, medium, tall or wide)", w.Size)
	}
	vd := parseStaticVault(src)
	if vd.Dynamic {
		return nil, errors.New("meta.vault must be a literal list of names to export")
	}
	w.Vault = vd.Vars

	if av, ok := meta["actions"]; ok && av != nil {
		list, ok := av.([]any)
		if !ok {
			return nil, errors.New("meta.actions must be a literal list")
		}
		for n, item := range list {
			a, err := readExchangeAction(item, n)
			if err != nil {
				return nil, err
			}
			w.Actions = append(w.Actions, a)
		}
	}
	if sv, ok := meta["strings"]; ok && sv != nil {
		langs, ok := sv.(map[string]any)
		if !ok {
			return nil, errors.New("meta.strings must be an object literal: { de: { title: \"…\" } }")
		}
		for lang, set := range langs {
			if lang == "en" {
				return nil, errors.New("meta.strings.en: English comes from meta.title, meta.subtitle and the actions' labels")
			}
			if !exchangeLangRe.MatchString(lang) {
				return nil, fmt.Errorf("meta.strings: %q is not a language code (de, fr, pt …)", lang)
			}
			m, ok := set.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("meta.strings.%s must be an object literal", lang)
			}
			w.Strings[lang] = map[string]string{}
			for key := range m {
				if !w.hasKey(key) {
					return nil, fmt.Errorf("meta.strings.%s.%s: not a text of this widget (%s)", lang, key, strings.Join(w.keys(), ", "))
				}
				s, err := litString(m, key, "meta.strings."+lang)
				if err != nil {
					return nil, err
				}
				w.Strings[lang][key] = s
			}
		}
	}

	cv, found := p.export("command")
	cmd, ok := cv.(string)
	if !found || !ok {
		return nil, errors.New("command must be a literal string (a shell command without ${…}); a command function or run() can't be exported")
	}
	if w.Command = normalizeCommand(cmd); w.Command == "" {
		return nil, errors.New("command is empty")
	}
	rv, found := p.export("refreshFrequency")
	ms, ok := rv.(float64)
	if !found || !ok || ms < 1000 {
		return nil, errors.New("refreshFrequency must be a number of milliseconds, 1000 or more")
	}
	w.Refresh = int(math.Ceil(ms / 1000))
	if err := w.check(); err != nil {
		return nil, err
	}
	return w, nil
}

func readExchangeAction(item any, n int) (exchangeAction, error) {
	what := fmt.Sprintf("meta.actions[%d]", n)
	m, ok := item.(map[string]any)
	if !ok {
		return exchangeAction{}, errors.New(what + " must be an object literal")
	}
	var a exchangeAction
	for key, dst := range map[string]*string{"id": &a.ID, "label": &a.Label, "command": &a.Command, "url": &a.URL} {
		s, err := litString(m, key, what)
		if err != nil {
			return a, err
		}
		*dst = s
	}
	if t, ok := m["terminal"]; ok {
		b, isBool := t.(bool)
		if !isBool {
			return a, errors.New(what + ".terminal must be true or false")
		}
		a.Terminal = b
	}
	for key := range m {
		switch key {
		case "id", "label", "command", "url", "terminal":
		default:
			return a, fmt.Errorf("%s.%s: unknown (id, label, command or url, terminal)", what, key)
		}
	}
	return a, nil
}

func (w *exchangeWidget) keys() []string {
	k := append([]string{}, exchangeBaseKeys...)
	for _, a := range w.Actions {
		k = append(k, a.ID)
	}
	return k
}

func (w *exchangeWidget) hasKey(key string) bool {
	for _, k := range w.keys() {
		if k == key {
			return true
		}
	}
	return false
}

// check holds what both directions need for a valid OWL file and a safe JSX file.
func (w *exchangeWidget) check() error {
	if !exchangeIDRe.MatchString(w.ID) {
		return fmt.Errorf("the widget id %q: use letters, digits, - and _", w.ID)
	}
	if strings.Contains(w.Command, `"""`) {
		return errors.New(`the command contains """, which ends OWL's multi-line string`)
	}
	if err := exchangeText(w.Command, "the command", true); err != nil {
		return err
	}
	if w.Refresh < 1 || w.Refresh > 24*3600 {
		return errors.New("the refresh interval must be between 1 second and 1 day")
	}
	for _, t := range []string{w.Title, w.Subtitle, w.Icon} {
		if _, err := owlText(t); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for n, a := range w.Actions {
		what := fmt.Sprintf("action %d", n+1)
		if !exchangeKeyRe.MatchString(a.ID) {
			return fmt.Errorf("%s: id %q must be a short name like monitor or open_inbox", what, a.ID)
		}
		for _, b := range exchangeBaseKeys {
			if a.ID == b {
				return fmt.Errorf("%s: the id %q is taken by the widget's own texts", what, a.ID)
			}
		}
		if seen[a.ID] {
			return fmt.Errorf("%s: the id %q is used twice", what, a.ID)
		}
		seen[a.ID] = true
		if a.Label == "" {
			return fmt.Errorf("%s (%s) needs a label", what, a.ID)
		}
		if _, err := owlText(a.Label); err != nil {
			return err
		}
		if (a.Command == "") == (a.URL == "") {
			return fmt.Errorf("%s (%s) needs either a command or a url", what, a.ID)
		}
		if a.URL != "" && (!strings.HasPrefix(a.URL, "https://") || strings.ContainsAny(a.URL, " \n'\"`")) {
			return fmt.Errorf("%s (%s): the url must be a plain https:// address", what, a.ID)
		}
		if a.URL != "" && a.Terminal {
			return fmt.Errorf("%s (%s): terminal goes with a command, not a url", what, a.ID)
		}
		if strings.Contains(a.Command, `"""`) || exchangeText(a.Command, "", false) != nil || exchangeText(a.URL, "", false) != nil {
			return fmt.Errorf("%s (%s): the command must be one line without \"\"\" or control characters", what, a.ID)
		}
	}
	for lang, set := range w.Strings {
		if !exchangeLangRe.MatchString(lang) || lang == "en" {
			return fmt.Errorf("strings: %q is not a language besides en", lang)
		}
		for key, s := range set {
			if !w.hasKey(key) {
				return fmt.Errorf("strings.%s.%s: not a text of this widget", lang, key)
			}
			if _, err := owlText(s); err != nil {
				return err
			}
		}
	}
	for _, v := range w.Vault {
		if NormalizeEnvVarName(v) != v {
			return fmt.Errorf("vault: %q is not a variable name", v)
		}
	}
	return nil
}

// normalizeCommand drops leading and trailing blank lines and the common indent (as OWL's """
// does), so a command reads the same on both sides.
func normalizeCommand(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	indent := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " \t"))
		if indent < 0 || n < indent {
			indent = n
		}
	}
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			lines[i] = ""
		} else {
			lines[i] = strings.TrimRight(l[indent:], " \t")
		}
	}
	return strings.Join(lines, "\n")
}

// ---- exchangeWidget → OWL ----

// hiddenRune is a character that ends a line somewhere (CR, LF, VT, FF, NEL, U+2028, U+2029 –
// the last two end a // comment in JavaScript), is otherwise a control character, or reorders
// or hides text in an editor (bidi controls, BOM). None of them belongs in an exchanged text: a
// reviewer wouldn't see what it does.
func hiddenRune(r rune) bool {
	switch {
	case unicode.IsControl(r): // C0, DEL, C1 (with U+0085 NEL)
		return true
	case r == '\u2028' || r == '\u2029': // line and paragraph separator
		return true
	case r >= '\u202a' && r <= '\u202e', r >= '\u2066' && r <= '\u2069', r == '\u200e', r == '\u200f', r == '\u061c':
		return true // bidi controls
	case r == '\ufeff' || r == utf8.RuneError:
		return true
	}
	return false
}

// exchangeText refuses hidden characters (hiddenRune) in s; multiLine allows \n and \t (the
// command). An empty what gives a short error for the caller to wrap.
func exchangeText(s, what string, multiLine bool) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("%s: not valid UTF-8", what)
	}
	for _, r := range s {
		if multiLine && (r == '\n' || r == '\t') {
			continue
		}
		if hiddenRune(r) {
			if what == "" {
				return errors.New("hidden character")
			}
			if multiLine {
				return fmt.Errorf("%s contains the control or line-separator character U+%04X (only newlines and tabs may be in it)", what, r)
			}
			return fmt.Errorf("%s: texts must be one line without control or line-separator characters (U+%04X)", what, r)
		}
	}
	return nil
}

// owlText quotes a one-line text for OWL: "…" when nothing in it is special there, else '…'
// (taken as written).
func owlText(s string) (string, error) {
	if err := exchangeText(s, fmt.Sprintf("%+q", s), false); err != nil {
		return "", err
	}
	switch {
	case !strings.ContainsAny(s, "\"$\\"):
		return `"` + s + `"`, nil
	case !strings.Contains(s, "'"):
		return "'" + s + "'", nil
	}
	return "", fmt.Errorf("%q: a text can't hold both ' and one of \" $ \\ (OWL has no escape for that)", s)
}

func mustOWLText(s string) string {
	q, err := owlText(s)
	if err != nil {
		panic(err) // check() ran before
	}
	return q
}

// owlCommand quotes a one-line command for run() or terminal(): '…' (taken as written), or """…""".
func owlCommand(s string) string {
	if !strings.Contains(s, "'") {
		return "'" + s + "'"
	}
	return `"""` + s + `"""`
}

func (w *exchangeWidget) stringsLine(lang string, set map[string]string) string {
	var parts []string
	for _, k := range w.keys() {
		if v, ok := set[k]; ok {
			parts = append(parts, k+": "+mustOWLText(v))
		}
	}
	return "    " + lang + " { " + strings.Join(parts, "; ") + " }\n"
}

func (w *exchangeWidget) english() map[string]string {
	en := map[string]string{"title": w.Title, "subtitle": w.Subtitle, "loading": "…", "refresh": "Refresh"}
	for _, a := range w.Actions {
		en[a.ID] = a.Label
	}
	return en
}

// fallback is the text a language set shows for key when the widget doesn't translate it.
func (w *exchangeWidget) fallback(lang, key string, en map[string]string) string {
	if lang == "de" {
		if v, ok := owlGermanDefaults[key]; ok {
			return v
		}
	}
	return en[key]
}

// fullSets is every language set with every key (template 2 writes them whole, so omalauncher
// never falls back to English with a warning); de is always there.
func (w *exchangeWidget) fullSets() map[string]map[string]string {
	en := w.english()
	out := map[string]map[string]string{"de": {}}
	for l := range w.Strings {
		out[l] = map[string]string{}
	}
	for l, set := range out {
		for _, k := range w.keys() {
			if v, ok := w.Strings[l][k]; ok {
				set[k] = v
			} else {
				set[k] = w.fallback(l, k, en)
			}
		}
	}
	return out
}

// trimSets drops what fullSets filled in, so an import gives back the widget's own translations.
func (w *exchangeWidget) trimSets() {
	en := w.english()
	for l, set := range w.Strings {
		for k, v := range set {
			if v == w.fallback(l, k, en) {
				delete(set, k)
			}
		}
		if len(set) == 0 {
			delete(w.Strings, l)
		}
	}
}

// renderOWL writes the generic OWL template for w (w.check() must have passed).
func renderOWL(w *exchangeWidget) string { return renderOWLTemplate(w, owlTemplate) }

// renderOWLTemplate writes template version v (1 is only rendered to compare an older file).
func renderOWLTemplate(w *exchangeWidget, v int) string {
	var b strings.Builder
	sizes, sets, head := exchangeSizes, w.fullSets(), owlBodyHead
	marker := fmt.Sprintf("%s, template %d", exchangeVersion, v)
	if v == 1 {
		sizes, sets, marker, head = exchangeSizesV1, w.Strings, exchangeVersion, owlBodyHeadV1
	}
	size := sizes[w.Size]
	if size == "" {
		size = sizes["medium"]
	}
	desc := w.Subtitle
	if desc == "" {
		desc = w.Title
	}
	fmt.Fprintf(&b, "widget %q {\n", w.ID)
	b.WriteString("  // " + marker + ": made by `omacove export --owl` from " + w.ID + WidgetExt + " (OmaCove), see docs/EXCHANGE.md.\n")
	b.WriteString("  // The command prints the exchange JSON (status, badge, metrics, rows, actions); the layout below draws it.\n")
	b.WriteString("  // Change the JSX and export again; `omacove import --owl` reads this file back.\n")
	if len(w.Vault) > 0 {
		b.WriteString("  // vault: " + strings.Join(w.Vault, ", ") + "\n")
		b.WriteString("  // (names only: OWL secrets don't reach cmd(), so set these in the Linux environment)\n")
	}
	b.WriteString("  meta { owl: 16; description: " + mustOWLText(desc) + " }\n")
	b.WriteString("  size: " + size + "\n")
	b.WriteString("  minSize: 3x2\n\n")
	b.WriteString("  strings {\n")
	b.WriteString(w.stringsLine("en", w.english()))
	langs := make([]string, 0, len(sets))
	for l := range sets {
		langs = append(langs, l)
	}
	sort.Strings(langs)
	for _, l := range langs {
		if len(sets[l]) > 0 {
			b.WriteString(w.stringsLine(l, sets[l]))
		}
	}
	b.WriteString("  }\n\n")
	b.WriteString("  source d = cmd(\"\"\"\n")
	for _, l := range strings.Split(w.Command, "\n") {
		if l != "" {
			b.WriteString("    " + l)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "  \"\"\") every %s json\n\n", owlDuration(w.Refresh))
	b.WriteString("  let glyph = " + mustOWLText(w.Icon) + "\n")
	b.WriteString(head)
	for _, a := range w.Actions {
		var call string
		switch {
		case a.URL != "":
			call = "url(" + mustOWLText(a.URL) + ")"
		case a.Terminal:
			call = "terminal(" + owlCommand(a.Command) + ")"
		default:
			call = "run(" + owlCommand(a.Command) + ")"
		}
		b.WriteString("      Button { text: str." + a.ID + "; onTap: " + call + " }\n")
	}
	b.WriteString(owlBodyTail)
	return b.String()
}

func owlDuration(sec int) string {
	switch {
	case sec%3600 == 0:
		return strconv.Itoa(sec/3600) + "h"
	case sec%60 == 0:
		return strconv.Itoa(sec/60) + "m"
	}
	return strconv.Itoa(sec) + "s"
}

// The fixed part of the template: it draws any omacove-data/1 JSON. Status colours are the
// theme's: ok green, warn yellow, crit red, info (or none) neutral. A warn or crit badge is
// also filled, so it stands out in themes whose red and yellow are close to green.
const owlBodyHead = `  let level = d.status ?? "info"
  let alert = level == "crit" || level == "warn"
  let tone = level == "crit" ? red : level == "warn" ? yellow : level == "ok" ? green : foreground
  let metrics = d.metrics ?? []
  let rows = d.rows ?? []
  let links = filter(d.actions ?? [], a => startsWith(a.url ?? "", "https://"))

  Column {
    gap: 8
    Row {
      gap: 8
      align: center
      Text { text: glyph; fontSize: 18 }
      Column {
        weight: 1
        gap: 0
        Text { text: str.title; bold: true; maxLines: 1 }
        Text { text: str.subtitle; style: small; color: muted; maxLines: 1 }
      }
      Text { text: d.badge ?? str.loading; style: small; bold: alert; maxLines: 1; color: alert ? background : tone; background: alert ? tone : transparent; radius: 4; padding: [6, 2] }
    }
    Grid {
      columns: 2
      gap: 8
      for m in metrics {
        Column {
          gap: 2
          Text { text: m.label; style: label; color: muted; maxLines: 1 }
          Row {
            gap: 4
            Text { text: m.value; style: title; color: m.status == "crit" ? red : m.status == "warn" ? yellow : m.status == "ok" ? green : foreground }
            Text { text: m.unit ?? ""; style: small; color: muted }
          }
          if m.progress != null {
            Progress { value: m.progress; color: m.status == "crit" ? red : m.status == "warn" ? yellow : m.status == "ok" ? green : dark_foreground }
          }
        }
      }
    }
    Column {
      gap: 4
      weight: 1
      for r in rows {
        Row {
          gap: 8
          onTap: { if startsWith(r.url ?? "", "https://") { url(r.url) } }
          Text { text: "●"; fontSize: 10; color: r.status == "crit" ? red : r.status == "warn" ? yellow : r.status == "ok" ? green : dark_foreground }
          Text { text: r.title; style: small; maxLines: 1; weight: 1 }
          Text { text: r.detail ?? ""; style: small; color: muted; maxLines: 1 }
        }
      }
    }
    Row {
      gap: 8
      wrap: true
`

// owlBodyHeadV1 is template 1's fixed part, kept so files exported before template 2 still import.
const owlBodyHeadV1 = `  let level = d.status ?? "info"
  let metrics = d.metrics ?? []
  let rows = d.rows ?? []
  let links = filter(d.actions ?? [], a => startsWith(a.url ?? "", "https://"))

  Column {
    gap: 8
    Row {
      gap: 8
      align: center
      Text { text: glyph; fontSize: 18 }
      Column {
        weight: 1
        gap: 0
        Text { text: str.title; bold: true; maxLines: 1 }
        Text { text: str.subtitle; style: small; color: muted; maxLines: 1 }
      }
      Text { text: d.badge ?? str.loading; style: small; maxLines: 1; color: level == "crit" ? red : level == "warn" ? yellow : level == "ok" ? green : blue }
    }
    Grid {
      columns: 2
      gap: 8
      for m in metrics {
        Column {
          gap: 2
          Text { text: m.label; style: label; color: muted; maxLines: 1 }
          Row {
            gap: 4
            Text { text: m.value; style: title }
            Text { text: m.unit ?? ""; style: small; color: muted }
          }
          if m.progress != null {
            Progress { value: m.progress; color: m.status == "crit" ? red : m.status == "warn" ? yellow : m.status == "info" ? blue : green }
          }
        }
      }
    }
    Column {
      gap: 4
      weight: 1
      for r in rows {
        Row {
          gap: 8
          onTap: { if startsWith(r.url ?? "", "https://") { url(r.url) } }
          Text { text: "●"; fontSize: 10; color: r.status == "crit" ? red : r.status == "warn" ? yellow : r.status == "ok" ? green : blue }
          Text { text: r.title; style: small; maxLines: 1; weight: 1 }
          Text { text: r.detail ?? ""; style: small; color: muted; maxLines: 1 }
        }
      }
    }
    Row {
      gap: 8
      wrap: true
`

const owlBodyTail = `      for a in links {
        Button { text: a.label ?? a.url; onTap: url(a.url) }
      }
      Button { text: str.refresh; onTap: refresh() }
    }
  }
}
`

// exportOWL turns a data widget's source into an OWL file.
func exportOWL(id, src string) (string, *exchangeWidget, error) {
	w, err := readExchangeJSX(id, src)
	if err != nil {
		return "", nil, err
	}
	return renderOWL(w), w, nil
}

// ---- OWL → exchangeWidget → JSX ----

var (
	owlWidgetRe  = regexp.MustCompile(`^widget "([^"]*)" \{$`)
	owlSizeRe    = regexp.MustCompile(`^size: ([0-9]+x[0-9]+)$`)
	owlSourceEnd = regexp.MustCompile(`^"""\) every ([0-9]+)(s|m|h) json$`)
	owlIconRe    = regexp.MustCompile(`^let glyph = (".*"|'.*')$`)
	owlButtonRe  = regexp.MustCompile(`^Button \{ text: str\.([a-z][a-zA-Z0-9_]*); onTap: (run|terminal|url)\((.*)\) \}$`)
	owlLangRe    = regexp.MustCompile(`^([a-z]{2,3}) \{ (.*) \}$`)
)

// errNotExchangeOWL: the OWL file isn't one of ours.
var errNotExchangeOWL = errors.New("not an exchange widget: only OWL files made by `omacove export --owl` (or following its template, " +
	"marked `// " + exchangeVersion + "`) import; other OWL layouts, android.* sources, state, canvas or http() have no OmaCove equivalent")

// owlUnquote reads "…" (without $ or \) or '…'.
func owlUnquote(s string) (string, bool) {
	if len(s) < 2 {
		return "", false
	}
	q := s[0]
	if (q != '"' && q != '\'') || s[len(s)-1] != q {
		return "", false
	}
	in := s[1 : len(s)-1]
	if strings.IndexByte(in, q) >= 0 || (q == '"' && strings.ContainsAny(in, "$\\")) {
		return "", false
	}
	return in, true
}

// owlStringSet reads `title: "…"; subtitle: '…'` (texts with ; in them are fine).
func owlStringSet(s string) (map[string]string, bool) {
	out := map[string]string{}
	for s != "" {
		k, rest, ok := strings.Cut(s, ": ")
		if !ok || !exchangeKeyRe.MatchString(k) || rest == "" {
			return nil, false
		}
		q := rest[0]
		end := strings.IndexByte(rest[1:], q)
		if end < 0 {
			return nil, false
		}
		v, ok := owlUnquote(rest[:end+2])
		if !ok {
			return nil, false
		}
		out[k] = v
		next := rest[end+2:]
		if next != "" && !strings.HasPrefix(next, "; ") {
			return nil, false
		}
		s = strings.TrimPrefix(next, "; ")
	}
	return out, true
}

// owlCanonical is a file's lines without comments and blank lines (outside the command) and
// indentation, with the command dedented: two files that only differ in those are the same.
func owlCanonical(text string) string {
	var out, cmd []string
	inCmd := false
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		if inCmd {
			if owlSourceEnd.MatchString(t) {
				out = append(out, normalizeCommand(strings.Join(cmd, "\n")), t)
				inCmd, cmd = false, nil
				continue
			}
			cmd = append(cmd, l)
			continue
		}
		if t == "" || strings.HasPrefix(t, "//") {
			continue
		}
		out = append(out, t)
		if t == `source d = cmd("""` {
			inCmd = true
		}
	}
	if inCmd {
		out = append(out, strings.Join(cmd, "\n"))
	}
	return strings.Join(out, "\n")
}

// parseExchangeOWL reads an OWL file made from the template. Whatever doesn't come out of the
// template exactly (a changed layout, another source, a trigger) is refused.
func parseExchangeOWL(text string) (*exchangeWidget, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	marked, version := false, 0
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if rest, ok := strings.CutPrefix(t, "// "+exchangeVersion); ok {
			if marked {
				continue
			}
			marked = true
			switch {
			case strings.HasPrefix(rest, ":"):
				version = 1
			case strings.HasPrefix(rest, fmt.Sprintf(", template %d:", owlTemplate)):
				version = owlTemplate
			default:
				return nil, fmt.Errorf("%q: an exchange template this OmaCove doesn't know (it reads templates 1 and %d)", t, owlTemplate)
			}
		} else if strings.HasPrefix(t, "// omacove-data/") {
			return nil, fmt.Errorf("this file uses %s; this OmaCove imports only %s", strings.Fields(t)[1], exchangeVersion)
		}
	}
	if !marked {
		return nil, errNotExchangeOWL
	}
	sizes := exchangeSizes
	if version == 1 {
		sizes = exchangeSizesV1
	}
	w := &exchangeWidget{Strings: map[string]map[string]string{}, Size: "medium"}
	var en map[string]string
	var cmd []string
	state := ""
	for _, l := range lines {
		t := strings.TrimSpace(l)
		switch state {
		case "cmd":
			if m := owlSourceEnd.FindStringSubmatch(t); m != nil {
				n, _ := strconv.Atoi(m[1])
				w.Refresh = n * map[string]int{"s": 1, "m": 60, "h": 3600}[m[2]]
				w.Command = normalizeCommand(strings.Join(cmd, "\n"))
				state = ""
			} else {
				cmd = append(cmd, l)
			}
			continue
		case "strings":
			if t == "}" {
				state = ""
				continue
			}
			m := owlLangRe.FindStringSubmatch(t)
			if m == nil {
				return nil, fmt.Errorf("strings: can't read %q", t)
			}
			set, ok := owlStringSet(m[2])
			if !ok {
				return nil, fmt.Errorf("strings: can't read %q", t)
			}
			if m[1] == "en" {
				en = set
			} else {
				w.Strings[m[1]] = set
			}
			continue
		}
		if m := owlWidgetRe.FindStringSubmatch(t); m != nil && w.ID == "" {
			w.ID = m[1]
		} else if v, ok := strings.CutPrefix(t, "// vault: "); ok {
			w.Vault = normalizeVarNames(strings.Split(v, ","))
		} else if m := owlSizeRe.FindStringSubmatch(t); m != nil {
			w.Size = ""
			for name, cells := range sizes {
				if cells == m[1] {
					w.Size = name
				}
			}
			if w.Size == "" {
				return nil, fmt.Errorf("size %s: the template's sizes are 3x2, 6x2, 3x4 and %s", m[1], sizes["medium"])
			}
		} else if t == "strings {" {
			state = "strings"
		} else if t == `source d = cmd("""` {
			state = "cmd"
		} else if m := owlIconRe.FindStringSubmatch(t); m != nil {
			w.Icon, _ = owlUnquote(m[1])
		} else if m := owlButtonRe.FindStringSubmatch(t); m != nil {
			a := exchangeAction{ID: m[1]}
			arg := m[3]
			switch m[2] {
			case "url":
				u, ok := owlUnquote(arg)
				if !ok {
					return nil, fmt.Errorf("button %s: can't read its url", a.ID)
				}
				a.URL = u
			default:
				c, ok := owlUnquote(arg)
				if !ok && strings.HasPrefix(arg, `"""`) && strings.HasSuffix(arg, `"""`) && len(arg) >= 6 {
					c, ok = arg[3:len(arg)-3], true
				}
				if !ok || (arg[0] == '"' && !strings.HasPrefix(arg, `"""`)) {
					return nil, fmt.Errorf("button %s: its command must be '…' or \"\"\"…\"\"\" (fixed text)", a.ID)
				}
				a.Command, a.Terminal = c, m[2] == "terminal"
			}
			w.Actions = append(w.Actions, a)
		}
	}
	if w.ID == "" {
		return nil, errors.New(`no widget "…" { line`)
	}
	if w.Command == "" {
		return nil, errors.New(`no source d = cmd("""…""") every … json – the template's command`)
	}
	if en == nil {
		return nil, errors.New("no strings { en { … } }")
	}
	w.Title, w.Subtitle = en["title"], en["subtitle"]
	for i := range w.Actions {
		w.Actions[i].Label = en[w.Actions[i].ID]
	}
	for lang, set := range w.Strings {
		if len(set) == 0 {
			delete(w.Strings, lang)
		}
	}
	if version >= 2 {
		w.trimSets()
	}
	if err := w.check(); err != nil {
		return nil, err
	}
	// The file must be the template with these values: anything else would be lost (or run
	// unseen) in OmaCove.
	for k, v := range en {
		if !w.hasKey(k) || (k == "loading" && v != "…") || (k == "refresh" && v != "Refresh") {
			return nil, fmt.Errorf("strings.en.%s: differs from the template", k)
		}
	}
	if owlCanonical(renderOWLTemplate(w, version)) != owlCanonical(text) {
		return nil, errors.New("the file differs from the exchange template (another layout, source, trigger or state): " +
			"only the template's values (texts, icon, size, command, interval, buttons) may change")
	}
	return w, nil
}

// jsString writes s as a JavaScript (and JSON) string literal: " and \ are escaped, and so is
// every hidden character (hiddenRune: controls, U+2028/U+2029, bidi controls) as \uXXXX, so the
// literal is one visible line whatever s holds. Imported texts reach the JSX only this way.
func jsString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case hiddenRune(r) && r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		case hiddenRune(r):
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, r1, r2)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// jsTemplate writes s as a template literal (no ${…} substitution happens in it). Hidden
// characters other than newline and tab are escaped as \u{…} (check() refuses them anyway).
func jsTemplate(s string) string {
	var b strings.Builder
	b.WriteString("`\n")
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case r == '\\' || r == '`':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '$' && i+1 < len(rs) && rs[i+1] == '{':
			b.WriteString(`\$`)
		case r != '\n' && r != '\t' && hiddenRune(r):
			fmt.Fprintf(&b, `\u{%x}`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteString("\n`")
	return b.String()
}

// renderExchangeJSX writes a data widget for w: its meta, command and interval, and a render
// of the exchange JSON.
func renderExchangeJSX(w *exchangeWidget) string {
	return renderExchangeJSXHead(w) + jsxExchangeBody
}

// renderExchangeJSXHead is the part of the imported widget that comes from the OWL file (the
// rest, jsxExchangeBody, is fixed). Every imported value is in it only as a jsString or
// jsTemplate literal – never in a comment or as code; the comment names only the id, which
// exchangeIDRe limits to letters, digits, - and _.
func renderExchangeJSXHead(w *exchangeWidget) string {
	var b strings.Builder
	title := w.Title
	b.WriteString("// " + w.ID + ": imported from " + w.ID + ".owl by `omacove import --owl` (" + exchangeVersion + ", docs/EXCHANGE.md).\n")
	b.WriteString("// The command prints the exchange JSON; render() draws it. OmaCove runs it only after you allow it.\n")
	b.WriteString("import { css, run } from \"uebersicht\"\nimport { open, refresh } from \"omacove\"\n\n")
	b.WriteString("export const meta = {\n")
	b.WriteString("  title: " + jsString(title) + ",\n")
	if w.Subtitle != "" {
		b.WriteString("  subtitle: " + jsString(w.Subtitle) + ",\n")
	}
	if w.Icon != "" {
		b.WriteString("  icon: " + jsString(w.Icon) + ",\n")
	}
	if w.Size != "" {
		b.WriteString("  size: " + jsString(w.Size) + ",\n")
	}
	vault := make([]string, len(w.Vault))
	for i, v := range w.Vault {
		vault[i] = jsString(v)
	}
	b.WriteString("  vault: [" + strings.Join(vault, ", ") + "],\n")
	b.WriteString("  data: " + jsString(exchangeVersion) + ",\n")
	if len(w.Strings) > 0 {
		langs := make([]string, 0, len(w.Strings))
		for l := range w.Strings {
			langs = append(langs, l)
		}
		sort.Strings(langs)
		b.WriteString("  strings: {\n")
		for _, l := range langs {
			var parts []string
			for _, k := range w.keys() {
				if v, ok := w.Strings[l][k]; ok {
					parts = append(parts, k+": "+jsString(v))
				}
			}
			b.WriteString("    " + l + ": { " + strings.Join(parts, ", ") + " },\n")
		}
		b.WriteString("  },\n")
	}
	if len(w.Actions) > 0 {
		b.WriteString("  actions: [\n")
		for _, a := range w.Actions {
			b.WriteString("    { id: " + jsString(a.ID) + ", label: " + jsString(a.Label))
			if a.URL != "" {
				b.WriteString(", url: " + jsString(a.URL))
			} else {
				b.WriteString(", command: " + jsString(a.Command))
			}
			if a.Terminal {
				b.WriteString(", terminal: true")
			}
			b.WriteString(" },\n")
		}
		b.WriteString("  ],\n")
	}
	b.WriteString("}\n\n")
	b.WriteString("export const command = " + jsTemplate(w.Command) + "\n")
	fmt.Fprintf(&b, "export const refreshFrequency = %d\n", w.Refresh*1000)
	return b.String()
}

// The generic render of an imported data widget.
const jsxExchangeBody = `
const parse = (output) => { try { return JSON.parse(output) } catch (e) { return null } }
const tone = (s) => ({ crit: "var(--red)", warn: "var(--yellow)", ok: "var(--green)" })[s] || "var(--blue)"
const lang = (typeof navigator !== "undefined" && navigator.language || "en").slice(0, 2)
const t = (key, en) => meta.strings?.[lang]?.[key] ?? en

export const menubar = ({ output }) => ` + "`${meta.icon ?? \"\"} ${parse(output)?.badge ?? \"…\"}`.trim()" + `
export const status = ({ output }) => parse(output)?.status ?? "info"

export const className = css` + "`" + `
  top: 24px;
  right: 24px;
  width: 340px;
  padding: 14px 16px;
  color: var(--fg);
  background: color-mix(in srgb, var(--bg) 84%, transparent);
  border: 1px solid var(--border);
  border-radius: 14px;
  header { display: flex; align-items: center; gap: 8px; }
  header div { flex: 1; }
  h3 { margin: 0; font-size: 13px; }
  small { color: var(--muted); font-size: 11px; }
  .grid { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; margin: 10px 0; }
  .value { font-size: 18px; font-weight: 700; }
  .bar { height: 4px; border-radius: 2px; background: var(--border); }
  .bar > div { height: 100%; border-radius: 2px; }
  .row { display: flex; gap: 8px; font-size: 12px; align-items: center; }
  .row span:nth-child(2) { flex: 1; }
  button { margin: 10px 8px 0 0; }
` + "`" + `

const https = (u) => typeof u === "string" && u.startsWith("https://")

export const render = ({ output }) => {
  const d = parse(output) ?? {}
  return (
    <div>
      <header>
        <span>{meta.icon}</span>
        <div><h3>{t("title", meta.title)}</h3><small>{t("subtitle", meta.subtitle ?? "")}</small></div>
        <small style={{ color: tone(d.status) }}>{d.badge ?? t("loading", "…")}</small>
      </header>
      <div className="grid">
        {(d.metrics ?? []).map((m, i) => (
          <div key={i}>
            <small>{m.label}</small>
            <div><span className="value">{m.value}</span> <small>{m.unit ?? ""}</small></div>
            {m.progress != null && <div className="bar"><div style={{ width: ` + "`${Math.max(0, Math.min(100, m.progress))}%`" + `, background: tone(m.status ?? "ok") }} /></div>}
          </div>
        ))}
      </div>
      {(d.rows ?? []).map((r, i) => (
        <div className="row" key={i}>
          <span style={{ color: tone(r.status) }}>●</span>
          <span onClick={() => https(r.url) && open(r.url)}>{r.title}</span>
          <small>{r.detail ?? ""}</small>
        </div>
      ))}
      {(meta.actions ?? []).map((a) => (
        a.url ? <button key={a.id} onClick={() => open(a.url)}>{t(a.id, a.label)}</button>
          : <button key={a.id} onClick={() => run(a.command)}>{t(a.id, a.label)}</button>
      ))}
      {(d.actions ?? []).filter((a) => https(a.url)).map((a, i) => (
        <button key={"link" + i} onClick={() => open(a.url)}>{a.label ?? a.url}</button>
      ))}
      <button onClick={() => refresh()}>{t("refresh", "Refresh")}</button>
    </div>
  )
}
`

// importOWL turns an exchange OWL file into a JSX data widget.
func importOWL(text string) (*exchangeWidget, string, error) {
	w, err := parseExchangeOWL(text)
	if err != nil {
		return nil, "", err
	}
	return w, renderExchangeJSX(w), nil
}
