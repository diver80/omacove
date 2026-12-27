package omacove

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// StudioTab represents the navigation sections in the OmaCove main window.
type StudioTab int

const (
	TabOverview  StudioTab = iota // Panels: switches, preview, AI refine (default)
	TabStore                      // Vorlagen: ready-made panels
	TabSettings                   // Einstellungen: AI provider, vault, general
	TabDashboard                  // Dashboard: the panels as tiles, the launcher's bar (the start)
)

type panelRuntime struct {
	spec     *PanelSpec
	tray     *mygo.Tray
	flyout   *mygo.Window
	floating *mygo.Window

	lastRefresh time.Time
	refreshing  bool

	// What the open windows were built for (type + HTML): a change rebuilds them.
	flyoutKey   string
	floatingKey string
}

// windowKey identifies what a panel window renders; HTML windows load their document once.
func windowKey(p *PanelSpec) string {
	if p.Type == PanelTypeJSX {
		return "jsx:" + sourceFingerprint(p.Source) + ":" + p.ID
	}
	if p.Type != PanelTypeHTML {
		return string(p.Type)
	}
	return string(p.Type) + ":" + fmt.Sprintf("%x", sha256.Sum256([]byte(p.HTML)))
}

// App manages the OmaCove Wal-Panel, Multi-Status-Panel Trays/Flyouts, Credentials Vault, and Settings UI.
type App struct {
	ConfigPath string
	Config     *Config
	Vault      *Vault
	AI         *AIEngine
	Jira       *JiraModuleState // Pre-delivered Jira Quick-Access module (JQL, Board, Tickets)
	AgyStatus  AntigravityStatus

	studioWin *mygo.Window
	walWin    *mygo.Window
	barWin    *mygo.Window  // the launcher's bar as a desktop widget (Config.LauncherWidget)
	sidebar   *sidebarState // the widget sidebar at the screen's edge (sidebar.go)
	mainTray  *mygo.Tray

	// Linux: what bar.json holds, and which of Waybar's modules run (waybar.go).
	barWritten []byte
	barLive    barLive
	barModules int       // Omarchy's bar: the menu bar items it has modules for (-1: not set up)
	barSyncing bool      // their update runs
	desktop    bool      // StartDesktopServices ran: trays and windows may be created
	walBlurAt  time.Time // when the launcher last hid because it lost the focus

	activeTab        *ui.Signal[StudioTab]
	mobileDetailOpen *ui.Signal[bool]

	panels       []*PanelSpec
	runtimes     map[string]*panelRuntime
	appsMu       sync.RWMutex
	apps         []QuickCommand
	appsLoadedAt time.Time

	// AI create (prompt 1) & refine (prompt 2) state
	panelFilter       *ui.Signal[string] // filter query in the Panels tab
	detailPreviewMode *ui.Signal[int]    // 0 = HTML (WebView), 1 = Data (native)
	previewWeb        *dashWeb
	previewWebID      string

	editCmdID      string // panel in the "Befehl & Intervall" dialog
	showEditCmd    *ui.Signal[bool]
	editCmdText    *ui.Signal[string]
	editCmdRefresh *ui.Signal[string]
	editCmdNotify  *ui.Signal[bool]

	showCreate      *ui.Signal[bool] // the "Neues Panel" dialog
	createPlaceIdx  *ui.Signal[int]  // 0 = menu bar, 1 = menu bar + desktop widget
	showCreateMore  *ui.Signal[bool] // the dialog's further options
	showHistory     *ui.Signal[bool] // the AI steps of the chosen panel
	prompt1Text     *ui.Signal[string]
	prompt1TypeIdx  *ui.Signal[int] // 0 = Native (mygo/ui), 1 = HTML (WebView), 2 = Both (Native + HTML)
	prompt1CountIdx *ui.Signal[int] // 0 = 1 Panel, 1 = 2 Panels, 2 = 3 Panels, 3 = 4 Panels
	selectedPanelID *ui.Signal[string]
	prompt2Text     *ui.Signal[string]

	renameID    string // panel in the "Umbenennen" dialog
	showRename  *ui.Signal[bool]
	renameTitle *ui.Signal[string]
	renameIcon  *ui.Signal[string]
	renameMenu  *ui.Signal[string]

	// Sharing panels (.omacove files and the clipboard)
	showExport     *ui.Signal[bool]
	exportIDs      []string
	exportHistory  *ui.Signal[bool]
	showImport     *ui.Signal[bool]
	importBundle   *ShareBundle
	importSource   string
	importShowCmd  map[int]bool
	pendingImports []string // files opened before the window was there

	confirmDeleteID string // panel whose deletion awaits confirmation
	confirmDelete   *ui.Signal[bool]

	// Launcher state
	launcherQuery *ui.Signal[string]
	launchSel     int    // the chosen row
	launchReset   func() // scrolls the launcher's list to its top; the launcher's view sets it
	iconCache     appIconCache
	launchImages  []string             // images pasted into the launcher, for the agent
	agents        agentRegistry        // the coding agents installed
	approved      *approvals           // the commands the user allowed (panel_watch.go)
	externalAt    map[string]time.Time // when a panel last came in through the folder
	agentReply    *ui.Signal[string]   // the answer to a background agent, in its dialog
	showRuns      *ui.Signal[bool]     // the chosen panel's recent runs are unfolded
	usage         usageState           // the agents' plan limits (agent_usage.go)

	// Widgets (widget_engine.go, widget_desktop.go)
	eng                 *widgetEngine
	layers              map[int]*desktopLayer
	desktopPeek         bool
	desktopEdit         bool
	desktopPeekShortcut string

	// Dashboard (view_dashboard.go)
	tileRender bool                // a tile is being built: its header drags the tile
	dashWebs   map[string]*dashWeb // the web views of HTML tiles
	dashQuery  *ui.Signal[string]  // the bar under the tiles
	dashSel    int

	// Settings & Central Credentials Vault draft state
	providerIdx             *ui.Signal[int] // 0 = Gemini, 1 = Claude
	geminiAuthIdx           *ui.Signal[int] // 0 = Antigravity OAuth Login, 1 = Gemini API Key
	geminiModel             *ui.Signal[string]
	geminiKey               *ui.Signal[string]
	claudeAuthIdx           *ui.Signal[int] // 0 = Anthropic API Key, 1 = Antigravity Claude, 2 = Claude CLI
	claudeModel             *ui.Signal[string]
	claudeKey               *ui.Signal[string]
	shortcutText            *ui.Signal[string]
	sidebarShortcutText     *ui.Signal[string]
	desktopPeekShortcutText *ui.Signal[string]

	vaultNewKey  *ui.Signal[string]
	vaultNewVal  *ui.Signal[string]
	vaultNewDesc *ui.Signal[string]

	showHelpModal *ui.Signal[bool]

	createImages []string // images attached in the "Neues Panel" dialog
	refineImages []string // images attached in the refine box
	thumbs       map[string]ui.ImageSource

	aiRun         *aiRun // the current or last AI run, shown in the "KI arbeitet" dialog
	lastAIRetry   func() // retries the last failed create/refine after switching provider
	showAIRun     *ui.Signal[bool]
	aiRunSeen     int              // output length the dialog last scrolled to
	aiRunShowRaw  *ui.Signal[bool] // the raw answer below the result is unfolded
	aiRunExpanded *ui.Signal[bool] // the compact progress view was switched to the log
	aiRunViewIdx  *ui.Signal[int]  // settings: 0 = Protokoll, 1 = Nur Fortschritt

	quitting  bool // set when the app quits: windows closing then must not unpin widgets or hide
	busy      bool
	busyLabel string
	statusMsg string
	statusErr bool
	toasts    []string

	mu sync.Mutex

	// rev changes whenever state the views read as plain fields changes:
	// a.live sections are made anew then (state.go).
	rev       *ui.Signal[uint64]
	studioCtx *ui.Context // the main window's context, for toasts
}

