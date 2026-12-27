package omacove

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"
)

// The widget engine runs the JSX widgets: per widget a loop that runs its command as
// often as its refreshFrequency asks and keeps its state (widget_logic.go), and the
// pages that show it (desktop, dashboard tile, popover, preview), which it serves from
// omacove:// and feeds with the state.

const widgetScheme = "omacove"

// widgetRun is a running widget.
type widgetRun struct {
	id    string
	fp    string // the fingerprint of the source it runs (approvals)
	held  bool   // its code is not allowed: nothing of it is loaded or run
	code  *compiledWidget
	logic *widgetLogic
	err   string // why it does not run: a compile or load error

	pages map[*mygo.Page]int // page → consecutive Eval failures (dropped at maxPageEvalFails)
	kick  chan struct{}
	stop  chan struct{}

	heldNoted bool
	lastBadge string
	lastState string
	lastErr   string
	lastMeta  widgetMeta
}

type widgetEngine struct {
	mu   sync.Mutex
	runs map[string]*widgetRun

	// Which widgets a page is for is fixed by OmaCove when it creates the page, never by
	// what the page requests later: the URL it is created with carries a one-time token
	// (mintPage) that binds the page that first presents it to those widgets (claimPage).
	tokens  map[string]*pageGrant          // token → the widgets it binds a page to
	bound   map[*mygo.Page]*pageGrant      // page → the grant it was created with
	bundles map[*mygo.Page]map[string]bool // page → the widgets whose code it was given (only grows)
	seq     uint64                         // order of minted tokens: the oldest open one goes first
}

// pageHost is what OmaCove created a page as, besides a widget's own page: the sidebar
// strip and the desktop layer are OmaCove's own pages and may make calls that are global
// for them (open any widget from the strip, switch the desktop mode).
type pageHost string

const (
	hostNone    pageHost = ""        // a widget's own page (tile, popover, flyout, preview, window)
	hostSidebar pageHost = "sidebar" // the sidebar strip: no widget's code runs in it
	hostDesktop pageHost = "desktop" // a desktop layer: OmaCove's page around the widgets of a display
)

// pageGrant is the set of widgets one page was created for.
type pageGrant struct {
	token string
	ids   map[string]bool
	host  pageHost
	seq   uint64
	page  *mygo.Page // the page that claimed it; nil until then
}

// maxOpenPageTokens bounds the tokens minted for pages that never loaded.
const maxOpenPageTokens = 256

// pageGone reports whether page pg was closed (its window or web view destroyed). A
// variable so that tests can use pages without a window.
var pageGone = func(pg *mygo.Page) bool {
	if wv := pg.WebView(); wv != nil {
		return wv.IsDestroyed()
	}
	w := pg.Window()
	return w == nil || w.IsDestroyed()
}

// mintPage returns a new token that binds the page created with it to the widgets ids.
func (e *widgetEngine) mintPage(ids []string) string { return e.mintHost(hostNone, ids) }

// mintHost returns a new token that binds the page created with it to host and the widgets ids.
func (e *widgetEngine) mintHost(host pageHost, ids []string) string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err) // no randomness: nothing safe to hand out
	}
	tok := hex.EncodeToString(raw[:])
	g := &pageGrant{token: tok, ids: map[string]bool{}, host: host}
	for _, id := range ids {
		g.ids[id] = true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tokens == nil {
		e.tokens = map[string]*pageGrant{}
	}
	e.sweepLocked()
	e.seq++
	g.seq = e.seq
	e.tokens[tok] = g
	return tok
}

// sweepLocked forgets the pages that were closed and, beyond maxOpenPageTokens tokens no
// page claimed yet, the oldest of those (leaving room for the one minted now). e.mu is held.
func (e *widgetEngine) sweepLocked() {
	for pg := range e.bound {
		if pageGone(pg) {
			e.releaseLocked(pg)
		}
	}
	var open []*pageGrant
	for _, g := range e.tokens {
		if g.page == nil {
			open = append(open, g)
		}
	}
	if n := len(open) - (maxOpenPageTokens - 1); n > 0 {
		sort.Slice(open, func(i, j int) bool { return open[i].seq < open[j].seq })
		for _, g := range open[:n] {
			delete(e.tokens, g.token)
		}
	}
}

// releasePage forgets page pg: its token, its grant and the code it was given. Called
// when its window closes; pages of web views are swept once they are destroyed.
func (e *widgetEngine) releasePage(pg *mygo.Page) {
	if e == nil || pg == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.releaseLocked(pg)
}

func (e *widgetEngine) releaseLocked(pg *mygo.Page) {
	if g := e.bound[pg]; g != nil {
		delete(e.tokens, g.token)
	}
	delete(e.bound, pg)
	delete(e.bundles, pg)
	for _, wr := range e.runs {
		delete(wr.pages, pg)
	}
}

// claimPage binds page pg to the widgets of token tok: the first page that presents a
// token owns it, and only that page may present it again (a reload). Presenting a new
// token rebinds the page (OmaCove loaded new content into it) and forgets its old token
// and the code it was given. ok is false for an unknown page or token, or a token another
// page owns.
func (e *widgetEngine) claimPage(pg *mygo.Page, tok string) (map[string]bool, bool) {
	return e.claimHost(pg, tok, hostNone)
}

