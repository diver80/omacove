package omacove

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ---------------------------------------------------------------------------
// A JSON parser that takes any prefix of a JSON text – the AI's answer while it
// is still being written – and returns as much of the value as has arrived.

type jKind byte

const (
	jObject jKind = 'o'
	jArray  jKind = 'a'
	jString jKind = 's'
	jScalar jKind = 'n' // number, true, false, null
)

// jNode is a parsed (possibly partial) JSON value.
type jNode struct {
	kind     jKind
	keys     []string // object
	vals     []*jNode // object values (same order as keys) or array items
	text     string   // string value or scalar literal
	complete bool
}

func (n *jNode) field(key string) *jNode {
	if n == nil || n.kind != jObject {
		return nil
	}
	for i, k := range n.keys {
		if k == key {
			return n.vals[i]
		}
	}
	return nil
}

// parsePartialJSON finds the first JSON value in s and parses as much of it as
// s holds. before and after are the text around it (prose, ``` fences).
func parsePartialJSON(s string) (node *jNode, before, after string) {
	start := strings.IndexAny(s, "{[")
	if start < 0 {
		return nil, s, ""
	}
	p := &partialParser{s: s, i: start}
	node = p.value()
	return node, s[:start], s[p.i:]
}

type partialParser struct {
	s string
	i int
}

func (p *partialParser) ws() {
	for p.i < len(p.s) && strings.IndexByte(" \t\r\n", p.s[p.i]) >= 0 {
		p.i++
	}
}

func (p *partialParser) value() *jNode {
	p.ws()
	if p.i >= len(p.s) {
		return nil
	}
	switch p.s[p.i] {
	case '{':
		return p.object()
	case '[':
		return p.array()
	case '"':
		return p.str()
	}
	start := p.i
	for p.i < len(p.s) && strings.IndexByte(",]} \t\r\n", p.s[p.i]) < 0 {
		p.i++
	}
	return &jNode{kind: jScalar, text: p.s[start:p.i], complete: p.i < len(p.s)}
}

func (p *partialParser) object() *jNode {
	n := &jNode{kind: jObject}
	p.i++ // {
	for {
		p.ws()
		if p.i >= len(p.s) {
			return n
		}
		switch p.s[p.i] {
		case '}':
			p.i++
			n.complete = true
			return n
		case ',':
			p.i++
			continue
		case '"':
		default:
			return n // not JSON any more: keep what we have
		}
		key := p.str()
		if !key.complete {
			return n
		}
		p.ws()
		if p.i >= len(p.s) || p.s[p.i] != ':' {
			return n
		}
		p.i++
		val := p.value()
		if val == nil {
			return n
		}
		n.keys = append(n.keys, key.text)
		n.vals = append(n.vals, val)
		if !val.complete {
			return n
		}
	}
}

func (p *partialParser) array() *jNode {
	n := &jNode{kind: jArray}
	p.i++ // [
	for {
		p.ws()
		if p.i >= len(p.s) {
			return n
		}
		switch p.s[p.i] {
		case ']':
			p.i++
			n.complete = true
			return n
		case ',':
			p.i++
			continue
		}
		val := p.value()
		if val == nil {
			return n
		}
		n.vals = append(n.vals, val)
		if !val.complete {
			return n
		}
	}
}

// str decodes a string, stopping where the text ends (an unfinished escape is dropped).
func (p *partialParser) str() *jNode {
	n := &jNode{kind: jString}
	p.i++ // "
	var b strings.Builder
	for p.i < len(p.s) {
		ch := p.s[p.i]
		switch {
		case ch == '"':
			p.i++
			n.text, n.complete = b.String(), true
			return n
		case ch != '\\':
			b.WriteByte(ch)
			p.i++
			continue
		}
		if p.i+1 >= len(p.s) {
			p.i = len(p.s)
			break
		}
		esc := p.s[p.i+1]
		p.i += 2
		switch esc {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
		case 'b', 'f':
		case 'u':
			r, ok := p.hexRune()
			if !ok {
				p.i = len(p.s)
				break
			}
			if utf16.IsSurrogate(r) && strings.HasPrefix(p.s[p.i:], `\u`) {
				p.i += 2
				if r2, ok := p.hexRune(); ok {
					r = utf16.DecodeRune(r, r2)
				}
			}
			b.WriteRune(r)
		default: // " \ /
			b.WriteByte(esc)
		}
	}
	n.text = b.String()
	return n
}

