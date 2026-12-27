package omacove

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
)

// A widget's vault grant is read from its source text, never by running it: the review box
// shows it, the approval stores exactly what was shown, and nothing of a foreign widget runs
// to work it out (not on the UI thread, not anywhere). meta.vault therefore has to be a
// literal list of strings – `vault: ["JIRA_TOKEN"]`. Anything computed (a variable, a call,
// a condition, a template with ${…}) grants nothing: the review box says so.

// vaultDecl is what a widget's source says about its vault variables.
type vaultDecl struct {
	Vars     []string // sorted, normalized names
	Declared bool     // meta.vault is there (Vars may be empty)
	Dynamic  bool     // meta.vault is there but not a literal list: it grants nothing
}

var vaultDeclCache = struct {
	sync.Mutex
	m map[string]vaultDecl // by sourceFingerprint
}{m: map[string]vaultDecl{}}

// staticVault reads meta.vault from a widget's source without running it (cached by the
// source's fingerprint).
func staticVault(src string) vaultDecl {
	fp := sourceFingerprint(src)
	if fp == "" {
		return vaultDecl{}
	}
	vaultDeclCache.Lock()
	if d, ok := vaultDeclCache.m[fp]; ok {
		vaultDeclCache.Unlock()
		return d
	}
	vaultDeclCache.Unlock()
	d := parseStaticVault(src)
	vaultDeclCache.Lock()
	if len(vaultDeclCache.m) > 500 {
		vaultDeclCache.m = map[string]vaultDecl{}
	}
	vaultDeclCache.m[fp] = d
	vaultDeclCache.Unlock()
	return d
}

// jsTok is a token of the little lexer below.
type jsTok struct {
	kind byte // 'i' identifier, 's' plain string, 't' template with ${…}, 'p' punctuation, 'n' other
	text string
	pos  int // the rune offset where the token starts in the source
}

// lexJS splits JavaScript into the tokens parseStaticVault needs: comments are skipped,
// strings decoded (simple escapes), everything else is an identifier or one character.
func lexJS(src string) []jsTok {
	var out []jsTok
	r := []rune(src)
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '/' && i+1 < len(r) && r[i+1] == '/':
			for i < len(r) && r[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(r) && r[i+1] == '*':
			i += 2
			for i+1 < len(r) && !(r[i] == '*' && r[i+1] == '/') {
				i++
			}
			i += 2
		case c == '"' || c == '\'' || c == '`':
			q, start := c, i
			var b strings.Builder
			kind := byte('s')
			i++
			for i < len(r) && r[i] != q {
				if r[i] == '\\' && i+1 < len(r) {
					text, next, ok := jsEscape(r, i+1)
					if !ok {
						kind = 't' // an escape without an exact meaning here: not a plain literal
					}
					b.WriteString(text)
					i = next
					continue
				}
				if q == '`' && r[i] == '$' && i+1 < len(r) && r[i+1] == '{' {
					kind = 't'
				}
				if q != '`' && r[i] == '\n' {
					break // unterminated: stop at the line end
				}
				b.WriteRune(r[i])
				i++
			}
			i++
			out = append(out, jsTok{kind: kind, text: b.String(), pos: start})
		case c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			j := i
			for j < len(r) && (r[j] == '_' || r[j] == '$' || (r[j] >= 'a' && r[j] <= 'z') || (r[j] >= 'A' && r[j] <= 'Z') || (r[j] >= '0' && r[j] <= '9')) {
				j++
			}
			out = append(out, jsTok{kind: 'i', text: string(r[i:j]), pos: i})
			i = j
		case c == '.' && i+2 < len(r) && r[i+1] == '.' && r[i+2] == '.':
			out = append(out, jsTok{kind: 'p', text: "...", pos: i})
			i += 3
		case strings.ContainsRune("{}[](),:;=?", c):
			out = append(out, jsTok{kind: 'p', text: string(c), pos: i})
			i++
		default:
			out = append(out, jsTok{kind: 'n', text: string(c), pos: i})
			i++
		}
	}
	return out
}