// claimHost is claimPage for a route that serves the page of host: a token minted as
// another host is refused (a widget's page cannot turn itself into the sidebar).
func (e *widgetEngine) claimHost(pg *mygo.Page, tok string, want pageHost) (map[string]bool, bool) {
	if e == nil || pg == nil || tok == "" {
		return nil, false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	g := e.tokens[tok]
	if g == nil || (g.page != nil && g.page != pg) || g.host != want {
		return nil, false
	}
	if e.bound == nil {
		e.bound = map[*mygo.Page]*pageGrant{}
	}
	if old := e.bound[pg]; old != g {
		if old != nil {
			delete(e.tokens, old.token)
		}
		if e.bundles != nil {
			delete(e.bundles, pg)
		}
		e.bound[pg] = g
		g.page = pg
	}
	return g.ids, true
}

// bridgeNeed is what a WidgetBridge call needs of the page that makes it.
type bridgeNeed struct {
	widget   string   // it acts for this widget: the page must have been created for it
	approved bool     // and the widget's code must be allowed and run in that page
	anyCode  bool     // it acts for the page's widgets (no id): all code in the page allowed
	host     pageHost // or: it is global for this host, and only the host's page may make it
}

// bridgeAllows is the one check every WidgetBridge method that reads, runs, opens or
// changes something makes first: it resolves the calling page to what OmaCove created it
// for (never to an id the page passes) and refuses anything else. An unknown page is
// refused (fail closed).
func (a *App) bridgeAllows(ctx context.Context, method string, n bridgeNeed) error {
	pg := callerPage(ctx)
	e := a.eng
	if e == nil || pg == nil {
		return a.bridgeRefused(method, n, "unknown page")
	}
	e.mu.Lock()
	g := e.bound[pg]
	var host pageHost
	var serves, given bool
	var code []string
	if g != nil {
		host = g.host
		serves = host != hostSidebar && n.widget != "" && g.ids[n.widget]
		given = e.bundles[pg][n.widget]
		for id := range e.bundles[pg] {
			code = append(code, id)
		}
	}
	e.mu.Unlock()
	switch {
	case g == nil:
		return a.bridgeRefused(method, n, "page not created by OmaCove")
	case n.host != hostNone && host == n.host:
		return nil
	case n.widget != "":
		if !serves {
			return a.bridgeRefused(method, n, "page not created for this widget")
		}
		if n.approved && (!given || !a.widgetCodeAllowed(n.widget)) {
			return a.bridgeRefused(method, n, "widget not allowed")
		}
		return nil
	case n.anyCode:
		if host == hostSidebar || len(code) == 0 {
			return a.bridgeRefused(method, n, "no widget code runs in this page")
		}
		for _, id := range code {
			if !a.widgetCodeAllowed(id) {
				return a.bridgeRefused(method, n, "widget "+id+" not allowed")
			}
		}
		return nil
	}
	return a.bridgeRefused(method, n, "only for OmaCove's "+string(n.host)+" page")
}

// widgetCodeAllowed reports whether widget id's code is loaded and allowed as it is now.
func (a *App) widgetCodeAllowed(id string) bool {
	wr := a.eng.get(id)
	return wr != nil && !wr.held && a.widgetAllowed(id, wr.fp)
}

func (a *App) bridgeRefused(method string, n bridgeNeed, why string) error {
	logf("widget", "%s(%s) refused – %s", method, n.widget, why)
	return errors.New(method + " refused: " + why)
}

// noteBundle remembers that page pg was given the code of widget id (it was allowed then).
func (e *widgetEngine) noteBundle(pg *mygo.Page, id string) {
	if e == nil || pg == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if g := e.bound[pg]; g == nil || !g.ids[id] {
		return
	}
	if e.bundles == nil {
		e.bundles = map[*mygo.Page]map[string]bool{}
	}
	if e.bundles[pg] == nil {
		e.bundles[pg] = map[string]bool{}
	}
	e.bundles[pg][id] = true
}

// pageServes reports whether page pg was created for widget id.
func (e *widgetEngine) pageServes(pg *mygo.Page, id string) bool {
	if e == nil || pg == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	g := e.bound[pg]
	return g != nil && g.host != hostSidebar && g.ids[id]
}

// pageCallers tells who may be behind a call of page pg in the name of widget id: ok only
// when pg is known, was created for id and was given its code; others are the other widgets whose
// code runs in the same page (the desktop layer shows all widgets of a display in one
// page, one JavaScript context: any of them can call in the name of any other).
func (e *widgetEngine) pageCallers(pg *mygo.Page, id string) (others []string, ok bool) {
	if e == nil || pg == nil {
		return nil, false // unknown caller: refused, never unchecked
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if g := e.bound[pg]; g == nil || !g.ids[id] || !e.bundles[pg][id] {
		return nil, false
	}
	for o := range e.bundles[pg] {
		if o != id {
			others = append(others, o)
		}
	}
	sort.Strings(others)
	return others, true
}

func (e *widgetEngine) get(id string) *widgetRun {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.runs[id]
}

// sourceFingerprint identifies a widget's code: any change needs the user's OK again
// when it was not made in OmaCove.
func sourceFingerprint(src string) string {
	if strings.TrimSpace(src) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(src))
	return "jsx:" + hex.EncodeToString(sum[:])
}

// widgetWanted reports whether a widget runs: it shows somewhere.
func (a *App) widgetWanted(p *PanelSpec) bool {
	return p.Enabled || p.PinnedFloating || !p.DashboardOff || a.selectedPanelID.Peek() == p.ID ||
		(inSidebar(p) && a.Config.SidebarMode != SidebarOff)
}

// syncWidgets starts, reloads and stops the widgets' loops (main thread).
func (a *App) syncWidgets() {
	if a.eng == nil {
		a.eng = &widgetEngine{runs: map[string]*widgetRun{}}
	}
	alive := map[string]bool{}
	for _, p := range a.panels {
		if p.Type != PanelTypeJSX {
			continue
		}
		if !a.widgetWanted(p) && !a.widgetHasPages(p.ID) {
			continue
		}
		alive[p.ID] = true
		a.ensureWidget(p)
	}
	a.eng.mu.Lock()
	var gone []*widgetRun
	for id, wr := range a.eng.runs {
		if !alive[id] && len(wr.pages) == 0 {
			gone = append(gone, wr)
			delete(a.eng.runs, id)
		}
	}
	a.eng.mu.Unlock()
	for _, wr := range gone {
		wr.halt()
	}
	if a.desktop {
		a.syncDesktopLayers()
	}
}

func (a *App) widgetHasPages(id string) bool {
	if a.eng == nil {
		return false
	}
	a.eng.mu.Lock()
	defer a.eng.mu.Unlock()
	wr := a.eng.runs[id]
	return wr != nil && len(wr.pages) > 0
}

func (wr *widgetRun) halt() {
	if wr.stop != nil {
		close(wr.stop)
		wr.stop = nil
	}
	if wr.logic != nil {
		wr.logic.close()
	}
}

// ensureWidget runs p's current source: it compiles and starts it, or restarts it when
// the source changed. The pages of a changed widget reload.
func (a *App) ensureWidget(p *PanelSpec) *widgetRun {
	if a.eng == nil {
		a.eng = &widgetEngine{runs: map[string]*widgetRun{}}
	}
	fp := sourceFingerprint(p.Source)
	held := !a.widgetAllowed(p.ID, fp)
	a.eng.mu.Lock()
	wr := a.eng.runs[p.ID]
	if wr != nil && wr.fp == fp && wr.held == held {
		a.eng.mu.Unlock()
		return wr
	}
	var reload []*mygo.Page
	var pages map[*mygo.Page]int
	if wr != nil {
		for pg := range wr.pages {
			reload = append(reload, pg)
		}
		pages = wr.pages
	} else {
		pages = map[*mygo.Page]int{}
	}
	old := wr
	a.eng.mu.Unlock()

	// Compile and load before publishing wr into a.eng.runs so concurrent callers
	// (such as WidgetBridge.Dispatch) never observe a half-initialized widgetRun.
	wr = &widgetRun{id: p.ID, fp: fp, held: held, pages: pages, kick: make(chan struct{}, 1)}
	wr.code = compileWidget(a.Config.PanelsDir, p.ID+WidgetExt, p.Source)
	var logic *widgetLogic
	if held {
		// Not allowed yet: none of its code runs – not its top level, init or timers here,
		// and its pages get no bundle (widgetBundleScript). Allowing it starts it.
	} else if wr.code.Err != nil {
		wr.err = wr.code.Err.Error()
	} else if l, err := loadWidgetLogic(p.ID, wr.code.Code, a); err != nil {
		wr.err = err.Error()
	} else {
		wr.logic = l
		logic = l
		id := p.ID
		l.onState = func(st []byte) { a.pushWidgetState(id, st) }
		wr.lastMeta = l.meta()
		wr.stop = make(chan struct{})
	}

	a.eng.mu.Lock()
	if cur := a.eng.runs[p.ID]; cur != nil && cur != old {
		if cur.fp == fp && cur.held == held {
			a.eng.mu.Unlock()
			if logic != nil {
				logic.close()
			}
			return cur
		}
		old = cur
		reload = reload[:0]
		for pg := range cur.pages {
			reload = append(reload, pg)
		}
		wr.pages = cur.pages
	}
	a.eng.runs[p.ID] = wr
	a.eng.mu.Unlock()

	if old != nil {
		old.halt()
	}
	if logic != nil {
		go a.widgetLoop(wr, logic, wr.stop)
	}
	a.noteWidgetLoaded(p, wr)
	for _, pg := range reload {
		pg := pg
		go pg.Reload()
	}
	return wr
}

// noteWidgetLoaded takes the widget's meta into its panel, and its load error.
func (a *App) noteWidgetLoaded(p *PanelSpec, wr *widgetRun) {
	m := wr.lastMeta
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
	if m.Width >= 200 {
		p.Width = m.Width
	}
	if m.Height >= 120 {
		p.Height = m.Height
	}
	if wr.err != "" {
		p.LastRunError = wr.err
		p.Status = "crit"
		recordRun(p.ID, panelRun{At: time.Now(), Exit: -1, Err: firstLines(wr.err, 2, 200)})
	} else if strings.HasPrefix(p.LastRunError, p.ID) || strings.Contains(p.LastRunError, ".jsx:") {
		p.LastRunError = ""
	}
}

// widgetLoop runs the widget's command now and then as often as it asks, and when asked.
func (a *App) widgetLoop(wr *widgetRun, l *widgetLogic, stop chan struct{}) {
	shell, isFunc, every := l.commandInfo()
	if err := l.runInit(); err != nil {
		logf("widget", "%s: init: %v", wr.id, err)
	}
	var tick <-chan time.Time
	if every > 0 && (shell != "" || isFunc) {
		if every < time.Second {
			every = time.Second
		}
		t := time.NewTicker(every)
		defer t.Stop()
		tick = t.C
	}
	for {
		a.widgetRunOnce(wr, l, shell, isFunc)
		select {
		case <-stop:
			return
		case <-tick:
		case <-wr.kick:
		}
	}
}

func (a *App) widgetRunOnce(wr *widgetRun, l *widgetLogic, shell string, isFunc bool) {
	if !a.widgetAllowed(wr.id, wr.fp) {
		if !wr.heldNoted {
			wr.heldNoted = true
			l.commandRan("", T("Wartet auf deine Freigabe in OmaCove"))
			a.afterWidgetRun(wr, l, "")
		}
		return
	}
	wr.heldNoted = false
	var runErr string
	switch {
	case isFunc:
		if err := l.runFunctionCommand(); err != nil {
			runErr = withMigrationHint(err.Error(), a.approved.migrationHint(wr.id, wr.fp))
		}
	case shell != "":
		if isMobile() {
			if !wr.heldNoted {
				wr.heldNoted = true
				l.commandRan("", T("Shell-Befehle sind auf Mobilgeräten nicht verfügbar"))
				a.afterWidgetRun(wr, l, "")
			}
			return
		}
		start := time.Now()
		out, errText, exit := a.execWidgetShell(wr.id, wr.fp, shell)
		if exit != 0 {
			errText = withMigrationHint(errText, a.approved.migrationHint(wr.id, wr.fp))
		}
		l.commandRan(out, errText)
		run := panelRun{At: start, Duration: time.Since(start), Exit: exit, Output: maskSecrets(firstLines(out, 8, 200))}
		if errText != "" && strings.TrimSpace(out) == "" {
			run.Err = maskSecrets(errText)
			runErr = run.Err
		}
		recordRun(wr.id, run)
	}
	a.afterWidgetRun(wr, l, runErr)
}

// afterWidgetRun takes the widget's menu bar text and status into its panel, when they changed.
func (a *App) afterWidgetRun(wr *widgetRun, l *widgetLogic, runErr string) {
	badge, status := l.menubar(), l.status()
	if runErr != "" && status == "" {
		status = "crit"
	}
	if status == "" {
		status = "ok"
	}
	if badge == wr.lastBadge && status == wr.lastState && runErr == wr.lastErr {
		return
	}
	wr.lastBadge, wr.lastState, wr.lastErr = badge, status, runErr
	id := wr.id
	a.updateUI(func() {
		p := a.findPanel(id)
		if p == nil {
			return
		}
		prev := p.Status
		p.BadgeText = badge
		p.Status = status
		p.LastRunError = runErr
		p.LastUpdated = time.Now().Format("15:04:05")
		a.maybeNotifyStatusChange(p, prev)
		a.syncPanelViews(p)
	})
}

// execWidgetShell runs a command of the widget id running the code fp in the widgets
// folder, as Übersicht does, with the vault variables allowed with that code (none when
// it runs unapproved, in a trusted folder). It returns stdout, the error (stderr or exit
// code) and the exit code.
func (a *App) execWidgetShell(id, fp, cmdStr string) (out, errText string, exit int) {
	return runWidgetShell(a.Config.PanelsDir, a.widgetVaultEnv(id, fp), cmdStr)
}

// runWidgetShell runs a widget's shell command in the widget folder, with the vault's
// variables and the login shell's PATH; errText is set when it failed.
func runWidgetShell(dir string, extraEnv []string, cmdStr string) (out, errText string, exit int) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, scriptShell(), "-c", cmdStr)
	cmd.Dir = dir
	env := append(os.Environ(), extraEnv...)
	if p := loginShellPath(); p != "" {
		env = append(env, "PATH="+p)
	}
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out = stdout.String()
	if err != nil {
		exit = -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exit = ee.ExitCode()
		}
		errText = strings.TrimSpace(stderr.String())
		if ctx.Err() == context.DeadlineExceeded {
			errText = fmt.Sprintf(T("nach %d s abgebrochen"), int(commandTimeout.Seconds()))
		}
		if errText == "" {
			errText = fmt.Sprintf(T("Exit-Code %d"), exit)
		}
	}
	return out, errText, exit
}

