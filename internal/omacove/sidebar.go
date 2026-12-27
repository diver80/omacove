package omacove

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// The sidebar is a strip at the right edge of the main display with an icon per widget
// (and per built-in module): under each its menu bar text, a dot when it warns. A click
// opens the widget next to the strip, as it looks on the desktop; a click elsewhere
// closes it. It shows as the pointer rests at the edge (SidebarAuto), always, or by its
// shortcut. It is a transparent window above the others that takes the mouse only
// where the strip is (SetInputRegion); OmaCove watches the pointer itself, so no hidden
// window at the edge swallows clicks there.

// Sidebar modes (Config.SidebarMode).
const (
	SidebarAuto   = "auto"
	SidebarAlways = "always"
	SidebarHotkey = "hotkey"
	SidebarOff    = "off"
)

const (
	sidebarWinWidth   = 300 // the strip and, left of it, room for the names of its icons
	sidebarStripWidth = 62
	sidebarMargin     = 6 // between the strip and the screen's edge
	sidebarItemHeight = 58
	sidebarPad        = 8
	sidebarFooter     = 84 // desktop peek + OmaCove buttons under the icons
	sidebarEdge       = 3  // how near the edge the pointer must be, in DIPs
	sidebarRevealWait = 180 * time.Millisecond
	sidebarHideWait   = 450 * time.Millisecond
	sidebarHotkeyWait = 4 * time.Second // shown by the shortcut, the pointer never came
)

type sidebarState struct {
	win     *mygo.Window
	pageKey string // the theme its page was loaded with
	items   string // the icons' JSON the page has
	display mygo.Display
	bounds  mygo.Rectangle
	stop    chan struct{}

	shown   bool
	entered bool // the pointer was on the strip since it showed
	edgeAt  time.Time
	awayAt  time.Time
	shownAt time.Time

	flyout   *mygo.Window
	flyoutID string

	shortcut       string // registered
	displaysHooked bool
}

// sidebarItem is an icon of the sidebar, as its page gets it.
type sidebarItem struct {
	ID     string `json:"id"`
	Icon   string `json:"icon"`
	Title  string `json:"title"`
	Badge  string `json:"badge,omitempty"` // under the icon: the menu bar text's first part
	Full   string `json:"full,omitempty"`  // all of it, in the icon's tooltip
	Status string `json:"status,omitempty"`
}

// inSidebar reports whether p has an icon in the sidebar: what the user chose, else
// every widget, and the modules that show in the menu bar or on the dashboard.
func inSidebar(p *PanelSpec) bool {
	if p.Sidebar != nil {
		return *p.Sidebar
	}
	if p.Type == PanelTypeJSX {
		return true
	}
	return p.BuiltinKind != "" && (p.Enabled || !p.DashboardOff)
}

// sidebarPanels are the panels in the sidebar, in the dashboard's order.
func (a *App) sidebarPanels() []*PanelSpec {
	var out []*PanelSpec
	seen := map[string]bool{}
	for _, id := range a.Config.DashboardOrder {
		if p := a.findPanel(id); p != nil && !seen[id] {
			seen[id] = true
			if inSidebar(p) {
				out = append(out, p)
			}
		}
	}
	// the rest: widgets first, then the modules
	for _, jsx := range []bool{true, false} {
		for _, p := range a.panels {
			if !seen[p.ID] && inSidebar(p) && (p.Type == PanelTypeJSX) == jsx {
				out = append(out, p)
			}
		}
	}
	return out
}

func sidebarItemOf(p *PanelSpec) sidebarItem {
	title := T(p.Title)
	icon := strings.TrimSpace(p.Icon)
	if icon == "" {
		r, _ := utf8.DecodeRuneInString(strings.TrimSpace(title))
		icon = strings.ToUpper(string(r))
	}
	full := strings.TrimSpace(strings.TrimLeftFunc(p.BadgeText, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("+-−(", r)
	})) // without the icon it starts with
	badge, _, _ := strings.Cut(full, " · ")
	badge = strings.TrimSpace(badge)
	status := p.Status
	if p.LastRunError != "" {
		status = "crit"
	}
	return sidebarItem{ID: p.ID, Icon: icon, Title: title, Badge: badge, Full: full, Status: status}
}

