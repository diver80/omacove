//go:build !darwin

package omacove

import "github.com/egoist/mygo"

// placeOnDesktop does nothing outside macOS: there is no desktop layer.
func placeOnDesktop(*mygo.Window) {}

func placeOnDesktopOffset(*mygo.Window, int) {}

func placePeeking(*mygo.Window, int) {}

// placeAsSidebar does nothing outside macOS: the sidebar is macOS's.
func placeAsSidebar(*mygo.Window) {}

func setWindowMovable(w *mygo.Window, movable bool) {
	if w != nil {
		w.SetMovable(movable)
	}
}