// ---- logicHost: what a widget's code reaches from OmaCove's engine ----

func (a *App) runWidgetCommand(id, cmd string) (string, error) {
	return a.runWidgetCommandShared(id, cmd, nil)
}

// runWidgetCommandShared runs cmd for widget id with the vault variables of its grant that
// the grants of the widgets others (sharing its page) also hold.
func (a *App) runWidgetCommandShared(id, cmd string, others []string) (string, error) {
	if isMobile() {
		return "", errors.New(T("Shell-Befehle sind auf Mobilgeräten nicht verfügbar"))
	}
	wr := a.eng.get(id)
	if wr == nil || wr.held || !a.widgetAllowed(id, wr.fp) {
		return "", errors.New(T("Wartet auf deine Freigabe in OmaCove"))
	}
	env := a.widgetVaultEnv(id, wr.fp)
	for _, o := range others {
		ofp := ""
		if owr := a.eng.get(o); owr != nil && !owr.held {
			ofp = owr.fp
		}
		env = onlyVariables(env, a.approved.vaultFor(o, ofp))
	}
	out, errText, exit := runWidgetShell(a.Config.PanelsDir, env, cmd)
	if exit != 0 {
		if hint := a.approved.migrationHint(id, wr.fp); hint != "" {
			logf("widget", "%s: run() failed (exit %d) – %s", id, exit, hint)
			errText = withMigrationHint(errText, hint)
		}
	}
	if exit != 0 && strings.TrimSpace(out) == "" {
		return out, errors.New(errText)
	}
	return out, nil
}

