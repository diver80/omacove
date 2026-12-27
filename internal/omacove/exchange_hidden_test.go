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

// The hidden characters an imported text must not carry: line terminators JavaScript knows
// (U+2028 and U+2029 end a // comment), other control characters, and bidi controls.
var exchangeHiddenSamples = map[string]string{
	"U+2028": "\u2028", "U+2029": "\u2029", "U+0085": "\u0085", `\v`: "\v", `\f`: "\f",
	`\r`: "\r", "U+001B": "\x1b", "U+007F": "\x7f", "U+202E": "\u202e", "U+2066": "\u2066", "U+FEFF": "\ufeff",
}

func sysPulseOWL(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../docs/examples/sys-pulse.owl")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := importOWL(string(raw)); err != nil {
		t.Fatalf("the example doesn't import: %v", err)
	}
	return string(raw)
}

// The review's attack: U+2028 in the title ended the `// <title>: imported …` comment of the
// generated JSX, and the rest of the title ran as top-level code.
func TestExchangeImportRefusesU2028TitleInjection(t *testing.T) {
	good := sysPulseOWL(t)
	attack := strings.Replace(good, `title: "System Pulse"`, "title: \"System Pulse\u2028globalThis.PWN=1//\"", 1)
	if attack == good {
		t.Fatal("the example's title line changed; adjust the test")
	}
	_, jsx, err := importOWL(attack)
	if err == nil {
		t.Fatalf("the U+2028 title was imported; the JSX starts:\n%q", jsx[:min(len(jsx), 300)])
	}
	if !strings.Contains(err.Error(), "U+2028") {
		t.Errorf("refused, but not for the line separator: %v", err)
	}
}

// Every hidden character, in every place an imported string comes from, is refused.
func TestExchangeImportRefusesHiddenCharacters(t *testing.T) {
	good := sysPulseOWL(t)
	places := map[string]func(h string) string{
		"title": func(h string) string {
			return strings.Replace(good, `title: "System Pulse"`, `title: "System`+h+`Pulse"`, 1)
		},
		"subtitle": func(h string) string {
			return strings.Replace(good, `subtitle: "Load, disk`, `subtitle: "Load,`+h+` disk`, 1)
		},
		"label": func(h string) string {
			return strings.Replace(good, `monitor: "Monitor"`, `monitor: "Mon`+h+`itor"`, 1)
		},
		"de text": func(h string) string {
			return strings.Replace(good, `refresh: "Neu laden"`, `refresh: "Neu`+h+`laden"`, 1)
		},
		"icon":   func(h string) string { return strings.Replace(good, `let glyph = "⚡"`, `let glyph = "⚡`+h+`"`, 1) },
		"button": func(h string) string { return strings.Replace(good, `terminal('top')`, `terminal('top`+h+`')`, 1) },
		"command": func(h string) string {
			return strings.Replace(good, `if [ "$(uname)" = Darwin ]`, `if [ "$(uname)" = Darwin`+h+`]`, 1)
		},
	}
	for place, edit := range places {
		for name, h := range exchangeHiddenSamples {
			text := edit(h)
			if text == good {
				t.Fatalf("%s: the example changed; adjust the test", place)
			}
			if _, _, err := importOWL(text); err == nil {
				t.Errorf("%s with %s: imported, want a refusal", place, name)
			}
		}
	}
	// tabs and newlines stay fine in the command
	if _, _, err := importOWL(strings.Replace(good, `if [ "$(uname)" = Darwin ]`, "if [ \"$(uname)\" =\tDarwin ]", 1)); err != nil {
		t.Errorf("a tab in the command: %v", err)
	}
}