func (p *partialParser) hexRune() (rune, bool) {
	if p.i+4 > len(p.s) {
		return 0, false
	}
	v, err := strconv.ParseUint(p.s[p.i:p.i+4], 16, 32)
	if err != nil {
		return 0, false
	}
	p.i += 4
	return rune(v), true
}

// compactJSON prints a node on one line (table cells holding nested values).
func compactJSON(n *jNode) string {
	if n == nil {
		return ""
	}
	switch n.kind {
	case jString:
		return n.text
	case jScalar:
		return n.text
	case jArray:
		parts := make([]string, len(n.vals))
		for i, v := range n.vals {
			parts[i] = compactJSON(v)
		}
		return strings.Join(parts, ", ")
	}
	parts := make([]string, len(n.keys))
	for i, k := range n.keys {
		parts[i] = k + ": " + compactJSON(n.vals[i])
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// ---------------------------------------------------------------------------
// Rendering: fields as a table, lists of objects as tables, long text as code.

// paletteTheme names the theme's status colors by their palette tokens, for
// statusColors: the pills follow the window's theme, light or dark.
var paletteTheme = &ui.Theme{
	Accent:  style.Palette.Accent,
	Danger:  style.Palette.Danger,
	Warning: style.Palette.Warning,
	Success: style.Palette.Success,
}

// renderJSONAnswer shows an AI answer (or a command's output): parsed into
// cards and tables, or – with raw – as indented JSON.
func (a *App) renderJSONAnswer(key, text string, raw bool) {
	node, before, after := parsePartialJSON(text)
	if raw || node == nil {
		codeBlock(formatJSONStream(text, true))
		return
	}
	prose := func(s string) {
		s = strings.TrimSpace(strings.NewReplacer("```json", "", "```", "").Replace(s))
		if s != "" {
			ui.Text(s).Style(style.FontSize(12), style.Width(style.Fill)).Selectable()
		}
	}
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
		prose(before)
		if node.kind == jArray && allObjects(node.vals) && len(node.vals) > 0 && node.vals[0].field("title") != nil {
			for i, item := range node.vals { // a list of panels: one card each
				jsonCard(fmt.Sprintf("%s-card-%d", key, i), item)
			}
		} else {
			jsonCard(key+"-card", node)
		}
		prose(after)
	})
}

func allObjects(vals []*jNode) bool {
	for _, v := range vals {
		if v == nil || v.kind != jObject {
			return false
		}
	}
	return true
}

// jsonCard shows one value: an object as a field table with its lists and long texts below.
func jsonCard(key string, n *jNode) {
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Background), style.Gap(8)).Children(func() {
		if n.kind != jObject {
			jsonValue(key+"-v", "", n)
			return
		}
		if title := n.field("title"); title != nil {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				if icon := n.field("icon"); icon != nil {
					ui.Text(icon.text).Style(style.FontSize(16))
				}
				ui.Text(title.text).Style(style.FontSize(14), style.FontWeight(style.Bold), style.Grow(1), style.MinWidth(0))
			})
		}
		jsonFields(key, n, n.field("title") != nil)
	})
}

// jsonFields lays out an object: short values in a two-column table first,
// then lists, nested objects and long texts, each under its name.
func jsonFields(key string, n *jNode, inHeader bool) {
	var short, long []int
	for i, v := range n.vals {
		if inHeader && (n.keys[i] == "title" || n.keys[i] == "icon") {
			continue // already in the card's header
		}
		if isShortValue(v) {
			short = append(short, i)
		} else {
			long = append(long, i)
		}
	}
	if len(short) > 0 {
		ui.Column().Key(key+"-short").Style(style.Width(style.Fill), style.Radius(6), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(func() {
			for j, i := range short {
				if j > 0 {
					ui.Divider()
				}
				k, v := n.keys[i], n.vals[i]
				ui.Row().Key(fmt.Sprintf("%s-f-%d", key, i)).Style(style.Width(style.Fill), style.Padding(4, 10), style.Gap(12), style.Align(style.Center)).Children(func() {
					ui.Text(k).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.Width(140), style.SingleLine(true))
					jsonScalar(k, v)
				})
			}
		})
	}
	for _, i := range long {
		k, v := n.keys[i], n.vals[i]
		label := k
		if v.kind == jArray {
			label = fmt.Sprintf("%s (%d)", k, len(v.vals))
		}
		ui.Text(label).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
		jsonValue(fmt.Sprintf("%s-l-%d", key, i), k, v)
	}
}

