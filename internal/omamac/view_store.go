package omamac

import (
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

// The gallery: the widgets that ship with OmaMac. "Hinzufügen" copies one into the widget
// folder (desktop and dashboard); from there it is the user's own file to change.

var (
	galleryOnce  sync.Once
	galleryItems []*PanelSpec
)

// gallery returns the templates with their meta, loaded once.
func gallery() []*PanelSpec {
	galleryOnce.Do(func() {
		for _, name := range templateNames {
			if p := templateSpec(name); p != nil {
				galleryItems = append(galleryItems, p)
			}
		}
	})
	return galleryItems
}

func (a *App) renderTabStore(c *ui.Context) {
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(20).Gap(14).Children(func() {
			pageHeader(c, T("Galerie"), T("Fertige Widgets für Desktop, Dashboard und Menüleiste – ein Klick legt sie in deinen Widget-Ordner."), nil)
			a.renderStoreCatalogList(c, "tab")
		})
	})
}

// findMatchingPanelForStore is the user's widget made from template t, if there is one.
func (a *App) findMatchingPanelForStore(t *PanelSpec) *PanelSpec {
	for _, p := range a.panels {
		if p.Type == PanelTypeJSX && (p.ID == t.ID || strings.HasPrefix(p.ID, t.ID+"-")) {
			return p
		}
	}
	return nil
}

// renderStoreCatalogList lists the templates in one card.
func (a *App) renderStoreCatalogList(c *ui.Context, keyPrefix string) {
	t := c.Theme()
	ui.Column(c).FillWidth().Radius(10).Border(1, t.Border).Background(t.Surface).Children(func() {
		for idx, tpl := range gallery() {
			tpl := tpl
			if idx > 0 {
				ui.Divider(c)
			}
			existing := a.findMatchingPanelForStore(tpl)
			ui.Row(c.Key(fmt.Sprintf("%s-store-item-%d", keyPrefix, idx))).
				FillWidth().Padding(12, 16).AlignItems(ui.Center).Gap(14).Children(func() {
				ui.Text(c, tpl.Icon).FontSize(22).Width(30)
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, T(tpl.Title)).FontSize(13.5).Bold().SingleLine()
					ui.Text(c, T(tpl.Subtitle)).FontSize(11.5).TextColor(t.TextMuted).SingleLine()
				})
				if existing != nil {
					ui.Text(c, "✓ "+T("hinzugefügt")).FontSize(12).TextColor(t.TextMuted)
					if ui.Button(c.Key(fmt.Sprintf("%s-store-open-%d", keyPrefix, idx)), T("Öffnen")).Clicked() {
						a.selectPanel(existing.ID)
						a.setTab(TabOverview)
					}
					return
				}
				if ui.Button(c.Key(fmt.Sprintf("%s-store-add-%d", keyPrefix, idx)), T("＋ Hinzufügen")).Clicked() {
					a.addTemplate(tpl)
				}
			})
		}
	})
}

// addTemplate copies a template into the widget folder: on the desktop and the dashboard.
func (a *App) addTemplate(tpl *PanelSpec) {
	p := *tpl
	p.ID = a.uniquePanelID(tpl.ID, tpl.Title)
	p.PinnedFloating = true
	p.Enabled = false
	a.approved.allow(&p) // OmaMac's own code
	if err := SavePanel(a.Config.PanelsDir, &p); err != nil {
		a.toast("⚠️ " + errText(err))
		return
	}
	a.panels = append(a.panels, &p)
	a.syncAllPanelRuntimes()
	a.toast(fmt.Sprintf(T("„%s“ liegt jetzt auf dem Desktop und dem Dashboard"), T(p.Title)))
}
