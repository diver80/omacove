package omacove

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The omacove command for coding agents (and people) in the widget folder: check a widget,
// list the variables, read the log. AGENTS.md describes it. Secret values never show:
// what a command prints has them replaced by $NAME.

const cliUsage = `usage: omacove [-config file] <command>

  check <widget.jsx>      compile and load the widget, run its command once with the
                          variables and render it; prints the state, menu bar text and
                          status; exit code 1 when the widget fails
  vars                    the variables widgets get (names and descriptions, never values)
  log [-n 40] [id]        OmaCove's recent log lines, of one widget when an id is given
  export --owl <widget.jsx> [-o file.owl]
                          a data widget (meta.data "omacove-data/1") as an omalauncher
                          OWL widget; see docs/EXCHANGE.md
  import --owl <file.owl> [-o file.jsx]
                          an OWL widget made by export (its template) as a new widget
                          in the widget folder; OmaCove asks before it runs
  bar install             Linux (Omarchy): the menu bar items on the top bar, with text
  open [N | studio]       Linux: open the launcher, the Nth menu bar item or the main window
                          of the running app (or start it)
  help                    this text

Without a command, OmaCove starts as the menu bar app.
`

// RunCLI runs one of the commands above and returns the exit code: 0 done, 1 failed,
// 2 wrong arguments.
func RunCLI(configPath string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, cliUsage)
		return 2
	}
	switch args[0] {
	case "check":
		if len(args) != 2 {
			fmt.Fprint(stderr, "usage: omacove check <widget.jsx>\n")
			return 2
		}
		return cliCheck(configPath, args[1], stdout, stderr)
	case "vars":
		a, err := newApp(configPath, true)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, strings.TrimSpace(credentialCatalogText(a.Vault, a.Jira)))
		return 0
	case "log":
		fs := flag.NewFlagSet("log", flag.ContinueOnError)
		fs.SetOutput(stderr)
		n := fs.Int("n", 40, "number of lines")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 1 {
			return 2
		}
		lines, err := tailLog(*n, fs.Arg(0))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		for _, l := range lines {
			fmt.Fprintln(stdout, l)
		}
		return 0
	case "export":
		return cliExport(configPath, args[1:], stdout, stderr)
	case "import":
		return cliImport(configPath, args[1:], stdout, stderr)
	case "bar":
		return cliBar(configPath, args[1:], false, stdout, stderr)
	case "waybar":
		return cliBar(configPath, args[1:], true, stdout, stderr)
	case "open":
		fmt.Fprintln(stderr, "omacove open: on macOS, click the menu bar item")
		return 2
	case "help", "-h", "--help":
		fmt.Fprint(stdout, cliUsage)
		return 0
	}
	fmt.Fprintf(stderr, "omacove: unknown command %q\n\n%s", args[0], cliUsage)
	return 2
}

// maskingWriter writes with every secret value replaced by its variable's name.
type maskingWriter struct{ w io.Writer }

func (m maskingWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(m.w, maskSecrets(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// cliCheck runs a widget file once, as OmaCove would, and says what came out.
func cliCheck(configPath, file string, stdout, stderr io.Writer) int {
	stdout, stderr = maskingWriter{stdout}, maskingWriter{stderr} // an agent reads this
	if filepath.Ext(file) != WidgetExt {
		fmt.Fprintf(stderr, "FAILED: %s is not a widget: OmaCove widgets are %s files (Übersicht's format, see AGENTS.md)\n", file, WidgetExt)
		return 1
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintln(stderr, "FAILED:", err)
		return 1
	}
	id := strings.TrimSuffix(filepath.Base(file), WidgetExt)
	a, err := newApp(configPath, true)
	if err != nil {
		fmt.Fprintln(stderr, "FAILED:", err)
		return 1
	}
	spec := &PanelSpec{ID: id, Type: PanelTypeJSX, Source: string(raw)}
	// Real vault values only for exactly the code the user allowed in OmaCove, and only the
	// variables allowed with it. Any other file – new, changed, or from elsewhere – runs
	// with placeholders: $NAME stands for each value (an agent calls this without asking).
	dir, _ := filepath.Abs(filepath.Dir(file))
	full := a.PanelEnv()
	vars, declared := widgetVaultVars(spec)
	var env []string
	ap := readApprovals(approvalsPath(configPath))
	fp := sourceFingerprint(spec.Source)
	panelsDir, _ := filepath.Abs(a.Config.PanelsDir)
	approved := sameDir(dir, panelsDir) && ap.allowedFP(id, fp)
	if approved {
		env = onlyVariables(full, ap.vaultFor(id, fp))
	} else {
		for _, n := range vars {
			env = append(env, n+"=$"+n)
		}
	}
	res := checkWidget(context.Background(), dir, id, string(raw), env)
	if res.Err != nil {
		fmt.Fprintln(stderr, "FAILED:", res.Err)
		return 1
	}
	title := res.Meta.Title
	if title == "" {
		title = humanizeID(id)
	}
	fmt.Fprintf(stdout, "Widget: %s %s\n", res.Meta.Icon, title)
	switch {
	case res.Command == "function":
		fmt.Fprintln(stdout, "Command: a function (run() calls)")
	case res.Command != "":
		fmt.Fprintf(stdout, "Command: %s\n", firstLines(res.Command, 6, 200))
	default:
		fmt.Fprintln(stdout, "Command: none")
	}
	switch {
	case approved:
		fmt.Fprintf(stdout, "Vault: %s (allowed in OmaCove)\n", varList(ap.vaultFor(id, fp)))
	case declared:
		fmt.Fprintf(stdout, "Vault: %s (meta.vault) – NOT allowed in OmaCove yet: ran with placeholders $NAME instead of the values\n", varList(vars))
	default:
		fmt.Fprintf(stdout, "Vault: %s (names in the code; declare them in meta.vault) – NOT allowed in OmaCove yet: ran with placeholders $NAME instead of the values\n", varList(vars))
	}
	if res.Every > 0 {
		fmt.Fprintf(stdout, "Refresh: every %s\n", res.Every)
	} else {
		fmt.Fprintln(stdout, "Refresh: once")
	}
	fmt.Fprintf(stdout, "State after one run (secret values shown as $NAME):\n%s\n", res.State)
	fmt.Fprintf(stdout, "Menu bar: %q · status: %q\n", res.MenuBar, res.Status)
	if res.Every > 0 && res.Every < 2*time.Second && res.Command != "" && res.Command != "function" {
		fmt.Fprintln(stdout, "• note: the command runs every second; set refreshFrequency as slow as the data allows")
	}
	if res.CommandErr != "" {
		fmt.Fprintln(stderr, "FAILED: the command failed:", res.CommandErr)
		return 1
	}
	fmt.Fprintln(stdout, "OK – open OmaCove to see it rendered")
	return 0
}

// onlyVariables keeps the NAME=value entries of env whose NAME is in names.
func onlyVariables(env, names []string) []string {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	var out []string
	for _, kv := range env {
		if name, _, ok := strings.Cut(kv, "="); ok && want[name] {
			out = append(out, kv)
		}
	}
	return out
}

// varList prints variable names as $A, $B (or "none").
func varList(vars []string) string {
	if len(vars) == 0 {
		return "none"
	}
	return "$" + strings.Join(vars, ", $")
}

// sameDir reports whether a and b are the same folder (symlinks resolved).
func sameDir(a, b string) bool {
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