func isShortValue(v *jNode) bool {
	switch v.kind {
	case jScalar:
		return true
	case jString:
		return !strings.Contains(v.text, "\n") && len(v.text) <= 120
	case jArray:
		for _, it := range v.vals {
			if it.kind == jObject || it.kind == jArray {
				return false
			}
		}
		return len(compactJSON(v)) <= 120
	}
	return false
}

// jsonScalar shows a short value; status-like values get their colored pill.
func jsonScalar(key string, v *jNode) {
	text := compactJSON(v)
	if key == "status" && v.kind == jString && v.text != "" {
		bg, fg := statusColors(paletteTheme, v.text)
		pillBadge(v.text, bg, fg)
		return
	}
	col := style.Palette.Text
	if v.kind == jScalar {
		col = style.Palette.Accent
	}
	ui.Text(text).Style(style.FontSize(12), style.TextColor(col), style.Grow(1), style.MinWidth(0)).Selectable()
}

// jsonValue shows a long value: a list of objects as a table, other lists as
// bullet lines, a nested object as fields, a long string as code.
func jsonValue(key, name string, v *jNode) {
	switch v.kind {
	case jObject:
		ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(0, 0, 0, 10), style.BorderColor(style.Palette.Border), style.Gap(6), style.BorderWidth(0, 0, 0, 2)).Children(func() {
			jsonFields(key, v, false)
		})
	case jArray:
		if allObjects(v.vals) && len(v.vals) > 0 {
			jsonTable(key, v)
			return
		}
		ui.Column().Key(key).Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
			for i, it := range v.vals {
				ui.Text("• "+compactJSON(it)).Key(fmt.Sprintf("%s-%d", key, i)).Style(style.FontSize(12), style.Width(style.Fill)).Selectable()
			}
		})
	case jString:
		codeBlock(v.text)
	default:
		jsonScalar(name, v)
	}
}

// jsonTable shows a list of objects with one column per key (in first-seen order).
func jsonTable(key string, v *jNode) {
	var cols []string
	seen := map[string]bool{}
	for _, row := range v.vals {
		for _, k := range row.keys {
			if !seen[k] {
				seen[k] = true
				cols = append(cols, k)
			}
		}
	}
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Radius(6), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Overflow(style.Clip)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(4, 10), style.Gap(10), style.Background(style.Palette.Surface)).Children(func() {
			for _, col := range cols {
				ui.Text(col).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.Basis(0), style.MinWidth(0), style.SingleLine(true))
			}
		})
		for r, row := range v.vals {
			ui.Divider()
			ui.Row().Key(fmt.Sprintf("%s-r-%d", key, r)).Style(style.Width(style.Fill), style.Padding(4, 10), style.Gap(10), style.Align(style.Center)).Children(func() {
				for _, col := range cols {
					ui.Row().Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
						cell := row.field(col)
						switch {
						case cell == nil:
							ui.Text("")
						case col == "status" && cell.kind == jString && cell.text != "":
							bg, fg := statusColors(paletteTheme, cell.text)
							pillBadge(cell.text, bg, fg)
						default:
							ui.Text(compactJSON(cell)).Style(style.FontSize(11.5), style.MinWidth(0), style.SingleLine(true)).Tooltip(compactJSON(cell))
						}
					})
				}
			})
		}
	})
}

func codeBlock(text string) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(6), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Background)).Children(func() {
		ui.Text(text).Style(style.Font("monospace"), style.FontSize(11), style.Width(style.Fill)).Selectable()
	})
}

// isJSONText reports whether s holds a JSON value at all (for choosing a view).
func isJSONText(s string) bool {
	n, _, _ := parsePartialJSON(s)
	return n != nil
}
