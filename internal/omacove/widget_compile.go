package omacove

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
)

// Widgets are Übersicht-style JSX files: one file per widget in the widgets folder, which
// exports command, refreshFrequency, render, className and, optionally, updateState,
// initialState and init, plus OmaCove's meta, menubar and status. esbuild (pure Go) turns
// a file into a script; no Node.js is needed.

//go:embed widgetrt/*.js widgetrt/LICENSE-preact
var widgetRT embed.FS

func rtFile(name string) string {
	b, err := widgetRT.ReadFile("widgetrt/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// WidgetExt is the extension of widget files.
const WidgetExt = ".jsx"

// widgetGlobalName is the variable the compiled bundle assigns the widget's exports to.
const widgetGlobalName = "__w"

// moduleGlobals maps the modules a widget may import to what the runtime provides.
var moduleGlobals = map[string]string{
	"uebersicht":       "globalThis.__ubFor(globalThis.__currentWidget)",
	"omacove":          "globalThis.__ubFor(globalThis.__currentWidget)",
	"omamac":           "globalThis.__ubFor(globalThis.__currentWidget)", // its name before the rename
	"react":            "globalThis.React",
	"react-dom":        "globalThis.React",
	"react-dom/client": "globalThis.React",
	"preact/compat":    "globalThis.React",
	"preact":           "globalThis.React",
	"preact/hooks":     "globalThis.React",
}

var runtimeModules = api.Plugin{
	Name: "omamac-runtime",
	Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `^(uebersicht|omacove|omamac|react|react-dom|react-dom/client|preact|preact/compat|preact/hooks)$`},
			func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{Path: args.Path, Namespace: "omamac-rt"}, nil
			})
		b.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "omamac-rt"},
			func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				src := "module.exports = " + moduleGlobals[args.Path] + ";"
				return api.OnLoadResult{Contents: &src, Loader: api.LoaderJS}, nil
			})
	},
}

// compiledWidget is a widget file turned into a script.
type compiledWidget struct {
	Code string // assigns the exports to __w
	Hash string // of the source
	Err  error  // compile errors, with file:line
}

var compileCache = struct {
	sync.Mutex
	m map[string]*compiledWidget // by dir + source hash
}{m: map[string]*compiledWidget{}}

// compileWidget bundles the source of a widget (its imports resolved from dir).
func compileWidget(dir, name, source string) *compiledWidget {
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(source)))[:16]
	key := dir + "\x00" + name + "\x00" + sum
	compileCache.Lock()
	if c, ok := compileCache.m[key]; ok {
		compileCache.Unlock()
		return c
	}
	compileCache.Unlock()

	res := api.Build(api.BuildOptions{
		Stdin: &api.StdinOptions{
			Contents:   source,
			ResolveDir: dir,
			Sourcefile: name,
			Loader:     api.LoaderJSX,
		},
		Bundle:      true,
		Write:       false,
		Format:      api.FormatIIFE,
		GlobalName:  widgetGlobalName,
		Target:      api.ES2020,
		JSX:         api.JSXTransform,
		JSXFactory:  "React.createElement",
		JSXFragment: "React.Fragment",
		Charset:     api.CharsetUTF8,
		LogLevel:    api.LogLevelSilent,
		Plugins:     []api.Plugin{runtimeModules},
		Loader: map[string]api.Loader{
			".js": api.LoaderJSX, ".jsx": api.LoaderJSX, ".ts": api.LoaderTS, ".tsx": api.LoaderTSX,
			".json": api.LoaderJSON, ".css": api.LoaderText, ".txt": api.LoaderText, ".svg": api.LoaderText,
		},
	})
	c := &compiledWidget{Hash: sum}
	if len(res.Errors) > 0 {
		c.Err = fmt.Errorf("%s", formatBuildMessages(res.Errors))
	} else if len(res.OutputFiles) > 0 {
		c.Code = string(res.OutputFiles[0].Contents)
	} else {
		c.Err = fmt.Errorf("esbuild produced no output")
	}
	compileCache.Lock()
	if len(compileCache.m) > 200 {
		compileCache.m = map[string]*compiledWidget{}
	}
	compileCache.m[key] = c
	compileCache.Unlock()
	return c
}

func formatBuildMessages(msgs []api.Message) string {
	var b strings.Builder
	for i, m := range msgs {
		if i >= 5 {
			fmt.Fprintf(&b, "… %d more\n", len(msgs)-i)
			break
		}
		if m.Location != nil {
			fmt.Fprintf(&b, "%s:%d:%d: %s\n", filepath.Base(m.Location.File), m.Location.Line, m.Location.Column+1, m.Text)
			if t := strings.TrimRight(m.Location.LineText, " \t"); t != "" {
				fmt.Fprintf(&b, "    %s\n", strings.TrimSpace(t))
			}
		} else {
			fmt.Fprintf(&b, "%s\n", m.Text)
		}
	}
	return strings.TrimSpace(b.String())
}
