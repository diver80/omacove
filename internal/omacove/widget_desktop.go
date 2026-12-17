package omacove

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/egoist/mygo"
)

// The desktop layer shows the widgets switched to "Desktop" on the desktop itself, as
// Übersicht does: per display one transparent window that fills it below the menu bar,
// under all other windows (macOS: the level of the desktop's icons). Only where widgets
// are it takes the mouse (SetInputRegion, from the rectangles its page reports); ⌥-drag
// moves a widget. Linux's tiling window managers have no such layer: there each widget
// floats in a window of its own.

type desktopLayer struct {
	win     *mygo.Window
	display int
	key     string // what its page shows: widgets, versions, places, theme
	bounds  mygo.Rectangle
}

// desktopDisplay is the display a widget shows on (its index, 0 = the main display).
func desktopDisplay(p *PanelSpec, displays int) int {
	if p.DesktopDisplay > 0 && p.DesktopDisplay < displays {
		return p.DesktopDisplay
	}
	return 0
}

// desktopWidgets are the widgets of display n, in order, with where the user put them.
func (a *App) desktopWidgets(n int) ([]string, map[string]widgetPos) {
	displays := 1
	if a.desktop {
		displays = len(mygo.Screen.Displays())
	}
	var ids []string
	pos := map[string]widgetPos{}
	for _, p := range a.panels {
		if p.Type != PanelTypeJSX || !p.PinnedFloating || desktopDisplay(p, displays) != n {
			continue
		}
		ids = append(ids, p.ID)
		if p.DesktopPos != nil {
			pos[p.ID] = *p.DesktopPos
		}
	}
	sort.Strings(ids)
	return ids, pos
}

func layerWorkArea(d mygo.Display) mygo.Rectangle {
	// Below the menu bar, as Übersicht: widgets' top: 0 is under it.
	top := d.WorkArea.Y
	if top < d.Bounds.Y {
		top = d.Bounds.Y
	}
	return mygo.Rectangle{X: d.Bounds.X, Y: top, Width: d.Bounds.Width, Height: d.Bounds.Y + d.Bounds.Height - top}
}

// syncDesktopLayers creates, reloads and closes the desktop windows (main thread).
func (a *App) syncDesktopLayers() {
	if !a.desktop {
		return
	}
	if goos != "darwin" {
		return // Linux: each desktop widget floats in its own window (syncAllPanelRuntimes)
	}
	if a.layers == nil {
		a.layers = map[int]*desktopLayer{}
		mygo.Screen.OnDisplaysChanged(func() {
			a.updateUI(func() {
				for n, l := range a.layers {
					if l.win != nil && !l.win.IsDestroyed() {
						l.win.Destroy()
					}
					delete(a.layers, n)
				}
				a.syncDesktopLayers()
			})
		})
	}
	displays := mygo.Screen.Displays()
	for n := range displays {
		ids, pos := a.desktopWidgets(n)
		l := a.layers[n]
		if len(ids) == 0 {
			if l != nil {
				if l.win != nil && !l.win.IsDestroyed() {
					l.win.Destroy()
				}
				delete(a.layers, n)
			}
			continue
		}
		key := a.layerKey(ids, pos)
		bounds := layerWorkArea(displays[n])
		if l != nil && l.win != nil && !l.win.IsDestroyed() {
			if l.bounds != bounds {
				l.win.SetBounds(bounds)
				l.bounds = bounds
			}
			if l.key != key {
				l.key = key
				l.win.Page().LoadURL(fmt.Sprintf("%s://w/desktop/%d?v=%s", widgetScheme, n, key))
			}
			continue
		}
		l = &desktopLayer{display: n, key: key, bounds: bounds}
		l.win = mygo.NewWindow(mygo.WindowOptions{
			Title:             "OmaCove Desktop",
			X:                 bounds.X,
			Y:                 bounds.Y,
			Width:             bounds.Width,
			Height:            bounds.Height,
			Frameless:         true,
			Transparent:       true,
			DisableShadow:     true,
			DisableResize:     true,
			DisableMove:       true,
			DisableMinimize:   true,
			DisableMaximize:   true,
			DisableFullScreen: true,
			SkipTaskbar:       true,
			HideWindowButtons: true,
			Hidden:            true,
			URL:               fmt.Sprintf("%s://w/desktop/%d?v=%s", widgetScheme, n, key),
		})
		w := l.win
		w.SetInputRegion([]mygo.Rectangle{}) // nothing takes the mouse until the page tells where its widgets are
		placeOnDesktop(w)
		w.SetVisibleOnAllWorkspaces(true)
		w.ShowInactive()
		placeOnDesktop(w) // showing may order it front again
		w.OnClose(func(e *mygo.CloseEvent) {
			if !a.quitting {
				e.PreventDefault() // ⌘W on a widget must not close the desktop
			}
		})
		a.layers[n] = l
	}
	for n, l := range a.layers {
		if n >= len(displays) {
			if l.win != nil && !l.win.IsDestroyed() {
				l.win.Destroy()
			}
			delete(a.layers, n)
		}
	}
}

// layerKey changes when what a desktop page shows changes.
func (a *App) layerKey(ids []string, pos map[string]widgetPos) string {
	var b strings.Builder
	b.WriteString(a.Config.Theme)
	for _, id := range ids {
		b.WriteString("|" + id)
		if p := a.findPanel(id); p != nil {
			b.WriteString(":" + sourceFingerprint(p.Source))
		}
		if q, ok := pos[id]; ok {
			fmt.Fprintf(&b, "@%d,%d", q.X, q.Y)
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return fmt.Sprintf("%x", sum[:6])
}

// reloadDesktopLayers loads the desktop pages again (theme changed, say).
func (a *App) reloadDesktopLayers() {
	for _, l := range a.layers {
		l.key = ""
	}
	a.syncDesktopLayers()
}

// debugCaptureDesktop writes PNGs of the desktop pages to dir (OMACOVE_DEBUG_CAPTURE),
// to check what the widgets look like without a screenshot of the whole screen.
func (a *App) debugCaptureDesktop(dir string) {
	for n, l := range a.layers {
		if l.win == nil || l.win.IsDestroyed() {
			continue
		}
		w, n := l.win, n
		go func() {
			png, err := w.CapturePage()
			if err != nil {
				logf("widget", "capture of desktop %d: %v", n, err)
				return
			}
			_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("desktop-%d.png", n)), png, 0o644)
		}()
	}
	for id, dw := range a.dashWebs {
		v, id := dw.view, id
		go func() {
			if png, err := v.CapturePage(); err == nil {
				_ = os.WriteFile(filepath.Join(dir, "tile-"+id+".png"), png, 0o644)
			} else {
				logf("widget", "capture of tile %s: %v", id, err)
			}
		}()
	}
	if a.studioWin != nil && !a.studioWin.IsDestroyed() {
		w := a.studioWin
		go func() {
			if png, err := w.CapturePage(); err == nil {
				_ = os.WriteFile(filepath.Join(dir, "main.png"), png, 0o644)
			}
		}()
	}
}

// debugCaptureMain writes a PNG of the main window as "main-<name>.png".
func (a *App) debugCaptureMain(dir, name string) {
	if a.studioWin == nil || a.studioWin.IsDestroyed() {
		return
	}
	w := a.studioWin
	go func() {
		if png, err := w.CapturePage(); err == nil {
			_ = os.WriteFile(filepath.Join(dir, "main-"+name+".png"), png, 0o644)
		}
	}()
}
