//go:build !darwin

package omacove

import "github.com/egoist/mygo"

// placeOnDesktop does nothing outside macOS: there is no desktop layer.
func placeOnDesktop(*mygo.Window) {}

// placeAsSidebar does nothing outside macOS: the sidebar is macOS's.
func placeAsSidebar(*mygo.Window) {}