var (
	panelCountLabels = []string{"1 Panel", "2 Panels", "3 Panels", "4 Panels"}
	geminiModelList  = []string{
		"gemini-4-argon-medium",
		"gemini-4-argon-high",
		"gemini-3.8-flash-high",
		"gemini-3.8-flash-medium",
		"gemini-2.5-pro",
		"gemini-2.5-flash",
	}
	claudeModelList = []string{
		"claude-sonnet-5-5-medium",
		"claude-sonnet-5-5-high",
		"claude-opus-5-5-medium",
		"claude-sonnet-4-20250514",
		"claude-3-7-sonnet-latest",
	}
)

// NewApp initializes OmaCove, loads config, vault, and saved panels, and prepares the AI engine.
func NewApp(configPath string) (*App, error) { return newApp(configPath, false) }

// newApp is NewApp; for the omacove command (cli) it leaves the approved commands alone,
// which only the app keeps.
func newApp(configPath string, cli bool) (*App, error) {
	cfg, err := LoadConfig(configPath)
	if err != nil {
		return nil, err
	}
	vaultPath := DefaultVaultPath()
	if configPath != "" {
		vaultPath = configPath + ".vault.json"
	}
	useSecretsFor(configPath) // another -config never touches the real secrets (#9)
	vault, _ := loadVault(vaultPath, cli)
	if cfg.PanelsDir != "" {
		migrateStateDir(cfg.PanelsDir) // .omamac → .omacove, once (legacy.go)
	}

	panels, err := LoadPanels(cfg.PanelsDir)
	if err != nil {
		return nil, err
	}

	aiEngine := NewAIEngine(cfg)
	aiEngine.Vault = vault
	jira := newJiraModuleState(filepath.Dir(cfg.PanelsDir), cli)
	aiEngine.Jira = jira

	a := &App{
		ConfigPath: configPath,
		Config:     cfg,
		Vault:      vault,
		AI:         aiEngine,
		Jira:       jira,
		AgyStatus:  InspectAntigravityAuth(cfg),
		panels:     panels,
		runtimes:   make(map[string]*panelRuntime),
	}
	a.initSignals()
	a.showHelpModal.Set(!cfg.OnboardingDismissed) // the short guide opens once, on the first start
	if !cli {
		a.approved = loadApprovalsIn(approvalsPath(configPath), cfg.PanelsDir, panels)
	}
	if len(panels) > 0 {
		a.selectPanel(panels[0].ID)
	}
	a.loadSettingsDraft()
	return a, nil
}

func (a *App) loadSettingsDraft() {
	c := a.Config
	if c.ActiveProvider == ProviderClaude {
		a.providerIdx.Set(1)
	} else {
		a.providerIdx.Set(0)
	}
	if c.GeminiAuthMode == GeminiAuthAPIKey {
		a.geminiAuthIdx.Set(1)
	} else {
		a.geminiAuthIdx.Set(0)
	}
	a.geminiModel.Set(c.GeminiModel)
	a.geminiKey.Set(c.GeminiAPIKey)

	switch c.ClaudeAuthMode {
	case ClaudeAuthAntigravity:
		a.claudeAuthIdx.Set(1)
	case ClaudeAuthCLI:
		a.claudeAuthIdx.Set(2)
	default:
		a.claudeAuthIdx.Set(0)
	}
	a.claudeModel.Set(c.ClaudeModel)
	a.aiRunViewIdx.Set(0)
	if c.AIRunView == AIRunViewProgress {
		a.aiRunViewIdx.Set(1)
	}
	a.claudeKey.Set(c.ClaudeAPIKey)
	a.shortcutText.Set(c.LauncherShortcut)
	a.sidebarShortcutText.Set(c.SidebarShortcut)
	a.desktopPeekShortcutText.Set(c.DesktopPeekShortcut)
}

