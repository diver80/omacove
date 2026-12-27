package omacove

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// How the views follow the app's state (mygo 1.0, retained UI):
//
//   - State a widget edits (a text, a choice, a dialog's open flag) is a
//     *ui.Signal on the App, made in initSignals; the widget gets the signal.
//   - Everything else the views show (panels, runs, status lines) stays in
//     plain fields. Code that changes such fields calls a.touch() — on the
//     main thread — and the views read them inside a.live(…), which makes its
//     elements anew whenever touch was called.
//   - Goroutines change state in a.updateUI(fn), which runs fn on the main
//     thread and touches afterwards.
//   - Handlers that change plain fields are wrapped in a.do(fn), which touches
//     after fn.

// initSignals makes the signals of the App's state. newApp calls it.
func (a *App) initSignals() {
	str := func() *ui.Signal[string] { return ui.NewSignal("") }
	flag := func() *ui.Signal[bool] { return ui.NewSignal(false) }
	num := func() *ui.Signal[int] { return ui.NewSignal(0) }

	a.rev = ui.NewSignal(uint64(0))
	a.activeTab = ui.NewSignal(TabDashboard)
	a.mobileDetailOpen = flag()
	a.selectedPanelID = str()

	a.panelFilter = str()
	a.editCmdText = str()
	a.editCmdRefresh = str()
	a.prompt1Text = str()
	a.prompt2Text = str()
	a.renameTitle = str()
	a.renameIcon = str()
	a.renameMenu = str()
	a.launcherQuery = str()
	a.agentReply = str()
	a.dashQuery = str()
	a.geminiModel = str()
	a.geminiKey = str()
	a.claudeModel = str()
	a.claudeKey = str()
	a.shortcutText = str()
	a.sidebarShortcutText = str()
	a.desktopPeekShortcutText = str()
	a.vaultNewKey = str()
	a.vaultNewVal = str()
	a.vaultNewDesc = str()

	a.detailPreviewMode = num()
	a.createPlaceIdx = num()
	a.prompt1TypeIdx = num()
	a.prompt1CountIdx = num()
	a.providerIdx = num()
	a.geminiAuthIdx = num()
	a.claudeAuthIdx = num()
	a.aiRunViewIdx = num()

	a.showEditCmd = flag()
	a.editCmdNotify = flag()
	a.showCreate = flag()
	a.showCreateMore = flag()
	a.showHistory = flag()
	a.showRename = flag()
	a.showExport = flag()
	a.exportHistory = flag()
	a.showImport = flag()
	a.confirmDelete = flag()
	a.showRuns = flag()
	a.showHelpModal = flag()
	a.showAIRun = flag()
	a.aiRunShowRaw = flag()
	a.aiRunExpanded = flag()
}

// touch tells the views that plain fields they read changed: every a.live
// section is made anew. Call it on the main thread.
func (a *App) touch() {
	if a.rev == nil {
		return
	}
	a.rev.Set(a.rev.Peek() + 1)
}

// touchAsync is touch from any goroutine.
func (a *App) touchAsync() {
	mygo.RunOnMain(a.touch)
}

// do wraps a handler that changes plain fields: the views follow after it ran.
func (a *App) do(fn func()) func() {
	return func() {
		fn()
		a.touch()
	}
}

// live makes body's elements, and makes them anew whenever a.touch is
// called. Inside body, plain fields and if/for are fine; read signals with
// Peek (or bind them), as only touch decides when body runs again. Keep text
// inputs out of live sections where they can be: a section made anew loses
// the focus of the inputs in it.
func (a *App) live(body func()) {
	ui.DynamicOn(a.rev.Get, func(uint64) { body() })
}

// liveOn is live that also runs body again when key's value changes (a
// selected tab or panel, a signal of a dialog).
func liveOn[K comparable](a *App, key func() K, body func(K)) {
	type pair struct {
		rev uint64
		k   K
	}
	ui.DynamicOn(func() pair { return pair{a.rev.Get(), key()} }, func(p pair) { body(p.k) })
}

// toast shows msg in the main window's corner.
func (a *App) toast(msg string) {
	if a.studioCtx != nil {
		a.studioCtx.Toast(msg)
		return
	}
	a.toasts = append(a.toasts, msg)
}

// ShowNotices shows msgs (such as the migration's) in the main window once it is there.
func (a *App) ShowNotices(msgs []string) {
	for _, m := range msgs {
		a.toast("ℹ️ " + m)
	}
}
