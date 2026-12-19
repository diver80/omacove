package omacove

import (
	"fmt"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The gallery: the widgets that ship with OmaCove. "Hinzufügen" copies one into the widget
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

func (a *App) renderTabStore() {
	pad := float32(20)
	sub := T("Fertige Widgets für Desktop, Dashboard und Menüleiste – ein Klick legt sie in deinen Widget-Ordner.")
	if isMobile() {
		pad = 14
		sub = T("Fertige Widgets für dein Dashboard – mit einem Tipp hinzufügen.")
	}
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(pad), s.Gap(14)).Children(func() {
			pageHeader(T("Galerie"), sub, nil)
			a.renderStoreCatalogList("tab")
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

// renderStoreCatalogList lists the templates in one card; which of them the
// user has added follows the widgets (a live section).
func (a *App) renderStoreCatalogList(keyPrefix string) {
	ui.Column().Style(s.Width(s.Fill), s.Radius(10), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface)).Children(func() {
		a.live(func() { a.renderStoreItems(keyPrefix) })
	})
}

// renderStoreItems makes the rows of the gallery, with what the user has added.
func (a *App) renderStoreItems(keyPrefix string) {
	shown := 0
	for idx, tpl := range gallery() {
		tpl := tpl
		if !templateWorksOnCurrentPlatform(tpl.ID) {
			continue
		}
		if shown > 0 {
			ui.Divider()
		}
		shown++
		existing := a.findMatchingPanelForStore(tpl)
		ui.Row().Key(fmt.Sprintf("%s-store-item-%d", keyPrefix, idx)).
			Style(s.Width(s.Fill), s.Padding(12, 16), s.Align(s.Center), s.Gap(14)).Children(func() {
			ui.Text(tpl.Icon).Style(s.FontSize(22), s.Width(30))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Text(T(tpl.Title)).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.SingleLine(true))
				ui.Text(T(tpl.Subtitle)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
			if existing != nil {
				ui.Text("✓ "+T("hinzugefügt")).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				ui.Button(T("Öffnen")).Key(fmt.Sprintf("%s-store-open-%d", keyPrefix, idx)).OnClick(func() {
					a.selectPanel(existing.ID)
					a.setTab(TabOverview)
				})
				return
			}
			ui.Button(T("＋ Hinzufügen")).Key(fmt.Sprintf("%s-store-add-%d", keyPrefix, idx)).OnClick(a.do(func() {
				a.addTemplate(tpl)
			}))
		})
	}
}

// addTemplate copies a template into the widget folder: on the desktop and the dashboard.
func (a *App) addTemplate(tpl *PanelSpec) {
	p := *tpl
	p.ID = a.uniquePanelID(tpl.ID, tpl.Title)
	p.PinnedFloating = !isMobile()
	p.Enabled = false
	a.approved.allow(&p) // OmaCove's own code
	if err := SavePanel(a.Config.PanelsDir, &p); err != nil {
		a.toast("⚠️ " + errText(err))
		return
	}
	a.panels = append(a.panels, &p)
	a.syncAllPanelRuntimes()
	if isMobile() {
		a.toast(fmt.Sprintf(T("„%s“ liegt jetzt auf dem Dashboard"), T(p.Title)))
		return
	}
	a.toast(fmt.Sprintf(T("„%s“ liegt jetzt auf dem Desktop und dem Dashboard"), T(p.Title)))
}