func (a *App) selectPanel(id string) {
	a.selectedPanelID.Set(id)
	a.touch()
}

func (a *App) findPanel(id string) *PanelSpec {
	for _, p := range a.panels {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func (a *App) countEnabledPanels() (enabledCount int, floatingCount int) {
	for _, p := range a.panels {
		if p.Enabled {
			enabledCount++
		}
		if p.PinnedFloating {
			floatingCount++
		}
	}
	return enabledCount, floatingCount
}

func (a *App) persistPanelToggle(p *PanelSpec, actionDesc string) {
	if p == nil {
		return
	}
	_ = SavePanel(a.Config.PanelsDir, p)
	a.syncAllPanelRuntimes()
	if actionDesc != "" {
		a.toast(actionDesc)
	}
}

func (a *App) setAllPanelsEnabled(enabled bool) {
	for _, p := range a.panels {
		p.Enabled = enabled
		_ = SavePanel(a.Config.PanelsDir, p)
	}
	a.syncAllPanelRuntimes()
	if enabled {
		a.toast(T("Alle Panels in der macOS-Menüleiste aktiviert"))
	} else {
		a.toast(T("Alle Panels in der macOS-Menüleiste deaktiviert"))
	}
}

// StartDesktopServices mounts the main OmaCove tray, all enabled status panel trays,
// registers the global Wal-Panel shortcut, and starts periodic panel data refresh.
func (a *App) StartDesktopServices(studioWin *mygo.Window) {
	a.studioWin = studioWin
	a.desktop = true
	if isMobile() {
		setLogPath(defaultLogPath())
		mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) { a.quitting = true })
		a.syncAllPanelRuntimes()
		go a.backgroundRefreshLoop()
		logf("app", "OmaCove %s started on %s, %d panels", versionLabel(), goos, len(a.panels))
		return
	}
	refreshLaunchAtLogin()

	// 1. Create the floating Wal-Panel (hidden initially, summoned via global shortcut or tray)
	a.walWin = mygo.NewWindow(mygo.WindowOptions{
		Title:             T("OmaCove Schnellstart"),
		Width:             680,
		Height:            480,
		Frameless:         true,
		Panel:             true,
		AlwaysOnTop:       true,
		Hidden:            true,
		Vibrancy:          mygo.VibrancyGlass,
		HideWindowButtons: true,
		Content:           ui.View(Localized(a.RenderWalPanelView)),
	})
	// Like Spotlight, the launcher goes away when another window takes the focus.
	a.walWin.OnBlur(func() {
		if !a.quitting && a.walWin.IsVisible() {
			a.walBlurAt = time.Now()
			a.walWin.Hide()
		}
	})

	// Escape / Cmd+W hide the Wal-Panel and the main window instead of destroying them,
	// so the hotkey, the tray icon and "Hauptfenster" keep working. Quitting still closes them.
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) { a.quitting = true })
	hideOnClose := func(w *mygo.Window) {
		w.OnClose(func(e *mygo.CloseEvent) {
			if a.quitting {
				return
			}
			e.PreventDefault()
			w.Hide()
		})
	}
	hideOnClose(a.walWin)
	if studioWin != nil {
		hideOnClose(studioWin)
		// a .omacove file dropped anywhere on the main window opens the import
		studioWin.OnFileDrop(func(e *mygo.FileDropEvent) {
			for _, path := range e.Paths {
				if ext := filepath.Ext(path); strings.EqualFold(ext, "."+ShareFileExt) {
					a.OpenImportFile(path)
					return
				}
			}
		})
	}
	for _, path := range a.pendingImports { // opened from Finder before the window existed
		a.OpenImportFile(path)
	}
	a.pendingImports = nil

	// Panels written by coding agents come in through the folder; the agents find their
	// instructions and the omacove command there.
	a.watchPanels()
	mygo.App.OnNotificationClick(a.onNotificationClick)
	go func() {
		a.detectAgents()
		a.updateUI(func() {
			if err := a.writeAgentWorkspace(); err != nil {
				logf("agent", "workspace not written: %v", err)
			}
		})
	}()
	a.syncLauncherBar()
	a.refreshMacAppsAsync()
	logf("app", "OmaCove %s started, %d panels", versionLabel(), len(a.panels))

	// 2. Register global hotkey (e.g. Alt+Space)
	if a.Config.LauncherShortcut != "" {
		_ = mygo.GlobalShortcut.Register(a.Config.LauncherShortcut, func() {
			a.ToggleWalPanel()
		})
	}

	// 3. Create main OmaCove control tray icon in macOS menu bar
	a.barLive = liveBarSlots()
	a.syncMainTray()

	// 4. Mount all enabled status panels into the macOS menu bar (and floating windows if pinned)
	a.syncAllPanelRuntimes()
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { a.removeTrays() }) // while the event loop still runs
	mygo.App.OnQuit(removeBarState)

	// 5. Start background ticker to refresh panel data commands
	go a.backgroundRefreshLoop()
	if dir := envVar("DEBUG_CAPTURE"); dir != "" {
		go func() {
			time.Sleep(6 * time.Second)
			a.updateUI(func() { a.debugCaptureDesktop(dir) })
			a.debugCaptureSidebar(dir)
			// then the main window's views, one after the other
			for _, tab := range []StudioTab{TabOverview, TabStore, TabSettings, TabDashboard} {
				a.updateUI(func() { a.setTab(tab) })
				time.Sleep(3 * time.Second)
				a.updateUI(func() { a.debugCaptureMain(dir, studioTabIDs[tab]) })
				time.Sleep(time.Second)
			}
		}()
	}
	go a.watchBarSlots()
	a.barModules = -1
	go a.autoBar(a.Config.Waybar, min(len(a.barPanels()), barSlots))
}