func (a *App) openURL(url string) {
	if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "mailto:") {
		_ = mygo.Shell.OpenExternal(url)
	}
}

func (a *App) refreshWidget(id string) {
	if a.eng == nil {
		return
	}
	if wr := a.eng.get(id); wr != nil {
		select {
		case wr.kick <- struct{}{}:
		default:
		}
	}
}

// pushWidgetState sends a widget's new state to the pages showing it.
func (a *App) pushWidgetState(id string, st []byte) {
	a.eng.mu.Lock()
	wr := a.eng.runs[id]
	var pages []*mygo.Page
	if wr != nil {
		for pg := range wr.pages {
			pages = append(pages, pg)
		}
	}
	a.eng.mu.Unlock()
	if len(pages) == 0 {
		return
	}
	idJSON, _ := json.Marshal(id)
	js := fmt.Sprintf("window.__omacove && window.__omacove.state(%s, %s)", idJSON, st)
	for _, pg := range pages {
		pg := pg
		go func() {
			if _, err := pg.Eval(js); err != nil {
				a.noteWidgetPageEval(id, pg, false)
			} else {
				a.noteWidgetPageEval(id, pg, true)
			}
		}()
	}
}

const maxPageEvalFails = 3

// noteWidgetPageEval keeps a page registered across transient Eval failures (e.g. while
// reloading) and drops it only after maxPageEvalFails consecutive errors.
func (a *App) noteWidgetPageEval(id string, pg *mygo.Page, ok bool) {
	a.eng.mu.Lock()
	if wr := a.eng.runs[id]; wr != nil {
		if _, exists := wr.pages[pg]; exists {
			if ok {
				wr.pages[pg] = 0
			} else {
				wr.pages[pg]++
				if wr.pages[pg] >= maxPageEvalFails {
					delete(wr.pages, pg)
				}
			}
		}
	}
	a.eng.mu.Unlock()
}

