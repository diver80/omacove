package omacove

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// widgetCheck is what checking a widget found: `omacove check`, and the AI's own check
// before a widget it wrote is saved.
type widgetCheck struct {
	Meta       widgetMeta
	State      string // the state after one run, as JSON (shortened)
	MenuBar    string
	Status     string
	Command    string // the shell command, or "function" / ""
	Every      time.Duration
	CommandErr string // the command failed (the widget itself is fine)
	Dry        bool   // nothing ran: the code waits for the user's OK
	Err        error  // the widget is broken: it does not compile, load or render
}

// OK reports whether the widget works: it loads, renders, and its command ran.
func (c *widgetCheck) OK() bool { return c.Err == nil && c.CommandErr == "" }

// Problem is the error text for the AI's repair round, "" when there is none.
func (c *widgetCheck) Problem() string {
	switch {
	case c.Err != nil:
		return c.Err.Error()
	case c.CommandErr != "":
		return "the command failed: " + c.CommandErr
	}
	return ""
}

// Summary is a short line for logs and the AI run's result.
func (c *widgetCheck) Summary() string {
	if c.Err != nil {
		return "✗ " + c.Err.Error()
	}
	parts := []string{"✓ " + T("lädt und rendert")}
	if c.Command != "" {
		if c.Dry {
			parts = append(parts, T("Befehl läuft erst nach deiner Freigabe"))
		} else if c.CommandErr != "" {
			parts = append(parts, T("Befehl fehlgeschlagen: ")+c.CommandErr)
		} else {
			parts = append(parts, T("Befehl ok"))
		}
	}
	if c.MenuBar != "" {
		parts = append(parts, T("Menüleiste: ")+c.MenuBar)
	}
	if c.Status != "" {
		parts = append(parts, "Status: "+c.Status)
	}
	return strings.Join(parts, " · ")
}

// checkHost runs a checked widget's run() calls; it counts them so the check can wait.
// A dry host runs nothing: no run(), no fetch() – the AI's check of a widget it wrote,
// which nobody has allowed yet.
type checkHost struct {
	dir     string
	env     []string
	dry     bool
	mu      sync.Mutex
	pending int
	failed  string
}

func (h *checkHost) runWidgetCommand(id, cmd string) (string, error) {
	if h.dry {
		return "", errNotRunYet
	}
	if isMobile() {
		err := errors.New("shell commands and run() are not available on mobile; use fetch(url) with command = (dispatch) => ... instead")
		h.mu.Lock()
		if h.failed == "" {
			h.failed = err.Error()
		}
		h.mu.Unlock()
		return "", err
	}
	h.mu.Lock()
	h.pending++
	h.mu.Unlock()
	out, errText, exit := runWidgetShell(h.dir, h.env, cmd)
	h.mu.Lock()
	h.pending--
	if exit != 0 && strings.TrimSpace(out) == "" && h.failed == "" {
		h.failed = errText
	}
	h.mu.Unlock()
	if exit != 0 && strings.TrimSpace(out) == "" {
		return "", errors.New(errText)
	}
	return out, nil
}

func (h *checkHost) offline() bool        { return h.dry }
func (h *checkHost) openURL(string)       {}
func (h *checkHost) refreshWidget(string) {}

func (h *checkHost) busy() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pending > 0
}

// errNotRunYet is what run() answers in a dry check.
var errNotRunYet = errors.New("not run before the widget is allowed in OmaCove")

// checkWidget compiles a widget, loads it, runs its command once (in dir, with env) and
// renders it once headless. It never touches the desktop or the menu bar.
func checkWidget(ctx context.Context, dir, id, source string, env []string) *widgetCheck {
	return checkWidgetMode(ctx, dir, id, source, env, false)
}

// dryCheckWidget compiles, loads and renders a widget nobody has allowed yet (the AI's own
// answer) without running anything of it outside OmaCove's engine: no command, no run(),
// no fetch(), no vault. Its command runs once the user allowed the code.
func dryCheckWidget(ctx context.Context, dir, id, source string) *widgetCheck {
	return checkWidgetMode(ctx, dir, id, source, nil, true)
}

func checkWidgetMode(ctx context.Context, dir, id, source string, env []string, dry bool) *widgetCheck {
	res := &widgetCheck{Dry: dry}
	c := compileWidget(dir, id+WidgetExt, source)
	if c.Err != nil {
		res.Err = c.Err
		return res
	}
	host := &checkHost{dir: dir, env: env, dry: dry}
	l, err := loadWidgetLogic(id, c.Code, host)
	if err != nil {
		res.Err = err
		return res
	}
	defer l.close()
	res.Meta = l.meta()
	if err := l.runInit(); err != nil {
		res.Err = fmt.Errorf("init: %w", err)
		return res
	}
	shell, isFunc, every := l.commandInfo()
	res.Every = every
	switch {
	case isFunc:
		res.Command = "function"
		if err := l.runFunctionCommand(); err != nil {
			res.Err = fmt.Errorf("command: %w", err)
			return res
		}
	case shell != "":
		res.Command = shell
		if isMobile() {
			res.CommandErr = "shell commands are not available on mobile; use fetch(url) inside export const command = (dispatch) => ... instead"
			break
		}
		if dry {
			break // runs after the user's OK
		}
		out, errText, exit := runWidgetShell(dir, env, shell)
		l.commandRan(out, errText)
		if exit != 0 && strings.TrimSpace(out) == "" {
			res.CommandErr = errText
		}
	}
	// a function command's run() calls finish in the background: wait for them
	deadline := time.Now().Add(commandTimeout + time.Second)
	for host.busy() && time.Now().Before(deadline) && ctx.Err() == nil {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // the promise's then() runs after the command returned
	if res.CommandErr == "" {
		host.mu.Lock()
		res.CommandErr = host.failed
		host.mu.Unlock()
	}
	if err := l.renderCheck(); err != nil {
		res.Err = err
		return res
	}
	res.State = truncateStr(string(l.stateJSON()), 600)
	res.MenuBar = l.menubar()
	res.Status = l.status()
	return res
}