// syncMainTray shows OmaCove's own menu bar item, unless its Waybar module does (Linux).
func (a *App) syncMainTray() {
	if a.barLive[0] {
		if a.mainTray != nil {
			a.mainTray.Destroy()
			a.mainTray = nil
		}
		return
	}
	if a.mainTray != nil {
		return
	}
	if tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "omacove-master-tray",
		Title:   "⌘ OmaCove",
		ToolTip: T("OmaCove – Übersicht & Wal-Panel öffnen"),
	}); err == nil {
		a.mainTray = tray
		tray.OnClick(func() {
			a.ToggleWalPanel()
		})
	}
}

// ToggleWalPanel shows or hides the Spotlight/Walker-style floating Wal-Panel.
func (a *App) ToggleWalPanel() {
	if a.walWin == nil {
		return
	}
	if a.walWin.IsVisible() && a.walWin.IsFocused() {
		a.walWin.Hide()
		return
	}
	// A click on the tray icon first takes the focus from the open launcher,
	// which hides it: that click means "close", not "open again".
	if time.Since(a.walBlurAt) < 400*time.Millisecond {
		return
	}
	a.showLauncher(nil)
}

// refreshMacAppsAsync scans installed macOS apps without blocking startup or UI frames.
func (a *App) refreshMacAppsAsync() {
	go func() {
		apps := DiscoverMacApps()
		a.appsMu.Lock()
		a.apps = apps
		a.appsLoadedAt = time.Now()
		a.appsMu.Unlock()
		a.touchAsync()
	}()
}

// macApps returns a snapshot of the discovered apps safely.
func (a *App) macApps() []QuickCommand {
	a.appsMu.RLock()
	defer a.appsMu.RUnlock()
	return a.apps
}

// showLauncher opens the launcher empty: centered, or with its top-left corner at at.
func (a *App) showLauncher(at *mygo.Point) {
	a.appsMu.RLock()
	stale := a.appsLoadedAt.IsZero() || time.Since(a.appsLoadedAt) > 5*time.Minute
	a.appsMu.RUnlock()
	if stale {
		a.refreshMacAppsAsync()
	}
	a.launcherQuery.Set("")
	a.launchSel = 0
	if a.launchReset != nil {
		a.launchReset() // the launcher's list scrolls back to its top (view_launcher.go)
	}
	a.touch()
	if at != nil {
		a.walWin.SetPosition(at.X, at.Y)
	} else {
		a.walWin.Center()
	}
	a.walWin.Show()
	a.walWin.Focus()
}

func (a *App) syncAllPanelRuntimes() {
	activeIDs := make(map[string]bool)
	if a.desktop && goos == "linux" {
		a.barLive = liveBarSlots()
		a.syncMainTray()
	}
	slot := 0 // the panel's place among the menu bar's: its Waybar module (Linux)
	for _, p := range a.panels {
		activeIDs[p.ID] = true
		rt, ok := a.runtimes[p.ID]
		if !ok {
			rt = &panelRuntime{spec: p}
			a.runtimes[p.ID] = rt
		} else {
			rt.spec = p
		}
		if !a.desktop || isMobile() {
			continue // tests, `omacove -check` and mobile: no menu bar or floating windows
		}

		// Sync Menubar Tray; on Linux not while Waybar's module shows the panel.
		inBar := false
		if p.Enabled {
			slot++
			inBar = slot <= barSlots && a.barLive[slot]
		}
		if p.Enabled && !inBar {
			if rt.tray == nil {
				panelID := p.ID
				if t, err := mygo.NewTray(mygo.TrayOptions{
					ID:      "omacove-panel-" + p.ID,
					Title:   p.TrayLabel(),
					ToolTip: T(p.Title) + " — " + T(p.Subtitle),
				}); err == nil {
					rt.tray = t
					t.OnClick(func() {
						a.togglePanelFlyout(panelID)
					})
				}
			} else {
				rt.tray.SetTitle(p.TrayLabel())
				rt.tray.SetToolTip(T(p.Title) + " — " + T(p.Subtitle))
			}
		} else if rt.tray != nil {
			rt.tray.Destroy()
			rt.tray = nil
		}
		if !p.Enabled && rt.flyout != nil {
			if !rt.flyout.IsDestroyed() {
				rt.flyout.Destroy()
			}
			rt.flyout = nil
		}

		// A changed type or HTML (Prompt 2, "Zu HTML-/Native-Ansicht") needs new windows.
		key := windowKey(p)
		if rt.flyout != nil && rt.flyoutKey != key {
			if !rt.flyout.IsDestroyed() {
				rt.flyout.Destroy()
			}
			rt.flyout = nil
		}
		if rt.floating != nil && rt.floatingKey != key {
			if !rt.floating.IsDestroyed() {
				rt.floating.Destroy()
			}
			rt.floating = nil
		}

		// Update live HTML flyout/floating if open
		if p.Type == PanelTypeHTML {
			a.pushHTMLPanelUpdate(rt)
		}

		// Sync Floating Desktop HUD Window (macOS: widgets are on the desktop layer instead)
		if p.PinnedFloating && !(p.Type == PanelTypeJSX && goos == "darwin") {
			if rt.floating == nil || rt.floating.IsDestroyed() {
				rt.floating = a.createFloatingPanelWindow(p)
				rt.floatingKey = key
			}
		} else if rt.floating != nil {
			if !rt.floating.IsDestroyed() {
				rt.floating.Destroy()
			}
			rt.floating = nil
		}
	}

	a.dropDashWebs()
	a.syncWidgets()
	a.syncSidebar()

	// Clean up deleted panels
	for id, rt := range a.runtimes {
		if !activeIDs[id] {
			if rt.flyout != nil && !rt.flyout.IsDestroyed() {
				rt.flyout.Destroy()
			}
			if rt.floating != nil && !rt.floating.IsDestroyed() {
				rt.floating.Destroy()
			}
			if rt.tray != nil {
				rt.tray.Destroy()
			}
			delete(a.runtimes, id)
		}
	}
	a.writeBarState()
	a.syncOmarchyBar()
	a.touch()
}

