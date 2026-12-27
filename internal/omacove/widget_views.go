package omacove

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// shortKey is the end of a window key, enough to make a page's URL new when it changes.
func shortKey(key string) string {
	if len(key) > 10 {
		return key[len(key)-10:]
	}
	return key
}

// renderWidgetFallback shows a widget where no web view can (tests, screenshots): its
// name, what it shows in the menu bar, or why it does not run. It follows the app's
// state (a live section of its own).
func (a *App) renderWidgetFallback(p *PanelSpec) {
	a.live(func() {
		pal := currentPalette(a.Config.Theme)
		ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Padding(14), s.Gap(6), s.Background(s.Hex(pal.BG))).Children(func() {
			ui.Text(p.Icon+" "+T(p.Title)).Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(s.Hex(pal.FG)))
			if p.Subtitle != "" {
				ui.Text(T(p.Subtitle)).Style(s.FontSize(12), s.TextColor(s.Hex(pal.Muted)))
			}
			if p.LastRunError != "" {
				ui.Text(p.LastRunError).Style(s.FontSize(11), s.TextColor(s.Hex(pal.Red)))
			} else if p.BadgeText != "" {
				ui.Text(p.TrayLabel()).Style(s.FontSize(13), s.TextColor(s.Hex(pal.Accent)))
			}
		})
	})
}