func sidebarSize(n int, wa mygo.Rectangle) (w, h int) {
	h = 2*sidebarPad + n*sidebarItemHeight + sidebarFooter
	if max := wa.Height - 40; h > max {
		h = max
	}
	return sidebarWinWidth, h
}

// stripRect is where the strip is in the sidebar's window.
func (s *sidebarState) stripRect() mygo.Rectangle {
	return mygo.Rectangle{X: s.bounds.Width - sidebarMargin - sidebarStripWidth, Y: 0, Width: sidebarStripWidth, Height: s.bounds.Height}
}

// syncSidebar creates, updates and closes the sidebar (main thread).
func (a *App) syncSidebar() {
	if !a.desktop {
		return
	}
	a.syncSidebarShortcut()
	mode := a.Config.SidebarMode
	items := a.sidebarPanels()
	if mode == SidebarOff || goos != "darwin" || len(items) == 0 {
		a.closeSidebar()
		return
	}
	s := a.sidebar
	if !s.displaysHooked {
		s.displaysHooked = true
		mygo.Screen.OnDisplaysChanged(func() { a.updateUI(a.syncSidebar) })
	}
	disp := mygo.Screen.PrimaryDisplay()
	wa := disp.WorkArea
	w, h := sidebarSize(len(items), wa)
	bounds := mygo.Rectangle{
		X:      disp.Bounds.X + disp.Bounds.Width - w,
		Y:      wa.Y + (wa.Height-h)/2,
		Width:  w,
		Height: h,
	}
	s.display = disp
	list := make([]sidebarItem, len(items))
	for i, p := range items {
		list[i] = sidebarItemOf(p)
	}
	raw, _ := json.Marshal(list)
	pageKey := a.Config.Theme + "|" + mode + "|" + Language()

	if s.win == nil || s.win.IsDestroyed() {
		s.bounds = bounds
		s.pageKey = pageKey
		s.items = string(raw)
		s.shown = false
		s.win = mygo.NewWindow(mygo.WindowOptions{
			Title:             "OmaCove Sidebar",
			X:                 bounds.X,
			Y:                 bounds.Y,
			Width:             bounds.Width,
			Height:            bounds.Height,
			Frameless:         true,
			Panel:             true,
			Transparent:       true,
			DisableShadow:     true,
			DisableResize:     true,
			DisableMove:       true,
			DisableMinimize:   true,
			DisableMaximize:   true,
			DisableFullScreen: true,
			SkipTaskbar:       true,
			HideWindowButtons: true,
			AlwaysOnTop:       true,
			Hidden:            true,
			URL:               a.sidebarURL(pageKey),
		})
		win := s.win
		win.SetIgnoreMouseEvents(true)
		win.SetInputRegion(nil)
		win.SetVisibleOnAllWorkspaces(true)
		placeAsSidebar(win)
		win.ShowInactive()
		win.OnClose(func(e *mygo.CloseEvent) {
			if !a.quitting {
				e.PreventDefault() // ⌘W must not close it
			}
		})
		if mode == SidebarAlways {
			a.showSidebar(true)
		} else {
			a.syncSidebarWatcher()
		}
		return
	}
	if s.bounds != bounds {
		s.bounds = bounds
		s.win.SetBounds(bounds)
		if s.shown {
			s.win.SetInputRegion([]mygo.Rectangle{s.stripRect()})
		}
	}
	if s.pageKey != pageKey {
		s.pageKey = pageKey
		s.items = string(raw)
		s.win.Page().LoadURL(a.sidebarURL(pageKey))
		if mode == SidebarAlways && !s.shown {
			a.showSidebar(true)
		}
		return
	}
	if s.items != string(raw) {
		s.items = string(raw)
		a.sidebarEval("window.__sb && window.__sb.items(" + s.items + ")")
	}
	if s.flyoutID != "" && a.findPanel(s.flyoutID) == nil {
		a.closeSidebarFlyout()
	}
}

