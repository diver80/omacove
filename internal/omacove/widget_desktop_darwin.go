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
	nsCanJoinAllSpaces           = 1 << 0
	nsStationary                 = 1 << 4
	nsIgnoresCycle               = 1 << 6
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
	h := w.NativeHandle()
	if h == 0 {
		return
	}
	mygo.RunOnMain(func() {
		win := objc.ID(h)
		win.Send(objc.RegisterName("setLevel:"), desktopIconLevel()+1)
		win.Send(objc.RegisterName("setCollectionBehavior:"), nsCanJoinAllSpaces|nsStationary|nsIgnoresCycle)
		win.Send(objc.RegisterName("setHidesOnDeactivate:"), false)
	})
}

const nsFullScreenAuxiliary = 1 << 8

// placeAsSidebar keeps the sidebar on every Space, over apps in full screen too, out of
// Exposé and the window cycle.
func placeAsSidebar(w *mygo.Window) {
	h := w.NativeHandle()
	if h == 0 {
		return
	}
	mygo.RunOnMain(func() {
		win := objc.ID(h)
		win.Send(objc.RegisterName("setCollectionBehavior:"), nsCanJoinAllSpaces|nsStationary|nsIgnoresCycle|nsFullScreenAuxiliary)
		win.Send(objc.RegisterName("setHidesOnDeactivate:"), false)
	})
}