// ---- the bridge the pages call (window.mygo.call("OmaCove.…")) ----

// WidgetBridge is what widget pages call.
type WidgetBridge struct{ a *App }

// widgetRect is a rectangle a page reports, in its window's DIPs.
type widgetRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Hello registers the calling page for widget id and returns the widget's state.
func (b *WidgetBridge) Hello(ctx context.Context, id string) (json.RawMessage, error) {
	a := b.a
	pg := callerPage(ctx)
	if err := a.bridgeAllows(ctx, "Hello", bridgeNeed{widget: id, approved: true}); err != nil {
		return nil, err // its state is not for others
	}
	var st []byte
	mygo.RunOnMain(func() {
		p := a.findPanel(id)
		if p == nil || p.Type != PanelTypeJSX {
			return
		}
		wr := a.ensureWidget(p)
		a.eng.mu.Lock()
		if pg != nil {
			wr.pages[pg] = 0
		}
		a.eng.mu.Unlock()
		if wr.logic != nil {
			st = wr.logic.stateJSON()
		}
	})
	if st == nil {
		return json.RawMessage("null"), nil
	}
	return json.RawMessage(st), nil
}

// Run runs a command for widget id (uebersicht's run) and returns its output. Only a page
// that was served widget id may run commands as it: the code of one widget must not borrow
// another's vault variables.
func (b *WidgetBridge) Run(ctx context.Context, id, cmd string) (string, error) {
	return b.a.runFromPage(callerPage(ctx), id, cmd)
}

// runFromPage runs cmd for widget id, called by page pg. Only a page that shows widget id
// and was given its code may run it, and an unknown page none (fail closed). A page that
// runs the code of several widgets (the desktop layer) cannot tell which of them called:
// the command then gets only the vault variables every widget in that page was granted,
// so that no widget borrows another's grant.
func (a *App) runFromPage(pg *mygo.Page, id, cmd string) (string, error) {
	if a.eng == nil {
		return "", errors.New("no widgets")
	}
	others, ok := a.eng.pageCallers(pg, id)
	if !ok {
		logf("widget", "%s: run() refused – the calling page does not show this widget's code", id)
		return "", errors.New("this page does not run widget " + id)
	}
	return a.runWidgetCommandShared(id, cmd, others)
}

// Dispatch hands an event of a page to the widget's updateState.
func (b *WidgetBridge) Dispatch(ctx context.Context, id string, event json.RawMessage) error {
	if err := b.a.bridgeAllows(ctx, "Dispatch", bridgeNeed{widget: id, approved: true}); err != nil {
		return err
	}
	wr := b.a.eng.get(id)
	if wr == nil || wr.logic == nil {
		return nil
	}
	return wr.logic.dispatch(event)
}

// Log records what a widget page reports: errors of its scripts.
func (b *WidgetBridge) Log(id, msg string) {
	logf("widget", "%s (page): %s", id, truncateStr(msg, 400))
}

// Refresh runs the widget's command now: only the page's own, allowed widget.
func (b *WidgetBridge) Refresh(ctx context.Context, id string) error {
	if err := b.a.bridgeAllows(ctx, "Refresh", bridgeNeed{widget: id, approved: true}); err != nil {
		return err
	}
	b.a.refreshWidget(id)
	return nil
}

// Open opens a link of a widget in the browser.
// Only a widget page whose code is all allowed may (openURL itself takes only http(s) and mailto).
func (b *WidgetBridge) Open(ctx context.Context, url string) error {
	if err := b.a.bridgeAllows(ctx, "Open", bridgeNeed{anyCode: true}); err != nil {
		return err
	}
	b.a.openURL(url)
	return nil
}

// Regions tells the desktop layer where its widgets are: only there it takes the mouse.
func (b *WidgetBridge) Regions(ctx context.Context, rects []widgetRect) error {
	if err := b.a.bridgeAllows(ctx, "Regions", bridgeNeed{host: hostDesktop}); err != nil {
		return err
	}
	w := mygo.CallerWindow(ctx)
	if w == nil {
		return nil
	}
	out := make([]mygo.Rectangle, 0, len(rects))
	for _, r := range rects {
		out = append(out, mygo.Rectangle{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height})
	}
	a := b.a
	mygo.RunOnMain(func() {
		a.setDesktopLayerRects(w, out)
	})
	return nil
}

// Move keeps where the user put a widget on the desktop (⌥-drag or edit mode).
// It changes only where the page's own widget sits (also a held one: it runs nothing).
func (b *WidgetBridge) Move(ctx context.Context, id string, x, y int) error {
	a := b.a
	if err := a.bridgeAllows(ctx, "Move", bridgeNeed{widget: id}); err != nil {
		return err
	}
	a.updateUI(func() {
		p := a.findPanel(id)
		if p == nil {
			return
		}
		p.DesktopPos = &widgetPos{X: x, Y: y}
		_ = SavePanel(a.Config.PanelsDir, p)
		a.refreshDesktopLayerKey(p)
	})
	return nil
}

