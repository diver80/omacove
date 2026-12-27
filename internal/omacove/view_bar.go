package omacove

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The launcher's bar as a desktop widget (Config.LauncherWidget), like Omalauncher's bar
// at the bottom of the home screen: a click opens the launcher right above it, images
// dropped on it go along to the agent. It floats above other windows, as OmaCove's
// widgets do; ⌥ Space stays the quickest way in.

const (
	barWidth, barHeight           = 560, 50
	launcherWidth, launcherHeight = 680, 480
)

// syncLauncherBar shows or removes the bar as the setting says.
func (a *App) syncLauncherBar() {
	if !a.desktop {
		return
	}
	if !a.Config.LauncherWidget {
		if a.barWin != nil && !a.barWin.IsDestroyed() {
			a.barWin.Destroy()
		}
		a.barWin = nil
		return
	}
	if a.barWin != nil && !a.barWin.IsDestroyed() {
		return
	}
	wa := mygo.Screen.PrimaryDisplay().WorkArea
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:             T("OmaCove-Leiste"),
		Width:             barWidth,
		Height:            barHeight,
		X:                 wa.X + (wa.Width-barWidth)/2,
		Y:                 wa.Y + wa.Height - barHeight - 28,
		Frameless:         true,
		AlwaysOnTop:       true,
		Vibrancy:          mygo.VibrancyGlass,
		CornerRadius:      14,
		HideWindowButtons: true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		StateKey:          "omacove-launcher-bar",
		Content:           ui.View(Localized(a.renderLauncherBar)),
	})
	win.OnClose(func(e *mygo.CloseEvent) {
		if !a.quitting && a.Config.LauncherWidget { // ⌘W: the bar stays off
			a.Config.LauncherWidget = false
			_ = SaveConfig(a.ConfigPath, a.Config)
		}
		a.barWin = nil
	})
	a.barWin = win
}

// setLauncherWidget puts the bar on the desktop or takes it away.
func (a *App) setLauncherWidget(on bool) {
	a.Config.LauncherWidget = on
	_ = SaveConfig(a.ConfigPath, a.Config)
	a.syncLauncherBar()
	if on {
		a.toast(T("Leiste auf dem Desktop – ein Klick öffnet den Schnellstart"))
	}
}

// openLauncherFromBar opens the launcher above the bar (below it at the top of the screen).
func (a *App) openLauncherFromBar() {
	if a.walWin == nil {
		return
	}
	if a.walWin.IsVisible() || time.Since(a.walBlurAt) < 400*time.Millisecond {
		a.hideLauncher() // the click that took the focus from the open launcher closes it
		return
	}
	if a.barWin == nil || a.barWin.IsDestroyed() {
		a.showLauncher(nil)
		return
	}
	b := a.barWin.Bounds()
	at := mygo.Point{X: b.X + (b.Width-launcherWidth)/2, Y: b.Y - launcherHeight - 10}
	if wa := mygo.Screen.PrimaryDisplay().WorkArea; at.Y < wa.Y {
		at.Y = b.Y + b.Height + 10
	}
	a.showLauncher(&at)
}

// renderLauncherBar is the bar: a handle to move it, the field that opens the launcher,
// where sentences go, and ✕.
func (a *App) renderLauncherBar() {
	dragOver := ui.NewSignal(false)
	ui.Row().
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(7, 8, 7, 8), s.Gap(8), s.Align(s.Center),
			s.When(dragOver, s.BorderWidth(2), s.BorderColor(s.Palette.Accent), s.Radius(14))).
		OnFileDrop(func(files []string) {
			a.addImages(&a.launchImages, files)
			a.openLauncherFromBar()
			a.touch()
		}).
		OnFileDragOver(func(over bool) { dragOver.Set(over) }).
		Children(func() {
			ui.Row().Style(s.Width(14), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).DragWindow().Children(func() {
				ui.Text("⠿").Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
			})
			ui.Row().Key("bar-field").
				Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Padding(0, 12), s.Radius(9), s.Background(s.Palette.Background),
					s.Align(s.Center), s.Gap(8), s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.SurfaceHover))).
				OnClick(a.openLauncherFromBar).Tooltip(T("Schnellstart öffnen – Bilder hierher ziehen")).
				Children(func() {
					ui.Text("🔍").Style(s.FontSize(12))
					ui.Text(T("Apps öffnen oder die KI fragen …")).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					a.live(func() {
						if n := len(a.launchImages); n > 0 {
							ui.Textf("🖼 %d", n).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
						}
						ui.Text(shortcutLabel(a.Config.LauncherShortcut)).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
					})
				})
			a.renderAgentPill("bar-agent")
			closeButton("bar-close", a.do(func() { a.setLauncherWidget(false) }))
		})
}
