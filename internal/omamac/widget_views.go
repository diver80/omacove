package omamac

import (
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
// name, what it shows in the menu bar, or why it does not run.
func (a *App) renderWidgetFallback(c *ui.Context, p *PanelSpec) {
	pal := currentPalette(a.Config.Theme)
	ui.Column(c).Grow(1).FillWidth().Padding(14).Gap(6).Background(ui.Hex(pal.BG)).Children(func() {
		ui.Text(c, p.Icon+" "+T(p.Title)).FontSize(14).Bold().TextColor(ui.Hex(pal.FG))
		if p.Subtitle != "" {
			ui.Text(c, T(p.Subtitle)).FontSize(12).TextColor(ui.Hex(pal.Muted))
		}
		if p.LastRunError != "" {
			ui.Text(c, p.LastRunError).FontSize(11).TextColor(ui.Hex(pal.Red))
		} else if p.BadgeText != "" {
			ui.Text(c, p.TrayLabel()).FontSize(13).TextColor(ui.Hex(pal.Accent))
		}
	})
}