// sidebarURL is the sidebar's page; its token binds the page created with it as the sidebar
// (the only page that may make the sidebar's global calls).
func (a *App) sidebarURL(key string) string {
	tok := a.engine().mintHost(hostSidebar, nil)
	return fmt.Sprintf("%s://w/sidebar?v=%x&t=%s", widgetScheme, hashString(key), tok)
}

func hashString(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

func (a *App) closeSidebar() {
	s := a.sidebar
	if s == nil {
		return
	}
	a.closeSidebarFlyout()
	if s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
	if s.win != nil && !s.win.IsDestroyed() {
		s.win.Destroy()
	}
	s.win = nil
	s.shown = false
}

// syncSidebarShortcut registers the sidebar's shortcut, or another one the user chose.
func (a *App) syncSidebarShortcut() {
	if a.sidebar == nil {
		a.sidebar = &sidebarState{}
	}
	s := a.sidebar
	want := a.Config.SidebarShortcut
	if a.Config.SidebarMode == SidebarOff || goos != "darwin" {
		want = ""
	}
	if want == s.shortcut {
		return
	}
	if s.shortcut != "" {
		mygo.GlobalShortcut.Unregister(s.shortcut)
		s.shortcut = ""
	}
	if want == "" {
		return
	}
	if err := mygo.GlobalShortcut.Register(want, func() { a.updateUI(a.toggleWidgetSidebar) }); err != nil {
		logf("sidebar", "shortcut %s: %v", want, err)
		return
	}
	s.shortcut = want
}

// toggleWidgetSidebar shows or hides the sidebar (its shortcut).
func (a *App) toggleWidgetSidebar() {
	s := a.sidebar
	if s == nil || s.win == nil || s.win.IsDestroyed() {
		return
	}
	a.showSidebar(!s.shown)
}

func (a *App) showSidebar(on bool) {
	s := a.sidebar
	if s == nil || s.win == nil || s.win.IsDestroyed() {
		return
	}
	if !on {
		a.closeSidebarFlyout()
	}
	s.shown = on
	s.entered = false
	s.edgeAt, s.awayAt = time.Time{}, time.Time{}
	if on {
		s.shownAt = time.Now()
		s.win.SetIgnoreMouseEvents(false)
		s.win.SetInputRegion([]mygo.Rectangle{s.stripRect()})
	} else {
		s.win.SetInputRegion(nil)
		s.win.SetIgnoreMouseEvents(true)
	}
	a.syncSidebarWatcher()
	a.sidebarEval(fmt.Sprintf("window.__sb && window.__sb.show(%t)", on))
}

// syncSidebarWatcher runs the 90 ms pointer poll only while it can actually change state:
// in SidebarAuto (to reveal at the edge / hide when leaving) and in SidebarHotkey while
// shown (for the auto-hide timer). In SidebarAlways or while hidden in SidebarHotkey it
// stays stopped.
func (a *App) syncSidebarWatcher() {
	s := a.sidebar
	want := s != nil && s.win != nil && !s.win.IsDestroyed() &&
		(a.Config.SidebarMode == SidebarAuto || (a.Config.SidebarMode == SidebarHotkey && s.shown))
	if want && s.stop == nil {
		s.stop = make(chan struct{})
		go a.watchSidebarPointer(s.stop)
	} else if !want && s != nil && s.stop != nil {
		close(s.stop)
		s.stop = nil
	}
}

func (a *App) sidebarEval(js string) {
	s := a.sidebar
	if s == nil || s.win == nil || s.win.IsDestroyed() {
		return
	}
	pg := s.win.Page()
	if pg == nil {
		return
	}
	go func() { _, _ = pg.Eval(js) }()
}

// watchSidebarPointer shows the sidebar as the pointer rests at the edge, and hides it
// as the pointer has left it.
func (a *App) watchSidebarPointer(stop chan struct{}) {
	t := time.NewTicker(90 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		pt := mygo.Screen.CursorScreenPoint()
		mygo.RunOnMain(func() {
			select {
			case <-stop:
				return
			default:
			}
			a.sidebarPointer(pt, time.Now())
		})
	}
}

// sidebarPointer decides, with the pointer at pt, whether the sidebar shows.
func (a *App) sidebarPointer(pt mygo.Point, now time.Time) {
	s := a.sidebar
	if s == nil || s.win == nil || s.win.IsDestroyed() {
		return
	}
	mode := a.Config.SidebarMode
	db := s.display.Bounds
	right := db.X + db.Width
	atEdge := pt.X >= right-sidebarEdge && pt.X < right &&
		pt.Y >= s.display.WorkArea.Y+24 && pt.Y <= db.Y+db.Height-24
	strip := s.stripRect()
	sx, sy := s.bounds.X+strip.X, s.bounds.Y+strip.Y
	onStrip := pt.X >= sx-28 && pt.X < right && pt.Y >= sy-16 && pt.Y <= sy+strip.Height+16
	flyout := s.flyout != nil && !s.flyout.IsDestroyed()

	if !s.shown {
		if mode != SidebarAuto || !atEdge {
			s.edgeAt = time.Time{}
			return
		}
		if s.edgeAt.IsZero() {
			s.edgeAt = now
		} else if now.Sub(s.edgeAt) >= sidebarRevealWait {
			a.showSidebar(true)
		}
		return
	}
	if onStrip {
		s.entered = true
	}
	if mode == SidebarAlways || flyout || onStrip || atEdge {
		s.awayAt = time.Time{}
		return
	}
	wait := sidebarHideWait
	if !s.entered {
		if mode == SidebarHotkey || now.Sub(s.shownAt) < sidebarHotkeyWait {
			wait = sidebarHotkeyWait - now.Sub(s.shownAt)
		}
	}
	if s.awayAt.IsZero() {
		s.awayAt = now
	} else if now.Sub(s.awayAt) >= wait {
		a.showSidebar(false)
	}
}

// openSidebarFlyout opens widget id next to its icon (anchor, in the sidebar's DIPs).
func (a *App) openSidebarFlyout(id string, anchor mygo.Rectangle) {
	s := a.sidebar
	if s == nil || s.win == nil || s.win.IsDestroyed() {
		return
	}
	if s.flyout != nil && !s.flyout.IsDestroyed() {
		same := s.flyoutID == id
		a.closeSidebarFlyout()
		if same {
			return
		}
	}
	p := a.findPanel(id)
	if p == nil {
		return
	}
	maxH := s.display.WorkArea.Height - 40
	opts := mygo.FlyoutOptions{
		Parent:    s.win,
		Anchor:    anchor,
		Placement: mygo.PlacementLeftStart,
		Gap:       10,
		Focusable: true,
		Shadow:    true,
	}
	if p.Type == PanelTypeJSX {
		// The widget as on the desktop: its own card, the window around it transparent.
		opts.FitContent = true
		opts.MinWidth, opts.MinHeight = 160, 48
		opts.MaxWidth, opts.MaxHeight = 640, maxH
		opts.Width, opts.Height = max(p.Width, 260), max(p.Height, 120)
		v := sourceFingerprint(p.Source)
		if len(v) > 8 {
			v = v[len(v)-8:]
		}
		opts.URL = a.widgetURL(p.ID, "flyout", v)
	} else {
		rt := a.runtimes[p.ID]
		opts.Width, opts.Height = p.Width, p.Height
		if opts.Height > maxH {
			opts.Height = maxH
		}
		opts.Vibrancy = mygo.VibrancyGlass
		opts.CornerRadius = 14
		opts.Content = ui.View(Localized(func() {
			spec := p
			if rt != nil && rt.spec != nil {
				spec = rt.spec
			}
			a.renderNativePanelPopover(spec, rt, a.closeSidebarFlyout)
		}))
	}
	fw := mygo.NewFlyout(opts)
	s.flyout, s.flyoutID = fw, id
	fw.OnClose(func(*mygo.CloseEvent) {
		if s.flyout == fw {
			s.flyout, s.flyoutID = nil, ""
			a.sidebarEval("window.__sb && window.__sb.active('')")
		}
	})
	a.sidebarEval(fmt.Sprintf("window.__sb && window.__sb.active(%q)", id))
}

func (a *App) closeSidebarFlyout() {
	s := a.sidebar
	if s == nil || s.flyout == nil {
		return
	}
	fw := s.flyout
	s.flyout, s.flyoutID = nil, ""
	if !fw.IsDestroyed() {
		fw.Destroy()
	}
	a.sidebarEval("window.__sb && window.__sb.active('')")
}

// openPanelInStudio shows widget id in OmaCove's main window.
func (a *App) openPanelInStudio(id string) {
	a.closeSidebarFlyout()
	if id != "" {
		a.selectPanel(id)
	}
	a.setTab(TabOverview)
	a.showStudio()
}

// toggleWidgetDesktop puts widget id on the desktop or takes it off.
func (a *App) toggleWidgetDesktop(id string) {
	p := a.findPanel(id)
	if p == nil || p.Type != PanelTypeJSX {
		return
	}
	p.PinnedFloating = !p.PinnedFloating
	msg := fmt.Sprintf(T("„%s“ vom Desktop genommen"), p.Title)
	if p.PinnedFloating {
		msg = fmt.Sprintf(T("„%s“ auf dem Desktop"), p.Title)
	}
	a.persistPanelToggle(p, msg)
}

// ---- the bridge ----

// SidebarHello returns the sidebar's icons and whether it shows.
func (b *WidgetBridge) SidebarHello(ctx context.Context) (json.RawMessage, error) {
	a := b.a
	if err := a.bridgeAllows(ctx, "SidebarHello", bridgeNeed{host: hostSidebar}); err != nil {
		return nil, err
	}
	var out []byte
	mygo.RunOnMain(func() {
		s := a.sidebar
		if s == nil {
			out = []byte("null")
			return
		}
		items := s.items
		if items == "" {
			items = "[]"
		}
		active, _ := json.Marshal(s.flyoutID)
		out = []byte(fmt.Sprintf(`{"items":%s,"shown":%t,"active":%s}`, items, s.shown, active))
	})
	return json.RawMessage(out), nil
}

// SidebarOpen opens widget id next to its icon, which is at x, y, w, h in the sidebar.
// Any widget: only the sidebar's own page may.
func (b *WidgetBridge) SidebarOpen(ctx context.Context, id string, x, y, w, h int) error {
	a := b.a
	if err := a.bridgeAllows(ctx, "SidebarOpen", bridgeNeed{host: hostSidebar}); err != nil {
		return err
	}
	mygo.RunOnMain(func() {
		a.openSidebarFlyout(id, mygo.Rectangle{X: x, Y: y, Width: w, Height: h})
	})
	return nil
}

// SidebarStudio opens OmaCove's main window (at widget id, when given): from the sidebar
// at any widget, from a widget's page (its flyout) only at that widget.
func (b *WidgetBridge) SidebarStudio(ctx context.Context, id string) error {
	a := b.a
	if err := a.bridgeAllows(ctx, "SidebarStudio", bridgeNeed{widget: id, host: hostSidebar}); err != nil {
		return err
	}
	a.updateUI(func() { a.openPanelInStudio(id) })
	return nil
}

// SidebarPeek raises or lowers the desktop widgets from the sidebar footer button.
func (b *WidgetBridge) SidebarPeek(ctx context.Context) error {
	a := b.a
	if err := a.bridgeAllows(ctx, "SidebarPeek", bridgeNeed{host: hostSidebar}); err != nil {
		return err
	}
	a.updateUI(func() {
		a.closeSidebarFlyout()
		a.toggleDesktopPeek()
	})
	return nil
}

// ToggleDesktop puts widget id on the desktop or takes it off (its flyout's button, its ×
// on the desktop): only the page's own widget, also a held one (it runs nothing).
func (b *WidgetBridge) ToggleDesktop(ctx context.Context, id string) error {
	a := b.a
	if err := a.bridgeAllows(ctx, "ToggleDesktop", bridgeNeed{widget: id}); err != nil {
		return err
	}
	a.updateUI(func() { a.toggleWidgetDesktop(id) })
	return nil
}

// OnDesktop reports whether widget id is on the desktop: only the page's own widget.
func (b *WidgetBridge) OnDesktop(ctx context.Context, id string) (bool, error) {
	a := b.a
	if err := a.bridgeAllows(ctx, "OnDesktop", bridgeNeed{widget: id}); err != nil {
		return false, err
	}
	var on bool
	mygo.RunOnMain(func() {
		if p := a.findPanel(id); p != nil {
			on = p.PinnedFloating
		}
	})
	return on, nil
}

// sidebarDocument is the sidebar's page.
func (a *App) sidebarDocument() string {
	cfg, _ := json.Marshal(map[string]any{
		"mode":         a.Config.SidebarMode,
		"studio":       T("OmaCove öffnen"),
		"peek":         T("Desktop-Widgets zeigen"),
		"peekShortcut": shortcutLabel(a.Config.DesktopPeekShortcut),
		"shortcut":     shortcutLabel(a.Config.SidebarShortcut),
	})
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html><head><meta charset="utf-8"><title>OmaCove Sidebar</title><style>`)
	b.WriteString(themeCSS(a.Config.Theme))
	b.WriteString(sidebarCSS)
	b.WriteString(`</style></head><body><div id="sb" class="hidden mode-` + html.EscapeString(a.Config.SidebarMode) + `">`)
	b.WriteString(`<div class="pill"></div><div class="tip"></div><div class="strip"><div class="items"></div>`)
	b.WriteString(`<button class="it foot peek" title=""><span class="ic">◫</span></button>`)
	b.WriteString(`<button class="it foot studio" title=""><span class="ic">◐</span></button></div></div>`)
	b.WriteString(`<script>window.__sbConfig = ` + string(cfg) + `;</script><script>` + sidebarJS + `</script></body></html>`)
	return b.String()
}

const sidebarCSS = `
html, body { margin: 0; padding: 0; background: transparent; overflow: hidden; height: 100%;
  font: 12px/1.3 -apple-system, BlinkMacSystemFont, "SF Pro Text", "Inter", sans-serif;
  -webkit-font-smoothing: antialiased; user-select: none; cursor: default; color: var(--fg); }
#sb { position: absolute; inset: 0; }
.strip { position: absolute; top: 0; bottom: 0; right: 6px; width: 62px; box-sizing: border-box;
  display: flex; flex-direction: column; align-items: center; padding: 8px 0 6px;
  background: color-mix(in srgb, var(--bg) 78%, transparent); border: 1px solid var(--border);
  -webkit-backdrop-filter: blur(24px) saturate(160%); backdrop-filter: blur(24px) saturate(160%);
  border-radius: 18px; box-shadow: 0 8px 28px rgba(0,0,0,.35);
  transition: opacity .18s ease, transform .22s cubic-bezier(.2,.8,.2,1); }
#sb.hidden .strip { opacity: 0; transform: translateX(26px); pointer-events: none; }
.items { flex: 1; min-height: 0; overflow-y: auto; overflow-x: hidden; width: 100%;
  display: flex; flex-direction: column; align-items: center; scrollbar-width: none; }
.items::-webkit-scrollbar { display: none; }
.it { position: relative; flex: none; width: 52px; height: 58px; margin: 0; padding: 0; border: 0;
  border-radius: 12px; background: transparent; color: inherit; font: inherit;
  display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 3px; }
.it:hover { background: color-mix(in srgb, var(--fg) 10%, transparent); }
.it.active { background: color-mix(in srgb, var(--accent) 26%, transparent); }
.it .ic { font-size: 24px; line-height: 28px; height: 28px; max-width: 46px; overflow: hidden;
  font-weight: 600; color: var(--accent); }
.it .bd { font-size: 9.5px; line-height: 12px; color: var(--muted); max-width: 50px; white-space: nowrap;
  overflow: hidden; text-overflow: ellipsis; font-variant-numeric: tabular-nums; }
.it .dot { position: absolute; top: 6px; right: 8px; width: 8px; height: 8px; border-radius: 50%;
  border: 1.5px solid var(--bg); }
.it .dot.warn { background: var(--yellow); }
.it .dot.crit { background: var(--red); }
.it.foot { height: 36px; border-top: 0; }
.it.peek { margin-top: 8px; }
.it.foot .ic { font-size: 16px; color: var(--muted); }
.strip::after { content: ""; position: absolute; left: 14px; right: 14px; bottom: 82px; height: 1px;
  background: var(--border); }
.pill { position: absolute; right: 1px; top: 50%; width: 4px; height: 46px; margin-top: -23px;
  border-radius: 3px; background: var(--muted); opacity: 0; transition: opacity .25s ease; }
#sb.hidden.mode-auto .pill { opacity: .45; }
.tip { position: absolute; right: 78px; max-width: 200px; padding: 5px 9px; border-radius: 8px;
  background: var(--surface); border: 1px solid var(--border); color: var(--fg); font-size: 12px;
  white-space: nowrap; overflow: hidden; text-overflow: ellipsis; box-shadow: 0 4px 14px rgba(0,0,0,.3);
  opacity: 0; transform: translateX(4px); transition: opacity .12s ease, transform .12s ease; pointer-events: none; }
.tip.on { opacity: 1; transform: none; }
.tip small { color: var(--muted); margin-left: 6px; }
`

const sidebarJS = `(function () {
  var cfg = window.__sbConfig || {};
  var sb = document.getElementById("sb"), box = sb.querySelector(".items"), tip = sb.querySelector(".tip");
  var studio = sb.querySelector(".studio"), peek = sb.querySelector(".peek");
  var active = "";
  function call(m) {
    var args = Array.prototype.slice.call(arguments, 1);
    if (!window.mygo || !window.mygo.call) return Promise.reject(new Error("no bridge"));
    return window.mygo.call.apply(window.mygo, ["OmaCove." + m].concat(args));
  }
  function showTip(el, text, sub) {
    tip.textContent = text;
    if (sub) { var s = document.createElement("small"); s.textContent = sub; tip.appendChild(s); }
    var r = el.getBoundingClientRect();
    tip.style.top = Math.max(0, r.top + r.height / 2 - 14) + "px";
    tip.classList.add("on");
  }
  function hideTip() { tip.classList.remove("on"); }
  function render(items) {
    box.textContent = "";
    (items || []).forEach(function (it) {
      var b = document.createElement("button");
      b.className = "it" + (it.id === active ? " active" : "");
      b.dataset.id = it.id;
      var ic = document.createElement("span"); ic.className = "ic"; ic.textContent = it.icon; b.appendChild(ic);
      if (it.badge) { var bd = document.createElement("span"); bd.className = "bd"; bd.textContent = it.badge; b.appendChild(bd); }
      if (it.status === "warn" || it.status === "crit") { var d = document.createElement("i"); d.className = "dot " + it.status; b.appendChild(d); }
      b.addEventListener("mouseenter", function () { showTip(b, it.title, it.full); });
      b.addEventListener("mouseleave", hideTip);
      b.addEventListener("click", function () {
        hideTip();
        var r = b.getBoundingClientRect();
        call("SidebarOpen", it.id, Math.round(r.left), Math.round(r.top), Math.round(r.width), Math.round(r.height));
      });
      box.appendChild(b);
    });
  }
  peek.addEventListener("mouseenter", function () { showTip(peek, cfg.peek || "Desktop", cfg.peekShortcut); });
  peek.addEventListener("mouseleave", hideTip);
  peek.addEventListener("click", function () { hideTip(); call("SidebarPeek"); });
  studio.addEventListener("mouseenter", function () { showTip(studio, cfg.studio || "OmaCove"); });
  studio.addEventListener("mouseleave", hideTip);
  studio.addEventListener("click", function () { hideTip(); call("SidebarStudio", ""); });
  window.__sb = {
    items: render,
    show: function (on) { sb.classList.toggle("hidden", !on); if (!on) hideTip(); },
    active: function (id) {
      active = id;
      Array.prototype.forEach.call(box.children, function (b) { b.classList.toggle("active", b.dataset.id === id); });
    }
  };
  call("SidebarHello").then(function (st) {
    if (!st) return;
    active = st.active || "";
    render(st.items);
    window.__sb.show(st.shown);
  }, function () {});
})();`

// debugCaptureSidebar shows the sidebar, opens its first widgets one after the other and
// writes PNGs of them (OMACOVE_DEBUG_CAPTURE).
func (a *App) debugCaptureSidebar(dir string) {
	capture := func(w *mygo.Window, name string) {
		if w == nil || w.IsDestroyed() {
			return
		}
		if png, err := w.CapturePage(); err == nil {
			_ = os.WriteFile(filepath.Join(dir, name+".png"), png, 0o644)
		} else {
			logf("sidebar", "capture %s: %v", name, err)
		}
	}
	var ids []string
	var win *mygo.Window
	a.updateUI(func() {
		a.showSidebar(true)
		for _, p := range a.sidebarPanels() {
			ids = append(ids, p.ID)
		}
		if a.sidebar != nil {
			win = a.sidebar.win
		}
	})
	time.Sleep(time.Second)
	capture(win, "sidebar")
	for i, id := range ids {
		if i >= 4 {
			break
		}
		var fw *mygo.Window
		a.updateUI(func() {
			y := sidebarPad + i*sidebarItemHeight
			a.openSidebarFlyout(id, mygo.Rectangle{X: sidebarWinWidth - sidebarMargin - sidebarStripWidth + 5, Y: y, Width: 52, Height: sidebarItemHeight})
			fw = a.sidebar.flyout
		})
		time.Sleep(2500 * time.Millisecond)
		capture(fw, "flyout-"+id)
		if fw != nil {
			b := fw.Bounds()
			logf("sidebar", "flyout %s: %dx%d at %d,%d", id, b.Width, b.Height, b.X, b.Y)
		}
	}
	a.updateUI(func() { a.closeSidebarFlyout() })
	// the pointer: at the edge it shows the sidebar, away from it hides it
	a.updateUI(func() {
		s := a.sidebar
		if s == nil || s.win == nil {
			return
		}
		a.showSidebar(false)
		db := s.display.Bounds
		edge := mygo.Point{X: db.X + db.Width - 1, Y: s.bounds.Y + s.bounds.Height/2}
		away := mygo.Point{X: db.X + db.Width/2, Y: s.bounds.Y + s.bounds.Height/2}
		t0 := time.Now()
		a.sidebarPointer(edge, t0)
		a.sidebarPointer(edge, t0.Add(200*time.Millisecond))
		shown := s.shown
		a.sidebarPointer(edge, t0.Add(400*time.Millisecond))
		a.sidebarPointer(away, t0.Add(500*time.Millisecond))
		a.sidebarPointer(away, t0.Add(1000*time.Millisecond))
		logf("sidebar", "pointer check (%s): edge shows %t, away hides %t", a.Config.SidebarMode, shown, !s.shown)
	})
}