// jsEscape decodes the escape sequence after a backslash (r[i] is the character after it) as
// JavaScript does in a string literal. It returns the text, the index after the sequence, and
// false for a sequence without an exact meaning here (legacy octal, a malformed \x or \u, a
// lone surrogate), so that the string isn't taken as a literal.
func jsEscape(r []rune, i int) (string, int, bool) {
	hex := func(from, n int) (rune, bool) {
		if n < 1 || from+n > len(r) {
			return 0, false
		}
		v, err := strconv.ParseUint(string(r[from:from+n]), 16, 32)
		return rune(v), err == nil
	}
	switch e := r[i]; e {
	case 'n':
		return "\n", i + 1, true
	case 't':
		return "\t", i + 1, true
	case 'r':
		return "\r", i + 1, true
	case 'b':
		return "\b", i + 1, true
	case 'v':
		return "\v", i + 1, true
	case 'f':
		return "\f", i + 1, true
	case '0':
		if i+1 < len(r) && r[i+1] >= '0' && r[i+1] <= '9' {
			return "", i + 1, false // legacy octal (\01 …)
		}
		return "\x00", i + 1, true
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return "", i + 1, false // legacy octal, \8, \9
	case '\r': // line continuations: backslash + CR, CRLF, LF, U+2028 or U+2029
		if i+1 < len(r) && r[i+1] == '\n' {
			return "", i + 2, true
		}
		return "", i + 1, true
	case '\n', '\u2028', '\u2029':
		return "", i + 1, true
	case 'x':
		v, ok := hex(i+1, 2)
		if !ok {
			return "", i + 1, false
		}
		return string(v), i + 3, true
	case 'u':
		var v rune
		var ok bool
		next := i + 5
		if i+1 < len(r) && r[i+1] == '{' {
			end := i + 2
			for end < len(r) && end-(i+2) <= 8 && r[end] != '}' {
				end++
			}
			if end >= len(r) || r[end] != '}' {
				return "", i + 1, false
			}
			if v, ok = hex(i+2, end-(i+2)); !ok || v > unicode.MaxRune {
				return "", i + 1, false
			}
			next = end + 1
		} else if v, ok = hex(i+1, 4); !ok {
			return "", i + 1, false
		}
		if utf16.IsSurrogate(v) {
			// a pair written as \uD83D\uDE00
			if v < 0xDC00 && next+6 <= len(r) && r[next] == '\\' && r[next+1] == 'u' {
				if lo, ok := hex(next+2, 4); ok && lo >= 0xDC00 && lo <= 0xDFFF {
					return string(utf16.DecodeRune(v, lo)), next + 6, true
				}
			}
			return "", next, false // a lone surrogate has no UTF-8 form
		}
		return string(v), next, true
	}
	return string(r[i]), i + 1, true // \" \' \\ \` \$ and the rest stand for themselves
}

// parseStaticVault finds `export const meta = { … vault: [ "A", "B" ] … }` at the top level.
func parseStaticVault(src string) vaultDecl {
	toks := lexJS(src)
	depth := 0
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind == 'p' {
			switch t.text {
			case "{", "[", "(":
				depth++
			case "}", "]", ")":
				depth--
			}
		}
		if depth != 0 || t.kind != 'i' || t.text != "export" || i+4 >= len(toks) {
			continue
		}
		decl, name, eq, open := toks[i+1], toks[i+2], toks[i+3], toks[i+4]
		if (decl.text != "const" && decl.text != "let" && decl.text != "var") || name.text != "meta" || eq.text != "=" {
			continue
		}
		if open.kind != 'p' || open.text != "{" {
			return vaultDecl{} // not an object literal: no static declaration
		}
		return parseMetaObject(toks[i+5:])
	}
	return vaultDecl{}
}

