//go:build darwin

package omacove

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

const (
	kCGDesktopIconWindowLevelKey = 18
	nsFloatingWindowLevel        = 3
	nsCanJoinAllSpaces           = 1 << 0
	nsStationary                 = 1 << 4
	nsIgnoresCycle               = 1 << 6
	nsFullScreenAuxiliary        = 1 << 8
)

var desktopIconLevel = sync.OnceValue(func() int {
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return -2147483603 // kCGDesktopIconWindowLevel
	}
	var levelForKey func(key int32) int32
	purego.RegisterLibFunc(&levelForKey, lib, "CGWindowLevelForKey")
	return int(levelForKey(kCGDesktopIconWindowLevelKey))
})

// placeOnDesktop puts a window just above the desktop's icons, below every other window,
// on every Space, out of Exposé and the window cycle.
func placeOnDesktop(w *mygo.Window) {
	placeOnDesktopOffset(w, 1)
}

// placeOnDesktopOffset places a window at desktopIconLevel + offset (1 for the desktop
// web layer, 2 for native built-in widget windows that sit alongside it).
func placeOnDesktopOffset(w *mygo.Window, offset int) {
	h := w.NativeHandle()
	if h == 0 {
		return
	}
	mygo.RunOnMain(func() {
		win := objc.ID(h)
		win.Send(objc.RegisterName("setLevel:"), desktopIconLevel()+offset)
		win.Send(objc.RegisterName("setCollectionBehavior:"), nsCanJoinAllSpaces|nsStationary|nsIgnoresCycle)
		win.Send(objc.RegisterName("setHidesOnDeactivate:"), false)
	})
}

// placePeeking raises a desktop widget window above normal windows (and full-screen apps)
// while peeking or arranging widgets, without pulling it into Exposé or the window cycle.
func placePeeking(w *mygo.Window, offset int) {
	h := w.NativeHandle()
	if h == 0 {
		return
	}
	mygo.RunOnMain(func() {
		win := objc.ID(h)
		win.Send(objc.RegisterName("setLevel:"), nsFloatingWindowLevel+offset)
		win.Send(objc.RegisterName("setCollectionBehavior:"), nsCanJoinAllSpaces|nsStationary|nsIgnoresCycle|nsFullScreenAuxiliary)
		win.Send(objc.RegisterName("setHidesOnDeactivate:"), false)
	})
}

// placeAsSidebar keeps the sidebar on every Space, over full-screen apps and peeking
// desktop widgets, out of Exposé and the window cycle.
func placeAsSidebar(w *mygo.Window) {
	placePeeking(w, 2)
}

// setWindowMovable lets the user drag a frameless widget window anywhere on its surface
// (used while arranging desktop widgets in edit mode).
func setWindowMovable(w *mygo.Window, movable bool) {
	w.SetMovable(movable)
	h := w.NativeHandle()
	if h == 0 {
		return
	}
	mygo.RunOnMain(func() {
		objc.ID(h).Send(objc.RegisterName("setMovableByWindowBackground:"), movable)
	})
}
