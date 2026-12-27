package omacove

import (
	"os/exec"
	"path/filepath"
)

// codeEditors are the editors "Code öffnen" prefers, in this order; else the system's
// text editor.
var codeEditors = []string{"Cursor", "Visual Studio Code", "Zed", "Windsurf", "Sublime Text", "Nova", "BBEdit"}

// openWidgetCode opens a widget's file in a code editor: saving it reloads the widget.
func (a *App) openWidgetCode(p *PanelSpec) {
	path := filepath.Join(a.Config.PanelsDir, p.ID+WidgetExt)
	var cmd *exec.Cmd
	switch {
	case goos != "darwin":
		cmd = exec.Command("xdg-open", path)
	default:
		cmd = exec.Command("open", "-t", path)
		for _, ed := range codeEditors {
			if terminalInstalled(ed) { // an app in /Applications or ~/Applications
				cmd = exec.Command("open", "-a", ed, path)
				break
			}
		}
	}
	if err := cmd.Start(); err != nil {
		a.toast("⚠️ " + err.Error())
		return
	}
	go func() { _ = cmd.Wait() }()
}

// openPath shows path in the Finder (reveal: selected in its folder) or the file manager.
func openPath(path string, reveal bool) {
	var cmd *exec.Cmd
	switch {
	case goos != "darwin":
		if reveal {
			path = filepath.Dir(path)
		}
		cmd = exec.Command("xdg-open", path)
	case reveal:
		cmd = exec.Command("open", "-R", path)
	default:
		cmd = exec.Command("open", path)
	}
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}