// parseMetaObject reads the properties of meta's object (toks start after its "{").
func parseMetaObject(toks []jsTok) vaultDecl {
	var d vaultDecl
	depth := 0
	expectKey := true
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind == 'p' {
			switch t.text {
			case "{", "[", "(":
				depth++
				expectKey = false
				continue
			case "}", "]", ")":
				if depth == 0 {
					return d // the end of meta
				}
				depth--
				continue
			case ",":
				if depth == 0 {
					expectKey = true
				}
				continue
			}
		}
		if depth != 0 || !expectKey {
			continue
		}
		expectKey = false
		if (t.kind != 'i' && t.kind != 's') || t.text != "vault" {
			continue
		}
		// the key vault: the last one counts, as in JavaScript
		d = vaultDecl{Declared: true, Dynamic: true}
		if i+2 >= len(toks) || toks[i+1].text != ":" || toks[i+2].text != "[" {
			continue // shorthand, method or computed value
		}
		var names []string
		j := i + 3
		ok := false
		for j < len(toks) {
			if toks[j].kind == 'p' && toks[j].text == "]" {
				ok = true
				break
			}
			if toks[j].kind != 's' {
				break
			}
			names = append(names, toks[j].text)
			j++
			if j < len(toks) && toks[j].kind == 'p' && toks[j].text == "," {
				j++
			}
		}
		if !ok || j+1 >= len(toks) || (toks[j+1].text != "," && toks[j+1].text != "}") {
			continue // not a plain list, or the list goes on in an expression ([…].concat(x))
		}
		d = vaultDecl{Declared: true, Vars: normalizeVarNames(names)}
		i = j // the "]"
	}
	return d
}

// normalizeVarNames normalizes, dedups and sorts vault variable names.
func normalizeVarNames(names []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, n := range names {
		if n = NormalizeEnvVarName(n); n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// ---- migration: the variables the scripts a widget calls read ----

// scriptCallRes find the local scripts a command runs: `bash ./jira.sh`, `python3 sync.py`,
// `node tools/x.js` (an interpreter's file argument), `./run.sh`, `~/bin/x.sh`.
var scriptCallRes = []*regexp.Regexp{
	regexp.MustCompile(`\b(?:bash|sh|zsh|python3?|node|ruby|perl|deno|bun)\s+(?:-[a-zA-Z]\s+)*([~./A-Za-z0-9_][A-Za-z0-9_./~-]*)`),
	regexp.MustCompile("(?:^|[\\s\"'`;&|(])((?:\\.{1,2}/|~/|/)[A-Za-z0-9_./~-]+\\.(?:sh|bash|zsh|py|js|mjs|cjs|rb|pl))\\b"),
}

const maxScannedScript = 256 << 10

// scriptVariables lists the vault-like variables the local script files src calls read, and
// the script references it could not follow (outside the folder, missing, too big).
func scriptVariables(dir, src string) (vars, unresolved []string) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	seenFile := map[string]bool{}
	seenVar := map[string]bool{}
	var refs []string
	for _, re := range scriptCallRes {
		for _, m := range re.FindAllStringSubmatch(src, -1) {
			if ref := strings.TrimRight(m[1], "."); strings.Contains(ref, "/") || filepath.Ext(ref) != "" {
				refs = append(refs, ref) // a file, not a word ("a node of…")
			}
		}
	}
	for _, ref := range refs {
		if seenFile[ref] {
			continue
		}
		seenFile[ref] = true
		if strings.HasPrefix(ref, "~") || filepath.IsAbs(ref) {
			unresolved = append(unresolved, ref) // outside the widget folder
			continue
		}
		abs := filepath.Clean(filepath.Join(root, ref))
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			unresolved = append(unresolved, ref)
			continue
		}
		rel, err := filepath.Rel(root, real)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || isSecretStoreFile(real) {
			unresolved = append(unresolved, ref)
			continue
		}
		st, err := os.Stat(real)
		if err != nil || !st.Mode().IsRegular() || st.Size() > maxScannedScript {
			unresolved = append(unresolved, ref)
			continue
		}
		raw, err := os.ReadFile(real)
		if err != nil {
			unresolved = append(unresolved, ref)
			continue
		}
		for _, re := range varRefRes {
			for _, mm := range re.FindAllStringSubmatch(string(raw), -1) {
				if n := mm[1]; !seenVar[n] && !commonEnv[n] {
					seenVar[n] = true
					vars = append(vars, n)
				}
			}
		}
	}
	sort.Strings(vars)
	sort.Strings(unresolved)
	return vars, unresolved
}