// SetDesktopMode switches the desktop overlay between normal, peek and edit mode.
// Global for the desktop: only a desktop layer page may.
func (b *WidgetBridge) SetDesktopMode(ctx context.Context, peek, edit bool) error {
	a := b.a
	if err := a.bridgeAllows(ctx, "SetDesktopMode", bridgeNeed{host: hostDesktop}); err != nil {
		return err
	}
	mygo.RunOnMain(func() {
		a.setDesktopMode(peek, edit)
	})
	return nil
}

// ---- omacove:// ----

// InstallWidgetEngine registers the omacove:// scheme and the bridge; call it before the app runs.
func InstallWidgetEngine(a *App) {
	if a.eng == nil {
		a.eng = &widgetEngine{runs: map[string]*widgetRun{}}
	}
	mygo.BindAs("OmaCove", &WidgetBridge{a: a})
	if err := protocol.HandleFunc(widgetScheme, a.serveWidgets); err != nil {
		logf("widget", "omacove:// not registered: %v", err)
	}
}

// widgetURL is the page of one widget; mode is tile, popover, flyout (the sidebar's),
// preview or window. Each call mints the token that binds the page created with it to
// widget id: use it for one new page (or one LoadURL) only.
func (a *App) widgetURL(id, mode, version string) string {
	tok := a.engine().mintPage([]string{id})
	return fmt.Sprintf("%s://w/widget/%s?mode=%s&v=%s&t=%s", widgetScheme, url.PathEscape(id), url.QueryEscape(mode), url.QueryEscape(version), tok)
}

// desktopURL is the desktop layer page of display n, bound to the widgets ids.
func (a *App) desktopURL(n int, key string, ids []string) string {
	tok := a.engine().mintHost(hostDesktop, ids)
	return fmt.Sprintf("%s://w/desktop/%d?v=%s&t=%s", widgetScheme, n, url.QueryEscape(key), tok)
}

func (a *App) engine() *widgetEngine {
	if a.eng == nil {
		a.eng = &widgetEngine{runs: map[string]*widgetRun{}}
	}
	return a.eng
}