// The generated JSX carries imported strings only as literals: even a widget that never went
// through check() (all hidden characters in every text) gives JSX whose lines hold no hidden
// character and whose header comment names only the id.
func TestExchangeJSXHoldsTextsOnlyAsLiterals(t *testing.T) {
	var all string
	for _, h := range exchangeHiddenSamples {
		all += h
	}
	evil := "System Pulse" + all + "globalThis.PWN=1//\n*/ globalThis.PWN=2 /*"
	w := &exchangeWidget{ID: "sys-pulse", Title: evil, Subtitle: evil, Icon: evil, Size: "medium",
		Command: "echo '{}'" + all + "` ${globalThis.PWN=3} \\", Refresh: 15,
		Actions: []exchangeAction{{ID: "x", Label: evil, Command: evil}},
		Strings: map[string]map[string]string{"de": {"title": evil}}}
	head := renderExchangeJSXHead(w)
	for _, r := range head {
		if r != '\n' && hiddenRune(r) {
			t.Fatalf("the JSX holds the hidden character U+%04X:\n%s", r, head)
		}
	}
	first := strings.SplitN(head, "\n", 2)[0]
	if strings.Contains(first, "System") {
		t.Errorf("a text is in the header comment: %q", first)
	}
	// Each literal decodes back to the text (jsString is valid JSON too).
	var back string
	if err := json.Unmarshal([]byte(jsString(evil)), &back); err != nil || back != evil {
		t.Errorf("jsString round trip: %v %q", err, back)
	}
	// With node: run the head (imports and `export` dropped) and see that nothing ran.
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed: the run check is skipped")
	}
	var js []string
	for _, l := range strings.Split(head, "\n") {
		if strings.HasPrefix(l, "import ") {
			continue
		}
		js = append(js, strings.TrimPrefix(l, "export "))
	}
	prog := strings.Join(js, "\n") + "\nprocess.stdout.write(JSON.stringify({pwn: globalThis.PWN ?? null, title: meta.title, command}))\n"
	f := filepath.Join(t.TempDir(), "head.js")
	if err := os.WriteFile(f, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, f).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got struct {
		PWN     any    `json:"pwn"`
		Title   string `json:"title"`
		Command string `json:"command"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("node output %q: %v", out, err)
	}
	if got.PWN != nil {
		t.Errorf("code from a text ran: PWN=%v", got.PWN)
	}
	if got.Title != evil || got.Command != "\n"+w.Command+"\n" {
		t.Errorf("node read the texts differently:\n%q\n%q", got.Title, got.Command)
	}
}

// The import summary shows the generated code from the OWL file exactly as written.
func TestExchangeImportShowsWrittenCode(t *testing.T) {
	app := newTestApp(t)
	dir := t.TempDir()
	owlPath := filepath.Join(dir, "sys-pulse.owl")
	if err := os.WriteFile(owlPath, []byte(sysPulseOWL(t)), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "sys-pulse.jsx")
	var out, errb bytes.Buffer
	if code := RunCLI(app.ConfigPath, []string{"import", "--owl", owlPath, "-o", dst}, &out, &errb); code != 0 {
		t.Fatalf("import: %d %s", code, errb.String())
	}
	raw, _ := os.ReadFile(dst)
	w, jsx, _ := importOWL(sysPulseOWL(t))
	head := renderExchangeJSXHead(w)
	if string(raw) != jsx || !strings.HasPrefix(jsx, head) {
		t.Fatal("the written file isn't the shown head + the fixed render")
	}
	if !strings.Contains(out.String(), indentLines(head, "  | ")) {
		t.Errorf("the summary doesn't show the written code:\n%s", out.String())
	}
}

// Export fails closed when the vault can't be loaded for the vault-value check.
func TestExchangeExportFailsClosedWithoutVault(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfg, []byte("{ not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	jsxPath := filepath.Join(dir, "inbox.jsx")
	if err := os.WriteFile(jsxPath, []byte(exchangeSample), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := RunCLI(cfg, []string{"export", "--owl", jsxPath}, &out, &errb); code != 1 || out.Len() != 0 ||
		!strings.Contains(errb.String(), "vault value") {
		t.Fatalf("export without a loadable vault: %d\n%s\n%s", code, out.String(), errb.String())
	}
}

// lexJS decodes string escapes as JavaScript does; what it can't decode exactly isn't a literal.
func TestLexJSEscapes(t *testing.T) {
	cases := map[string]string{
		`"a\nb\tc\rd"`:         "a\nb\tc\rd",
		`"\b\v\f"`:             "\b\v\f",
		`"x\0y"`:               "x\x00y",
		`"\x41\x7e"`:           "A~",
		`"\u00e4\u2028"`:       "ä\u2028",
		`"\u{1F600}\u{41}"`:    "😀A",
		`"\uD83D\uDE00"`:       "😀",
		`'\'\"\\\$\q'`:         `'"\$q`,
		"\"a\\\nb\"":           "ab",
		"\"a\\\r\nb\"":         "ab",
		"\"a\\\u2028b\"":       "ab",
		"`t\\x41\\u{42}`":      "tAB",
		`"\u0041\u0042\u0043"`: "ABC",
		`"emoji ⚡ stays"`:      "emoji ⚡ stays",
		`"tab\u0009and\x0a"`:   "tab\tand\n",
		`"nul\x00 and \u0000"`: "nul\x00 and \x00",
		`"\u00"`:               "", // malformed: below
	}
	for src, want := range cases {
		toks := lexJS(src)
		if len(toks) != 1 {
			t.Errorf("%s: %d tokens", src, len(toks))
			continue
		}
		if src == `"\u00"` {
			if toks[0].kind == 's' {
				t.Errorf(`%s: a malformed \u read as a literal %q`, src, toks[0].text)
			}
			continue
		}
		if toks[0].kind != 's' || toks[0].text != want {
			t.Errorf("%s: got %c %q, want %q", src, toks[0].kind, toks[0].text, want)
		}
	}
	for _, src := range []string{`"\01"`, `"\7"`, `"\8"`, `"\xZZ"`, `"\x4"`, `"\uD83D"`, `"\u{110000}"`, `"\u{}"`, `"\u{41"`} {
		if toks := lexJS(src); len(toks) == 0 || toks[0].kind == 's' {
			t.Errorf("%s: read as a plain literal %v", src, toks)
		}
	}
	// a meta read through lexJS gets the decoded text
	src := "export const meta = { title: \"A\\x42\\u0043\", data: \"omacove-data/1\" }\nexport const command = `echo '{}'`\nexport const refreshFrequency = 5000\n"
	w, err := readExchangeJSX("esc", src)
	if err != nil {
		t.Fatal(err)
	}
	if w.Title != "ABC" {
		t.Errorf("title %q, want ABC", w.Title)
	}
}
