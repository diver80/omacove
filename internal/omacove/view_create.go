package omacove

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var createExamples = []struct{ label, prompt string }{
	{"Docker-Container", "Laufende Docker-Container mit Status und Neustart-Knopf; in der Menüleiste die Anzahl"},
	{"Musik läuft", "Was gerade in Apple Music oder Spotify läuft, mit Cover-Farbe, Play/Pause und Weiter"},
	{"Bitcoin-Kurs", "Bitcoin- und Ethereum-Kurs in Euro mit Tagesänderung als kleine Sparkline, alle 5 Minuten"},
	{"Pull Requests", "Meine offenen GitHub Pull Requests (gh CLI) mit Review-Status; rot, wenn einer älter als 3 Tage ist"},
}

var createExamplesMobile = []struct{ label, prompt string }{
	{"Bitcoin-Kurs", "Bitcoin- und Ethereum-Kurs in Euro mit Tagesänderung als kleine Sparkline, alle 5 Minuten"},
	{"Wetter-Ticker", "Aktuelles Wetter und 3-Tage-Vorhersage für Berlin über open-meteo.com per fetch(), alle 15 Minuten"},
	{"Countdown", "Countdown bis Silvester in Tagen, Stunden und Minuten, aktualisiert jede Sekunde"},
	{"Hacker News", "Die 5 neuesten Top-Stories von Hacker News über die öffentliche Firebase-API per fetch()"},
}

// openCreate opens the "Neues Widget" dialog in the main window, with prompt as
// the description when given.
func (a *App) openCreate(prompt string) {
	if prompt != "" {
		a.prompt1Text.Set(prompt)
	}
	a.setTab(TabOverview)
	a.showCreate.Set(true)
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
func (a *App) renderCreateDialog() {
	ui.Dialog(a.showCreate, func(panel ui.Element) {
		panel.Key("create")
		dialogWidth(panel, 560)
		dragOver := ui.NewSignal(false)
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(560), s.Gap(14), s.When(dragOver, s.BorderWidth(2), s.BorderColor(s.Palette.Accent), s.Radius(10))).
			OnFileDrop(func(files []string) { a.addImages(&a.createImages, files) }).
			OnFileDragOver(func(over bool) { dragOver.Set(over) }).
			Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					ui.Text(T("Neues Widget")).Style(s.FontSize(18), s.FontWeight(s.Bold))
					desc := T("Beschreibe in einem Satz, was du sehen willst – die KI schreibt das Widget, prüft es und legt es auf Desktop und Dashboard. Ein Screenshot oder Mockup hilft oft mehr als viele Worte.")
					if isMobile() {
						desc = T("Beschreibe in einem Satz, was du sehen willst – die KI baut ein Widget (Timer oder API-Abfrage) und legt es aufs Dashboard.")
					}
					ui.Text(desc).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})

				placeholder := T("z. B. „CPU und Speicher rechts oben, rot ab 90 %“")
				if isMobile() {
					placeholder = T("z. B. „Bitcoin-Kurs in Euro, alle 5 Minuten“")
				}
				ui.TextArea(a.prompt1Text).
					Placeholder(placeholder).
					OnPaste(func(text string) bool { return text == "" && a.pasteImage(&a.createImages) }).Key("create-prompt").AutoFocus().
					Style(s.Height(96), s.Width(s.Fill))

				a.renderImageAttachments("create-images", &a.createImages)

				examples := createExamples
				if isMobile() {
					examples = createExamplesMobile
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.Text(T("Beispiele:")).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted))
					for idx, ex := range examples {
						prompt := T(ex.prompt)
						textButton(fmt.Sprintf("create-ex-%d", idx), T(ex.label), func() { a.prompt1Text.Set(prompt) })
					}
				})

				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
						ui.Text(func() string {
							a.rev.Get()
							return T("KI: ") + a.AI.ActiveProviderSummary()
						}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(180), s.SingleLine(true))
						ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Justify(s.End)).Children(func() {
							ui.Button(T("Abbrechen")).Key("create-cancel").OnClick(func() {
								a.showCreate.Set(false)
							})
							ui.PrimaryButton(T("Erstellen")).Key("create-submit").
								Disabled(func() bool {
									a.rev.Get()
									return a.busy || strings.TrimSpace(a.prompt1Text.Get()) == ""
								}).
								OnClick(a.do(func() {
									a.showCreate.Set(false)
									a.triggerPrompt1Create()
								}))
						})
					})
				})
			})
	})
}