func (a *App) serveWidgets(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	switch {
	case strings.HasPrefix(p, "rt/"):
		name := path.Base(p)
		b, err := widgetRT.ReadFile("widgetrt/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(b)
	case strings.HasPrefix(p, "widget/"):
		id := strings.TrimPrefix(p, "widget/")
		mode := r.URL.Query().Get("mode")
		if mode == "" {
			mode = "tile"
		}
		// only the page OmaCove created for this widget gets its document: a widget's
		// code cannot load another widget into its own page to act as that one
		if ids, ok := a.eng.claimPage(callerPage(r.Context()), r.URL.Query().Get("t")); !ok || !ids[id] {
			logf("widget", "%s: page refused – not created for this widget", id)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var doc string
		mygo.RunOnMain(func() { doc = a.widgetDocument(mode, []string{id}, nil) })
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(doc))
	case p == "sidebar":
		if _, ok := a.eng.claimHost(callerPage(r.Context()), r.URL.Query().Get("t"), hostSidebar); !ok {
			logf("widget", "sidebar: page refused – not created as the sidebar")
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var doc string
		mygo.RunOnMain(func() { doc = a.sidebarDocument() })
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(doc))
	case strings.HasPrefix(p, "desktop/"):
		var n int
		fmt.Sscanf(strings.TrimPrefix(p, "desktop/"), "%d", &n)
		grant, ok := a.eng.claimHost(callerPage(r.Context()), r.URL.Query().Get("t"), hostDesktop)
		if !ok {
			logf("widget", "desktop %d: page refused – not created as this layer", n)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var doc string
		mygo.RunOnMain(func() {
			all, pos := a.desktopWidgets(n)
			var ids []string
			for _, id := range all {
				if grant[id] { // the layer was created for these; newer ones come with a new URL
					ids = append(ids, id)
				}
			}
			doc = a.widgetDocument("desktop", ids, pos)
		})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(doc))
	case strings.HasPrefix(p, "bundle/"):
		id := strings.TrimSuffix(strings.TrimPrefix(p, "bundle/"), ".js")
		pg := callerPage(r.Context())
		if !a.eng.pageServes(pg, id) {
			logf("widget", "%s: code refused – the page was not created for this widget", id)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		var js string
		mygo.RunOnMain(func() { js = a.widgetBundleScript(id) })
		if strings.Contains(js, widgetRegisterCall) {
			a.eng.noteBundle(pg, id) // its code now runs in that page
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(js))
	case strings.HasPrefix(p, "files/"):
		a.serveWidgetFile(w, r, strings.TrimPrefix(p, "files/"))
	default:
		http.NotFound(w, r)
	}
}

// serveWidgetFile serves a file of the widget folder (images and data a widget's page
// loads). Links are followed only within the folder: the file is opened through an
// os.Root of the folder, which refuses any path or link that leads out of it, and the
// opened file is what is served (no second lookup between check and read). Hidden files
// and OmaCove's vault and approval files are refused.
func (a *App) serveWidgetFile(w http.ResponseWriter, r *http.Request, rel string) {
	f, err := openWidgetFile(a.Config.PanelsDir, rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}

// openWidgetFile opens rel inside the widget folder dir, or fails.
func openWidgetFile(dir, rel string) (*os.File, error) {
	rel = path.Clean("/" + rel)[1:]
	if rel == "" {
		return nil, fs.ErrNotExist
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return nil, fs.ErrPermission
		}
	}
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	// where the name leads, links resolved: it must stay in the folder, not be hidden and
	// not be OmaCove's vault or approvals
	real, err := filepath.EvalSymlinks(filepath.Join(base, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	inside, err := filepath.Rel(base, real)
	if err != nil || inside == "." || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) || filepath.IsAbs(inside) {
		return nil, fs.ErrPermission
	}
	for _, part := range strings.Split(inside, string(filepath.Separator)) {
		if strings.HasPrefix(part, ".") {
			return nil, fs.ErrPermission
		}
	}
	if isSecretStoreFile(real) || isSecretStoreFile(rel) {
		return nil, fs.ErrPermission
	}
	// open the resolved path through an os.Root of the folder: should a component have been
	// swapped for a link since the check, the open refuses to leave the folder (no TOCTOU)
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(inside)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err != nil || isSecretStoreFile(fi.Name()) {
		f.Close()
		return nil, fs.ErrPermission
	}
	return f, nil
}

// widgetRegisterCall is how a bundle hands its code to the page runtime (widgetrt/runtime.js);
// the bundle route binds a page to a widget only when the script it serves makes this call.
const widgetRegisterCall = "window.__omacove.register("

// widgetBundleScript registers a widget's compiled code with the page's runtime.
func (a *App) widgetBundleScript(id string) string {
	idJSON, _ := json.Marshal(id)
	p := a.findPanel(id)
	if p == nil || p.Type != PanelTypeJSX {
		return fmt.Sprintf("window.__omacove.failed(%s, %q);", idJSON, "no such widget")
	}
	if !a.widgetAllowed(id, sourceFingerprint(p.Source)) {
		// its code waits for the user's OK: the page gets none of it (its render could fetch())
		msg, _ := json.Marshal(T("Wartet auf deine Freigabe in OmaCove"))
		return fmt.Sprintf("window.__omacove.failed(%s, %s);", idJSON, msg)
	}
	c := compileWidget(a.Config.PanelsDir, id+WidgetExt, p.Source)
	if c.Err != nil {
		msg, _ := json.Marshal(c.Err.Error())
		return fmt.Sprintf("window.__omacove.failed(%s, %s);", idJSON, msg)
	}
	return fmt.Sprintf(widgetRegisterCall+"%s, function () {\n%s\nreturn %s;\n});\n", idJSON, c.Code, widgetGlobalName)
}

// widgetDocument is the page of the widgets ids in mode (desktop: all of one display).
func (a *App) widgetDocument(mode string, ids []string, positions map[string]widgetPos) string {
	cfg := map[string]any{"mode": mode, "positions": positions}
	if mode == "desktop" {
		cfg["peek"] = a.desktopPeek
		cfg["edit"] = a.desktopEdit
		cfg["grid"] = desktopGridSize
		cfg["labels"] = map[string]string{
			"peekTitle": T("Desktop-Widgets"),
			"editTitle": T("Widgets ziehen · Shift für frei"),
			"arrange":   T("Anordnen"),
			"done":      T("Fertig"),
			"unpin":     T("Vom Desktop nehmen"),
		}
	}
	if mode == "flyout" {
		cfg["labels"] = map[string]string{
			"refresh": T("Jetzt aktualisieren"),
			"desktop": T("Auf dem Desktop zeigen / vom Desktop nehmen"),
			"studio":  T("In OmaCove öffnen"),
		}
	}
	cfgJSON, _ := json.Marshal(cfg)
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>" + html.EscapeString(strings.Join(ids, ", ")) + "</title><style>")
	b.WriteString(themeCSS(a.Config.Theme))
	b.WriteString(widgetBaseCSS)
	b.WriteString("</style><script>window.__omacoveConfig = " + string(cfgJSON) + ";</script>")
	b.WriteString(`</head><body class="mode-` + html.EscapeString(mode) + `"><div id="root"></div>`)
	for _, f := range []string{"preact.js", "hooks.js", "compat.js", "ub.js", "runtime.js"} {
		// Relative paths resolve against omacove://w/ on desktop and https://w.omacove.localhost/ on Android/Windows.
		b.WriteString(`<script src="/rt/` + f + `"></script>`)
	}
	for _, id := range ids {
		v := ""
		if p := a.findPanel(id); p != nil {
			v = sourceFingerprint(p.Source)
			if len(v) > 16 {
				v = v[len(v)-12:]
			}
		}
		b.WriteString(`<script src="/bundle/` + html.EscapeString(url.PathEscape(id)) + `.js?v=` + v + `"></script>`)
	}
	b.WriteString("</body></html>")
	return b.String()
}

const widgetBaseCSS = `
html, body { margin: 0; padding: 0; background: transparent; color: var(--fg);
  font: 13px/1.4 -apple-system, BlinkMacSystemFont, "SF Pro Text", "Inter", "Helvetica Neue", sans-serif;
  -webkit-font-smoothing: antialiased; }
* { box-sizing: border-box; }
#root { position: relative; }
.ub-desktop { position: absolute; }
.ub-inline { position: relative !important; top: auto !important; left: auto !important;
  right: auto !important; bottom: auto !important; margin: 0 !important; transform: none !important;
  max-width: 100%; }
body.mode-desktop { width: 100vw; height: 100vh; overflow: hidden; user-select: none; cursor: default;
  transition: background .16s ease; }
body.mode-desktop #root { position: static; }
body.mode-desktop.mode-peek { background: rgba(0, 0, 0, .24); }
body.mode-desktop.mode-edit {
  background-color: rgba(0, 0, 0, .30);
  background-image: radial-gradient(color-mix(in srgb, var(--fg) 22%, transparent) 1px, transparent 1px);
  background-size: 16px 16px;
}
body.mode-desktop.mode-edit .ub-desktop {
  cursor: grab;
  outline: 1.5px dashed color-mix(in srgb, var(--accent) 70%, transparent);
  outline-offset: 4px;
  border-radius: 14px;
}
body.mode-desktop.mode-edit .ub-desktop:active { cursor: grabbing; }
.ub-unpin { display: none; position: absolute; top: -9px; right: -9px; width: 20px; height: 20px;
  border-radius: 50%; border: 1px solid var(--border); background: var(--surface); color: var(--fg);
  font-size: 13px; line-height: 1; padding: 0; align-items: center; justify-content: center;
  box-shadow: 0 2px 6px rgba(0,0,0,.35); cursor: pointer; z-index: 20; }
.ub-unpin:hover { background: var(--red); color: #fff; border-color: var(--red); }
body.mode-desktop.mode-edit .ub-unpin { display: flex; }
#omacove-desktop-bar { position: fixed; top: 14px; left: 50%; transform: translateX(-50%);
  display: none; align-items: center; gap: 10px; padding: 6px 8px 6px 14px; border-radius: 999px;
  background: color-mix(in srgb, var(--bg) 88%, transparent); border: 1px solid var(--border);
  -webkit-backdrop-filter: blur(22px) saturate(160%); backdrop-filter: blur(22px) saturate(160%);
  box-shadow: 0 8px 28px rgba(0,0,0,.38); color: var(--fg); font-size: 12px; z-index: 50; }
body.mode-desktop.mode-peek #omacove-desktop-bar,
body.mode-desktop.mode-edit #omacove-desktop-bar { display: flex; }
#omacove-desktop-bar .label { color: var(--muted); white-space: nowrap; }
#omacove-desktop-bar button { border: 0; border-radius: 999px; padding: 4px 11px; font: inherit;
  font-size: 11.5px; font-weight: 500; background: color-mix(in srgb, var(--fg) 12%, transparent);
  color: var(--fg); cursor: pointer; }
#omacove-desktop-bar button:hover { background: color-mix(in srgb, var(--fg) 20%, transparent); }
#omacove-desktop-bar button.primary { background: var(--accent); color: var(--bg); }
#omacove-desktop-bar button.primary:hover { filter: brightness(1.08); }
body.mode-tile { min-height: 100vh; padding: 2px 14px 12px; background: var(--bg); overflow: auto; }
/* on the dashboard, in the popover and a window OmaCove draws the frame: the widget's box
   fills it, without its own border, background and fixed width */
body.mode-tile .ub-inline, body.mode-popover .ub-inline, body.mode-window .ub-inline {
  width: auto !important; min-width: 0 !important; max-width: none !important; padding: 0 !important;
  background: transparent !important; border-color: transparent !important; box-shadow: none !important;
  -webkit-backdrop-filter: none !important; backdrop-filter: none !important; }
body.mode-popover, body.mode-window { padding: 14px; background: var(--bg); overflow: auto; }
/* next to the sidebar the widget looks as on the desktop: its own card, nothing around it */
body.mode-flyout { background: transparent; overflow: hidden; }
body.mode-flyout #root { display: inline-block; }
body.mode-flyout .ub-inline { max-width: none; }
body.mode-flyout .omacove-card { min-width: 240px; padding: 14px 16px 16px; color: var(--fg);
  background: color-mix(in srgb, var(--bg) 94%, transparent); border: 1px solid var(--border); border-radius: 14px; }
.omacove-tools { position: fixed; top: 6px; right: 6px; display: flex; gap: 2px; opacity: 0;
  transition: opacity .15s ease; z-index: 10; }
body:hover .omacove-tools { opacity: 1; }
.omacove-tools button { width: 24px; height: 22px; border: 0; border-radius: 6px; padding: 0; font-size: 12px;
  background: color-mix(in srgb, var(--surface) 92%, transparent); color: var(--muted); cursor: default; }
.omacove-tools button:hover { color: var(--fg); background: var(--surface); }
.omacove-tools button.on { color: var(--accent); }
body.mode-preview { min-height: 100vh; padding: 14px; background: var(--bg); overflow: auto; }
.ub-dragging { outline: 2px dashed var(--accent); outline-offset: 4px; opacity: .9; }
.omacove-output { white-space: pre-wrap; font: 12px/1.45 ui-monospace, "SF Mono", Menlo, monospace; }
.omacove-error { background: rgba(247, 118, 142, .14); border: 1px solid var(--red); color: var(--fg);
  border-radius: 10px; padding: 10px 12px; max-width: 520px; font-size: 12px; }
.omacove-error pre { white-space: pre-wrap; margin: 6px 0 0; font: 11px/1.4 ui-monospace, Menlo, monospace; color: var(--red); }
`

// ---- files ----

// widgetPos is where the user put a widget on the desktop.
type widgetPos struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// readWidgetSources reads the widget files of dir: id → source.
func readWidgetSources(dir string) map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), WidgetExt) || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		out[strings.TrimSuffix(e.Name(), WidgetExt)] = string(b)
	}
	return out
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// reloadWidgetPages reloads every page that shows a widget: after the theme changed.
func (a *App) reloadWidgetPages() {
	if a.eng == nil {
		return
	}
	seen := map[*mygo.Page]bool{}
	a.eng.mu.Lock()
	for _, wr := range a.eng.runs {
		for pg := range wr.pages {
			seen[pg] = true
		}
	}
	a.eng.mu.Unlock()
	for pg := range seen {
		go pg.Reload()
	}
	if a.desktop {
		a.reloadDesktopLayers()
	}
}

// withMigrationHint adds the hint of a widget taken over from before (migrationHint) to the
// error of its failed run, so that the widget and its detail view say why it may fail.
func withMigrationHint(errText, hint string) string {
	if hint == "" || strings.Contains(errText, hint) {
		return errText
	}
	if strings.TrimSpace(errText) == "" {
		return hint
	}
	return errText + "\n" + hint
}

// callerPage is mygo.CallerPage; tests stand in for the page a request comes from.
var callerPage = mygo.CallerPage
