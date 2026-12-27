package omacove

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// omacove export --owl / import --owl: the exchange with omalauncher (exchange.go, docs/EXCHANGE.md).

// parseExchangeArgs reads `--owl <file> [-o file]` (flags before or after the file).
func parseExchangeArgs(name string, args []string, stderr io.Writer) (file, out string, ok bool) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	owl := fs.Bool("owl", false, "omalauncher's OWL format")
	o := fs.String("o", "", "output file")
	var rest []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return "", "", false
		}
		if fs.NArg() == 0 {
			break
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if !*owl || len(rest) != 1 {
		return "", "", false
	}
	return rest[0], *o, true
}

// writeNew writes a file that must not exist yet.
func writeNew(path, content string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%s exists already: remove it or choose another with -o", path)
		}
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// cliExport: omacove export --owl <id>.jsx [-o file]. Writes the OWL file to stdout or -o.
func cliExport(configPath string, args []string, stdout, stderr io.Writer) int {
	file, out, ok := parseExchangeArgs("export", args, stderr)
	if !ok {
		fmt.Fprint(stderr, "usage: omacove export --owl <widget.jsx> [-o file.owl]\n")
		return 2
	}
	stderr = maskingWriter{stderr}
	if filepath.Ext(file) != WidgetExt {
		fmt.Fprintf(stderr, "FAILED: %s is not a widget (%s file)\n", file, WidgetExt)
		return 1
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintln(stderr, "FAILED:", err)
		return 1
	}
	id := strings.TrimSuffix(filepath.Base(file), WidgetExt)
	owl, w, err := exportOWL(id, string(raw))
	if err != nil {
		fmt.Fprintln(stderr, "FAILED:", err)
		return 1
	}
	// Vault values never leave: the export reads only names, and a value written into the
	// widget itself is refused.
	// Without the vault that check can't happen, so the export stops (fail closed).
	a, err := newApp(configPath, true)
	if err != nil {
		fmt.Fprintln(stderr, "FAILED: can't load OmaCove's settings and vault to make sure no vault value is exported:", err)
		return 1
	}
	setLogSecrets(a.PanelEnv())
	if maskSecrets(owl) != owl {
		fmt.Fprintln(stderr, "FAILED: the widget contains a vault value; use its variable ($NAME) and list the name in meta.vault")
		return 1
	}
	if out == "" {
		fmt.Fprint(stdout, owl)
	} else {
		if err := writeNew(out, owl); err != nil {
			fmt.Fprintln(stderr, "FAILED:", err)
			return 1
		}
		fmt.Fprintf(stdout, "Wrote %s (omalauncher widget %q, every %s)\n", out, w.ID, owlDuration(w.Refresh))
	}
	if len(w.Vault) > 0 {
		fmt.Fprintf(stderr, "note: the command reads %s – names only were exported; OWL secrets don't reach cmd(), so set them in omalauncher's Linux environment\n", varList(w.Vault))
	}
	return 0
}

// cliImport: omacove import --owl <file>.owl [-o file.jsx]. Writes a new widget into the widget
// folder (or -o); OmaCove asks before it runs, like any new widget.
func cliImport(configPath string, args []string, stdout, stderr io.Writer) int {
	file, out, ok := parseExchangeArgs("import", args, stderr)
	if !ok {
		fmt.Fprint(stderr, "usage: omacove import --owl <widget.owl> [-o file.jsx]\n")
		return 2
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintln(stderr, "FAILED:", err)
		return 1
	}
	w, jsx, err := importOWL(string(raw))
	if err != nil {
		fmt.Fprintln(stderr, "FAILED:", err)
		return 1
	}
	if out == "" {
		cfg, err := LoadConfig(configPath)
		if err != nil {
			fmt.Fprintln(stderr, "FAILED:", err)
			return 1
		}
		if err := os.MkdirAll(cfg.PanelsDir, 0o755); err != nil {
			fmt.Fprintln(stderr, "FAILED:", err)
			return 1
		}
		out = filepath.Join(cfg.PanelsDir, w.ID+WidgetExt)
	} else if filepath.Ext(out) != WidgetExt {
		fmt.Fprintf(stderr, "FAILED: %s: a widget is a %s file\n", out, WidgetExt)
		return 1
	}
	// The part of the file that comes from the OWL file, exactly as written (hidden characters
	// are refused on import, so what shows here is what is there); the rest is OmaCove's fixed
	// render of the exchange JSON.
	head := renderExchangeJSXHead(w)
	if !strings.HasPrefix(jsx, head) {
		fmt.Fprintln(stderr, "FAILED: internal error: the written file doesn't start with the shown code")
		return 1
	}
	if err := writeNew(out, jsx); err != nil {
		fmt.Fprintln(stderr, "FAILED:", err)
		return 1
	}
	fmt.Fprintf(stdout, "Imported %s as %s – NOT allowed yet: OmaCove shows it for approval before anything runs.\n", file, out)
	fmt.Fprintf(stdout, "Code written from the OWL file (then %d lines of OmaCove's fixed render):\n%s", strings.Count(jsx[len(head):], "\n"), indentLines(head, "  | "))
	fmt.Fprintf(stdout, "Command (every %s):\n%s\n", owlDuration(w.Refresh), indentLines(w.Command, "  "))
	for _, a := range w.Actions {
		if a.URL != "" {
			fmt.Fprintf(stdout, "Button %q opens %s\n", a.Label, a.URL)
		} else {
			fmt.Fprintf(stdout, "Button %q runs: %s\n", a.Label, a.Command)
		}
	}
	fmt.Fprintf(stdout, "Vault: %s (names only; nothing is granted until you allow it)\n", varList(w.Vault))
	return 0
}

func indentLines(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = prefix + l
		}
	}
	return strings.Join(lines, "\n")
}