func (a *App) togglePanelFlyout(panelID string) {
	rt, ok := a.runtimes[panelID]
	if !ok || (rt.tray == nil && goos != "linux") { // Linux: Waybar's module opens it, too
		return
	}
	p := rt.spec
	if rt.flyout != nil && !rt.flyout.IsDestroyed() {
		if rt.flyout.IsVisible() {
			rt.flyout.Hide()
			return
		}
		rt.flyout.Destroy()
		rt.flyout = nil
	}

	opts := mygo.FlyoutOptions{
		Tray:         rt.tray,
		Width:        p.Width,
		Height:       p.Height,
		Popover:      true,
		Focusable:    true,
		Shadow:       true,
		Vibrancy:     mygo.VibrancyGlass,
		CornerRadius: 12,
	}
	rt.flyoutKey = windowKey(p)
	if p.Type == PanelTypeJSX {
		// The widget's page fits its content, within bounds.
		opts.FitContent = true
		opts.MinWidth, opts.MinHeight = 240, 80
		opts.MaxWidth, opts.MaxHeight = 720, 760
		opts.Width, opts.Height = p.Width, p.Height
		opts.URL = a.widgetURL(p.ID, "popover", windowKey(p)[len(windowKey(p))-8:])
		rt.flyout = a.newPanelFlyout(p, opts)
		return
	}
	if p.Type == PanelTypeHTML {
		rt.flyout = a.newPanelFlyout(p, opts)
		htmlDoc := p.HTML
		if strings.TrimSpace(htmlDoc) == "" {
			htmlDoc = synthesizeHTMLForPanel(p)
		}
		rt.flyout.Page().LoadHTML(htmlDoc, "https://omacove.local/")
		rt.flyout.Page().OnDOMReady(func() {
			a.pushHTMLPanelUpdate(rt)
		})
	} else {
		// Render the runtime's current spec, so a panel replaced by Prompt 2 shows its new version.
		opts.Content = ui.View(Localized(func() {
			// The module's view follows the app's state itself (view_popover.go).
			a.renderNativePanelPopover(rt.spec, rt, func() {
				if rt.flyout != nil && !rt.flyout.IsDestroyed() {
					rt.flyout.Hide()
				}
			})
		}))
		rt.flyout = a.newPanelFlyout(p, opts)
	}
}

// syncTray updates the menu bar item of p (its text and tooltip), when it has one.
func (a *App) syncTray(p *PanelSpec) {
	rt := a.runtimes[p.ID]
	if rt == nil || rt.tray == nil {
		if goos == "linux" {
			a.writeBarState()
		}
		return
	}
	rt.tray.SetTitle(p.TrayLabel())
	rt.tray.SetToolTip(T(p.Title) + " — " + T(p.Subtitle))
	if goos == "linux" {
		a.writeBarState()
	}
}

// syncPanelViews updates what shows p outside its pages: menu bar item, sidebar icon.
func (a *App) syncPanelViews(p *PanelSpec) {
	a.syncTray(p)
	if a.sidebar != nil && a.sidebar.win != nil {
		a.syncSidebar()
	}
}

// newPanelFlyout is a panel's popover, next to its menu bar item. Linux's trays and
// Waybar tell no place: there it is a small window (fixed in size, so Hyprland floats
// it), which goes as it loses the focus.
func (a *App) newPanelFlyout(p *PanelSpec, opts mygo.FlyoutOptions) *mygo.Window {
	if goos != "linux" {
		return mygo.NewFlyout(opts)
	}
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:         "OmaCove · " + T(p.Title),
		Width:         opts.Width,
		Height:        opts.Height,
		Frameless:     true,
		DisableResize: true,
		AlwaysOnTop:   true,
		SkipTaskbar:   true,
		Vibrancy:      opts.Vibrancy,
		Content:       opts.Content,
		URL:           opts.URL,
	})
	w.OnBlur(func() {
		if !a.quitting && !w.IsDestroyed() && w.IsVisible() {
			w.Hide()
		}
	})
	w.Focus()
	return w
}

