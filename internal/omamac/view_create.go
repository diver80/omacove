package omamac

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

var createExamples = []struct{ label, prompt string }{
	{"Docker-Container", "Laufende Docker-Container mit Status und Neustart-Knopf; in der Menüleiste die Anzahl"},
	{"Musik läuft", "Was gerade in Apple Music oder Spotify läuft, mit Cover-Farbe, Play/Pause und Weiter"},
	{"Bitcoin-Kurs", "Bitcoin- und Ethereum-Kurs in Euro mit Tagesänderung als kleine Sparkline, alle 5 Minuten"},
	{"Pull Requests", "Meine offenen GitHub Pull Requests (gh CLI) mit Review-Status; rot, wenn einer älter als 3 Tage ist"},
}

// openCreate opens the "Neues Widget" dialog in the main window, with prompt as
// the description when given.
func (a *App) openCreate(prompt string) {
	if prompt != "" {
		a.prompt1Text = prompt
	}
	a.setTab(TabOverview)
	a.showCreate = true
	if a.studioWin != nil {
		a.studioWin.Show()
		a.studioWin.Focus()
	}
	if a.walWin != nil {
		a.walWin.Hide()
	}
}

// renderCreateDialog describes a new widget in one sentence; the AI builds it, checks it
// and puts it on the desktop and the dashboard.
func (a *App) renderCreateDialog(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c.Key("create"), &a.showCreate, func() {
		dlg := ui.Column(c).Width(560).Gap(14)
		if files := dlg.DroppedFiles(); files != nil {
			a.addImages(&a.createImages, files)
		}
		if dlg.FileDragOver() {
			dlg.Border(2, t.Accent).Radius(10)
		}
		dlg.Children(func() {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, T("Neues Widget")).FontSize(18).Bold()
				ui.Text(c, T("Beschreibe in einem Satz, was du sehen willst – die KI schreibt das Widget, prüft es und legt es auf Desktop und Dashboard. Ein Screenshot oder Mockup hilft oft mehr als viele Worte.")).
					FontSize(12).TextColor(t.TextMuted)
			})

			ui.TextArea(c.Key("create-prompt"), &a.prompt1Text).AutoFocus().
				Placeholder(T("z. B. „CPU und Speicher rechts oben, rot ab 90 %“")).
				Height(96).FillWidth().
				OnPaste(func(text string) bool { return text == "" && a.pasteImage(&a.createImages) })

			a.renderImageAttachments(c, "create-images", &a.createImages)

			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, T("Beispiele:")).FontSize(11.5).TextColor(t.TextMuted)
				for idx, ex := range createExamples {
					if textButton(c, fmt.Sprintf("create-ex-%d", idx), T(ex.label)) {
						a.prompt1Text = T(ex.prompt)
					}
				}
			})

			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, T("KI: ")+a.AI.ActiveProviderSummary()).FontSize(11).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
				if ui.Button(c.Key("create-cancel"), T("Abbrechen")).Clicked() {
					a.showCreate = false
				}
				if ui.PrimaryButton(c.Key("create-submit"), T("Erstellen")).
					Disabled(a.busy || strings.TrimSpace(a.prompt1Text) == "").Clicked() {
					a.showCreate = false
					a.triggerPrompt1Create()
				}
			})
		})
	})
}