// createFloatingPanelWindow creates the desktop widget window of a pinned panel. Closing it
// (✕ in native panels, the window's close button in HTML panels) unpins the widget.
func (a *App) createFloatingPanelWindow(p *PanelSpec) *mygo.Window {
	panelID := p.ID
	opts := mygo.WindowOptions{
		Title:         p.Title,
		Width:         p.Width,
		Height:        p.Height,
		TitleBarStyle: mygo.TitleBarHidden,
		AlwaysOnTop:   true,
		Vibrancy:      mygo.VibrancyGlass,
		CornerRadius:  14,
	}
	onDarwinDesktop := goos == "darwin"
	if onDarwinDesktop {
		// On macOS, built-in and legacy HTML widgets sit on the desktop level alongside
		// the JSX desktop layer (instead of AlwaysOnTop app windows), and become movable
		// when arranging widgets in edit mode.
		opts.Frameless = true
		opts.Panel = true
		opts.AlwaysOnTop = false
		opts.SkipTaskbar = true
		opts.HideWindowButtons = true
		opts.DisableMove = true
		opts.DisableMinimize = true
		opts.DisableMaximize = true
		opts.DisableFullScreen = true
		opts.Hidden = true
		if p.DesktopPos != nil {
			opts.X = p.DesktopPos.X
			opts.Y = p.DesktopPos.Y
		}
	}
	var win *mygo.Window
	if p.Type == PanelTypeJSX {
		opts.URL = a.widgetURL(p.ID, "window", shortKey(windowKey(p)))
		win = mygo.NewWindow(opts)
	} else if p.Type == PanelTypeHTML {
		// Outside the macOS desktop layer, HTML has no native header so keep window buttons for closing.
		win = mygo.NewWindow(opts)
		htmlDoc := p.HTML
		if strings.TrimSpace(htmlDoc) == "" {
			htmlDoc = synthesizeHTMLForPanel(p)
		}
		win.Page().LoadHTML(htmlDoc, "https://omacove.local/")
	} else {
		opts.HideWindowButtons = true
		opts.Content = ui.View(Localized(func() {
			rt := a.runtimes[panelID]
			spec := p
			if rt != nil && rt.spec != nil {
				spec = rt.spec
			}
			a.renderNativePanelPopover(spec, rt, func() {
				if win != nil && !win.IsDestroyed() {
					win.Close()
				}
			})
		}))
		win = mygo.NewWindow(opts)
	}
	if onDarwinDesktop {
		win.SetVisibleOnAllWorkspaces(true)
		a.applyDarwinDesktopWindowMode(win)
		var saveMu sync.Mutex
		var saveTimer *time.Timer
		win.OnMove(func() {
			saveMu.Lock()
			if saveTimer != nil {
				saveTimer.Stop()
			}
			saveTimer = time.AfterFunc(160*time.Millisecond, func() {
				a.updateUI(func() {
					if win == nil || win.IsDestroyed() || !a.desktopEdit {
						return
					}
					spec := a.findPanel(panelID)
					if spec == nil {
						return
					}
					b := win.Bounds()
					sx, sy := snapToGrid(b.X, desktopGridSize), snapToGrid(b.Y, desktopGridSize)
					if sx != b.X || sy != b.Y {
						win.SetPosition(sx, sy)
					}
					if spec.DesktopPos == nil || spec.DesktopPos.X != sx || spec.DesktopPos.Y != sy {
						spec.DesktopPos = &widgetPos{X: sx, Y: sy}
						_ = SavePanel(a.Config.PanelsDir, spec)
					}
				})
			})
			saveMu.Unlock()
		})
	}
	win.OnClose(func(e *mygo.CloseEvent) {
		a.unpinFloatingWidget(panelID)
	})
	return win
}

// unpinFloatingWidget is called when the user closes a desktop widget: it stays closed
// (PinnedFloating = false) instead of being recreated by the next syncAllPanelRuntimes.
func (a *App) unpinFloatingWidget(panelID string) {
	p := a.findPanel(panelID)
	if a.quitting || p == nil || !p.PinnedFloating {
		return // quitting closes every window: the widget stays pinned for the next launch
	}
	p.PinnedFloating = false
	_ = SavePanel(a.Config.PanelsDir, p)
	if rt, ok := a.runtimes[panelID]; ok {
		rt.floating = nil // the window is closing itself
	}
	a.toast(T("Widget „") + p.Title + T("“ geschlossen – über den Schalter „Desktop“ wieder anpinnen"))
	a.updateUI(func() {
		a.syncDesktopLayers()
	})
}

func (a *App) pushHTMLPanelUpdate(rt *panelRuntime) {
	if rt == nil || rt.spec == nil {
		return
	}
	payload, _ := json.Marshal(rt.spec)
	js := fmt.Sprintf("if (window.onOmaCoveUpdate) { window.onOmaCoveUpdate(%s); }", string(payload))
	if w, ok := a.dashWebs[rt.spec.ID]; ok && w.view.Page() != nil {
		_, _ = w.view.Page().Eval(js)
	}
	if a.previewWeb != nil && a.previewWebID == rt.spec.ID && a.previewWeb.view != nil && a.previewWeb.view.Page() != nil {
		_, _ = a.previewWeb.view.Page().Eval(js)
	}
	if rt.flyout != nil && !rt.flyout.IsDestroyed() && rt.flyout.Page() != nil {
		_, _ = rt.flyout.Page().Eval(js)
	}
	if rt.floating != nil && !rt.floating.IsDestroyed() && rt.floating.Page() != nil {
		_, _ = rt.floating.Page().Eval(js)
	}
}

func (a *App) backgroundRefreshLoop() {
	a.refreshDuePanels(true)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		a.refreshDuePanels(false)
	}
}

func clonePanelForRefresh(p *PanelSpec) *PanelSpec {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Metrics = append([]PanelMetric(nil), p.Metrics...)
	cp.Rows = append([]PanelRow(nil), p.Rows...)
	cp.Actions = append([]PanelAction(nil), p.Actions...)
	cp.PromptHistory = append([]PromptStep(nil), p.PromptHistory...)
	return &cp
}

func applyRefreshedPanel(dst, src *PanelSpec) {
	if dst == nil || src == nil {
		return
	}
	dst.BadgeText = src.BadgeText
	dst.Status = src.Status
	dst.Subtitle = src.Subtitle
	dst.Metrics = src.Metrics
	dst.Rows = src.Rows
	dst.Actions = src.Actions
	dst.Height = src.Height
	dst.LastUpdated = src.LastUpdated
	dst.LastCommandOut = src.LastCommandOut
	dst.LastRunError = src.LastRunError
}

// refreshDuePanels refreshes every active panel whose RefreshSeconds interval has elapsed
// (or all active ones when force is true). Runs off the UI thread.
func (a *App) refreshDuePanels(force bool) {
	type job struct {
		p          *PanelSpec
		work       *PanelSpec
		rt         *panelRuntime
		prevStatus string
	}
	var jobs []job
	a.updateUISync(func() {
		now := time.Now()
		dash := a.dashboardShown()
		for _, p := range a.panels {
			if p.Type == PanelTypeJSX || (!p.Enabled && !p.PinnedFloating && (!dash || p.DashboardOff)) {
				continue // widgets run in their own loops (widget_engine.go)
			}
			rt := a.runtimes[p.ID]
			if rt == nil || rt.refreshing {
				continue
			}
			interval := time.Duration(p.RefreshSeconds) * time.Second
			if interval < 15*time.Second {
				interval = 15 * time.Second
			}
			if !force && now.Sub(rt.lastRefresh) < interval {
				continue
			}
			rt.refreshing = true
			jobs = append(jobs, job{p, clonePanelForRefresh(p), rt, p.Status})
		}
	})
	if len(jobs) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, jb := range jobs {
		wg.Add(1)
		go func(jb job) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			a.refreshPanelData(ctx, jb.work)
		}(jb)
	}
	wg.Wait()
	a.updateUI(func() {
		now := time.Now()
		for _, jb := range jobs {
			applyRefreshedPanel(jb.p, jb.work)
			jb.rt.refreshing = false
			jb.rt.lastRefresh = now
			a.maybeNotifyStatusChange(jb.p, jb.prevStatus)
		}
		a.syncAllPanelRuntimes()
	})
}

// refreshPanelData updates a panel's live data: built-in system modules use their native Go clients,
// all other panels run their shell Command with Vault credentials injected.
func (a *App) refreshPanelData(ctx context.Context, p *PanelSpec) {
	if p == nil {
		return
	}
	switch p.BuiltinKind {
	case BuiltinJiraQuickAccess:
		if a.Jira != nil {
			a.Jira.RefreshJiraPanel(ctx, p)
		}
	case BuiltinAtlassianStatus:
		RefreshAtlassianStatusPanel(ctx, p)
	case BuiltinJiraActivity:
		if a.Jira != nil {
			a.Jira.RefreshActivityPanel(ctx, p)
		}
	case BuiltinJiraWeek:
		if a.Jira != nil {
			a.Jira.RefreshWeekPanel(ctx, p)
		}
	case BuiltinAgentUsage:
		a.refreshAgentUsage(ctx, p)
	default:
		if p.Type == PanelTypeJSX || a.isHeld(p) {
			return // widgets run in the engine; held commands wait for the user's OK (panel_watch.go)
		}
		_ = p.RunDataRefresh(ctx, a.widgetVaultEnv(p.ID, commandFingerprint(p))...)
	}
}

// refreshPanelAsync refreshes one panel in the background and re-renders all trays/popovers afterwards.
func (a *App) refreshPanelAsync(p *PanelSpec, doneMsg string) {
	if p == nil {
		return
	}
	if p.Type == PanelTypeJSX {
		a.refreshWidget(p.ID)
		if doneMsg != "" {
			a.toast(doneMsg)
		}
		return
	}
	if !a.desktop {
		a.syncAllPanelRuntimes()
		if doneMsg != "" {
			a.toast(doneMsg)
		}
		return
	}
	prevStatus := p.Status
	rt := a.runtimes[p.ID]
	if rt != nil {
		if rt.refreshing {
			return // a refresh of this panel is already running
		}
		rt.refreshing = true
	}
	work := clonePanelForRefresh(p)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		a.refreshPanelData(ctx, work)
		a.updateUI(func() {
			applyRefreshedPanel(p, work)
			if rt != nil {
				rt.refreshing = false
				rt.lastRefresh = time.Now()
			}
			a.maybeNotifyStatusChange(p, prevStatus)
			a.syncAllPanelRuntimes()
			if doneMsg != "" {
				a.toast(doneMsg)
			}
		})
	}()
}

// maybeNotifyStatusChange sends a macOS notification when enabled on p and its status changed.
func (a *App) maybeNotifyStatusChange(p *PanelSpec, prevStatus string) {
	if p == nil || !p.NotifyOnStatusChange || prevStatus == "" || prevStatus == p.Status {
		return
	}
	statusWord := map[string]string{
		"ok":   "OK",
		"warn": T("Warnung"),
		"crit": T("Kritisch"),
		"info": "Info",
	}
	to := statusWord[strings.ToLower(p.Status)]
	if to == "" {
		to = strings.ToUpper(p.Status)
	}
	body := fmt.Sprintf(T("Status gewechselt: %s (%s)"), to, panelStatusText(p))
	logf("panel", "%s: status %s -> %s (%s)", p.ID, prevStatus, p.Status, panelStatusText(p))
	if !a.desktop {
		return
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:    panelStatusNotificationPrefix + p.ID,
		Title: p.Icon + " " + T(p.Title),
		Body:  body,
		Group: "omacove-status",
	})
	go func() { _ = n.Show() }()
}

// updateUI runs fn on the main thread, from any goroutine, and lets every
// view follow what fn changed (state.go).
func (a *App) updateUI(fn func()) {
	run := func() {
		fn()
		a.touch()
	}
	if a.studioWin != nil && !a.studioWin.IsDestroyed() {
		a.studioWin.Update(run)
	} else {
		mygo.RunOnMain(run)
	}
}

// errText describes a failed AI call for the status bar.
func errText(err error) string {
	if err == nil {
		return T("die KI hat kein Ergebnis geliefert.")
	}
	return friendlyAIError(err)
}

// updateUISync runs fn on the main thread and waits for it (used to snapshot UI state from goroutines).
func (a *App) updateUISync(fn func()) {
	mygo.RunOnMain(fn)
}

// clearStatus removes the error line at the bottom of the main window.
func (a *App) clearStatus() {
	a.statusErr = false
	a.statusMsg = ""
}

// triggerPrompt1Create runs Prompt 1: the AI writes a widget, which goes on the desktop
// and the dashboard; the menu bar is the user's choice.
func (a *App) triggerPrompt1Create() {
	prompt := strings.TrimSpace(a.prompt1Text.Peek())
	if prompt == "" || a.busy {
		return
	}
	imagePaths := append([]string(nil), a.createImages...)
	a.lastAIRetry = func() {
		a.prompt1Text.Set(prompt)
		a.createImages = append([]string(nil), imagePaths...)
		a.triggerPrompt1Create()
	}
	a.busy = true
	a.busyLabel = T("KI baut das Widget …")
	ctx, run := a.startAIRun(T("Neues Widget: ") + truncateStr(prompt, 60))
	go func() {
		var created *PanelSpec
		var chk *widgetCheck
		var providerUsed string
		images, err := LoadAIImages(ctx, imagePaths)
		if err == nil {
			created, chk, providerUsed, err = a.AI.GenerateWidget(ctx, prompt, images...)
		}
		a.updateUI(func() {
			a.busy = false
			run.finish(err)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				a.statusErr = true
				a.statusMsg = T("Kein Widget erstellt — ") + errText(err)
				a.toast("⚠️ " + a.statusMsg)
				return
			}
			a.addCreatedWidget(created, chk)
			run.setResult(T("erstellt"), []*PanelSpec{created}, []error{checkProblem(chk)})
			a.createImages = nil
			a.clearStatus()
			if !a.showAIRun.Peek() {
				a.toast(fmt.Sprintf(T("„%s“ erstellt (%s)"), created.Title, providerUsed))
			}
		})
	}()
}

// checkProblem is a widget check's failed command as an error, for the AI run's result.
func checkProblem(chk *widgetCheck) error {
	if chk == nil || chk.OK() {
		return nil
	}
	return errors.New(chk.Problem())
}

// triggerPrompt2Refine runs Prompt 2 on a widget: the AI changes its file, OmaCove checks
// and hot-reloads it everywhere it is shown.
func (a *App) triggerPrompt2Refine(panelID, refinePrompt string) {
	refinePrompt = strings.TrimSpace(refinePrompt)
	target := a.findPanel(panelID)
	if target == nil || target.IsBuiltin || target.Type != PanelTypeJSX || refinePrompt == "" || a.busy {
		return
	}
	imagePaths := append([]string(nil), a.refineImages...)
	a.lastAIRetry = func() {
		a.prompt2Text.Set(refinePrompt)
		a.refineImages = append([]string(nil), imagePaths...)
		a.triggerPrompt2Refine(panelID, refinePrompt)
	}
	a.busy = true
	a.busyLabel = fmt.Sprintf(T("KI passt „%s“ an …"), target.Title)
	ctx, run := a.startAIRun(fmt.Sprintf(T("„%s“ anpassen"), target.Title))
	go func() {
		var updated *PanelSpec
		var chk *widgetCheck
		var providerUsed string
		images, err := LoadAIImages(ctx, imagePaths)
		if err == nil {
			updated, chk, providerUsed, err = a.AI.RefineWidget(ctx, target, refinePrompt, images...)
		}
		a.updateUI(func() {
			a.busy = false
			run.finish(err)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				a.statusErr = true
				a.statusMsg = T("Widget unverändert — ") + errText(err)
				a.toast("⚠️ " + a.statusMsg)
				return
			}
			run.setResult(T("angepasst"), []*PanelSpec{updated}, []error{checkProblem(chk)})
			if !a.applyRefinedWidget(panelID, updated, chk) {
				return // the widget was deleted while the AI was working: don't bring it back
			}
			a.prompt2Text.Set("")
			a.refineImages = nil
			a.clearStatus()
			if !a.showAIRun.Peek() {
				a.toast(fmt.Sprintf(T("„%s“ angepasst (%s)"), updated.Title, providerUsed))
			}
		})
	}()
}

// switchToClaudeCLIAndRetry switches the active AI provider to Claude CLI, persists settings,
// and retries the failed create/refine run.
func (a *App) switchToClaudeCLIAndRetry() {
	if !CanFallbackToClaudeCLI(a.Config) {
		a.showAIRun.Set(false)
		a.setTab(TabSettings)
		return
	}
	a.Config.ActiveProvider = ProviderClaude
	a.Config.ClaudeAuthMode = ClaudeAuthCLI
	if executableFile(a.Config.ClaudeCLIPath) == "" {
		a.Config.ClaudeCLIPath = claudeCLIBin(a.Config)
	}
	a.Config.Normalize()
	_ = SaveConfig(a.ConfigPath, a.Config)
	a.loadSettingsDraft()
	a.clearStatus()
	a.toast(T("Auf Claude CLI umgestellt"))
	retry := a.lastAIRetry
	a.showAIRun.Set(false)
	if retry != nil && !a.busy {
		retry()
	}
}

// addCreatedWidget takes a widget the AI wrote into the app. It is not allowed: the AI's
// code (a prompt injection, say) waits until the user saw it in the review box and allowed
// exactly that code.
func (a *App) addCreatedWidget(created *PanelSpec, chk *widgetCheck) {
	created.ID = a.uniquePanelID(created.ID, created.Title)
	created.Enabled = false // the menu bar is the user's choice
	created.PinnedFloating = true
	if chk != nil {
		created.LastCommandOut = chk.State
	}
	_ = SavePanel(a.Config.PanelsDir, created)
	a.panels = append(a.panels, created)
	a.selectPanel(created.ID)
	a.syncAllPanelRuntimes()
}

// applyRefinedWidget replaces widget panelID with the AI's change; false when it was deleted
// meanwhile. The changed code waits for the user's OK, as any change does.
func (a *App) applyRefinedWidget(panelID string, updated *PanelSpec, chk *widgetCheck) bool {
	if chk != nil {
		updated.LastCommandOut = chk.State
	}
	replaced := false
	for i, p := range a.panels {
		if p.ID == panelID {
			a.panels[i] = updated
			replaced = true
			break
		}
	}
	if !replaced {
		return false
	}
	_ = SavePanel(a.Config.PanelsDir, updated)
	a.selectPanel(updated.ID)
	a.syncAllPanelRuntimes()
	return true
}
