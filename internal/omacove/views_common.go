package omacove

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Shared building blocks of the OmaCove views: one look for headings, sections,
// status and switches, so every view reads the same way.

func pillBadge(label string, bg, fg style.Color) ui.Element {
	return ui.Text(label).Style(style.FontSize(10.5), style.FontWeight(style.Bold), style.Padding(2, 8), style.Radius(10), style.Background(bg), style.TextColor(fg), style.SingleLine(true))
}

// closeButton draws a ✕ button that calls onClose; nothing when onClose is nil (inline previews).
func closeButton(key string, onClose func()) {
	if onClose == nil {
		return
	}
	ui.Button("✕").Key(key).Tooltip(T("Schließen")).OnClick(func() {
		onClose()
	})
}

func statusColors(t *ui.Theme, status string) (style.Color, style.Color) {
	switch strings.ToLower(status) {
	case "crit", "error", "danger":
		return t.Danger.Alpha(0.18), t.Danger
	case "warn", "warning":
		return t.Warning.Alpha(0.20), t.Warning
	case "info":
		return t.Accent.Alpha(0.18), t.Accent
	default:
		return t.Success.Alpha(0.18), t.Success
	}
}

// appVersion is the installed version from the app bundle, "dev" when run from source.
func appVersion() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return "dev"
}

// versionLabel is "v1.9.0", or "dev" when run from source.
func versionLabel() string {
	if v := appVersion(); v != "dev" {
		return "v" + v
	}
	return "dev"
}

// infoBox is a quiet hint in a dialog or form: a tinted box around what fn builds.
func infoBox(fn func()) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(style.Palette.Accent.Alpha(0.08)), style.BorderWidth(1), style.BorderColor(style.Palette.Accent.Alpha(0.25)), style.Gap(4)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Text("ℹ︎").Style(style.FontSize(12), style.TextColor(style.Palette.Accent))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(fn)
		})
	})
}

// storageNote says where secrets are kept: the Keychain, or – with the reason – a 0600 file.
func storageNote(storageErr, what, file string) {
	if storageErr == "" {
		ui.Text("🔒 "+what+T(" liegen im macOS-Schlüsselbund (ein Eintrag „")+activeSecretsService()+T("“).")).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
		return
	}
	ui.Text("⚠ "+what+T(" liegen in ~/.config/omacove/")+file+T(" (nur für dich lesbar), weil: ")+storageErr).Style(style.FontSize(11), style.TextColor(style.Palette.Warning))
}

// statusDot draws the small colored circle that stands for a status everywhere.
func statusDot(status string) {
	_, fg := statusColors(paletteTheme, status)
	ui.Row().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(fg))
}

// pageHeader draws a view's title, an optional muted line under it and, right
// of them, what actions builds.
func pageHeader(title, subtitle string, actions func()) {
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(title).Style(style.FontSize(19), style.FontWeight(style.Bold), style.SingleLine(true))
			if subtitle != "" {
				ui.Text(subtitle).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}
		})
		if actions != nil {
			actions()
		}
	})
}

// section draws a titled card: the settings' and the dialogs' grouping.
func section(key, title, hint string, fn func()) {
	ui.Column().Key(key).Style(style.Width(style.Fill), style.Padding(16, 18), style.Radius(10), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Surface), style.Gap(12)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
			ui.Text(title).Style(style.FontSize(14), style.FontWeight(style.Bold))
			if hint != "" {
				ui.Text(hint).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted))
			}
		})
		fn()
	})
}

// fixedCell centers what fn builds in a column of the given width, so the
// switches of a list line up under their column titles.
func fixedCell(width float32, fn func()) {
	ui.Row().Style(style.Width(width), style.Justify(style.Center), style.Align(style.Center)).Children(fn)
}

// panelStatusText is the short live status of a panel, as the menu bar shows it.
func panelStatusText(p *PanelSpec) string {
	if s := strings.TrimSpace(p.BadgeText); s != "" {
		return s
	}
	return p.Title
}

// panelMetaLine sums up how a panel refreshes: "Alle 60 s · Native · Stand 19:50:04".
func panelMetaLine(p *PanelSpec) string {
	kind := "Native"
	if p.Type == PanelTypeHTML {
		kind = "HTML"
	}
	parts := []string{fmt.Sprintf(T("Alle %d s"), p.RefreshSeconds), kind}
	if p.LastUpdated != "" {
		parts = append(parts, T("Stand ")+p.LastUpdated)
	}
	return strings.Join(parts, " · ")
}

// shortcutLabel shows a shortcut as macOS writes it: "Alt+Space" → "⌥ Space".
func shortcutLabel(s string) string {
	if s == "" {
		return ""
	}
	r := strings.NewReplacer("Cmd+", "⌘", "Command+", "⌘", "Ctrl+", "⌃", "Control+", "⌃",
		"Alt+", "⌥", "Option+", "⌥", "Shift+", "⇧")
	out := r.Replace(s)
	// a space between the symbols and the key reads better: "⌥Space" → "⌥ Space"
	for i, ch := range out {
		if !strings.ContainsRune("⌘⌃⌥⇧", ch) {
			if i > 0 {
				return out[:i] + " " + out[i:]
			}
			break
		}
	}
	return out
}

// textButton is a button that reads as a link in the accent color, for light
// actions inside text (examples, "Verlauf"). ui.Link would open a URL.
func textButton(key, label string, onClick func()) ui.Element {
	return ui.ButtonBase().Key(key).
		Style(style.Cursor(style.CursorPointer), style.Hover(style.Opacity(0.75))).
		OnClick(onClick).
		Children(func() {
			ui.Text(label).Style(style.FontSize(11.5), style.TextColor(style.Palette.Accent), style.SingleLine(true))
		})
}

// isNarrow reports whether the current window should use the compact single-column
// mobile layout (always on Android/iOS, or below 760 dp wide).
func isNarrow(c *ui.Context) bool {
	if isMobile() {
		return true
	}
	if c == nil {
		return false
	}
	w := c.Size().Get().Width
	return w > 0 && w < 760
}

// dialogWidth lets a dialog's panel hold content of width w: mygo's dialogs are
// at most 560 points wide, padding included, by default. On narrow/mobile screens
// the dialog shrinks to fit inside the viewport.
func dialogWidth(panel ui.Element, w float32) {
	c := ui.Current()
	var safe ui.Reader[ui.Insets]
	if c != nil && isMobile() {
		safe = c.SafeArea()
	}
	panel.Style(style.Dynamic(func() style.Attr {
		maxW := w + 40
		attrs := []style.Attr{style.Overflow(style.Scroll)}
		if isMobile() {
			attrs = append(attrs, style.Padding(16))
		}
		if c != nil {
			sz := c.Size().Get()
			if sz.Width > 0 && sz.Width-24 < maxW {
				maxW = max(sz.Width-24, 240)
			}
			if sz.Height > 0 {
				availH := sz.Height - 40
				if safe != nil {
					in := safe.Get()
					availH -= in.Top + in.Bottom
				}
				attrs = append(attrs, style.MaxHeight(max(availH, 200)))
			}
		}
		attrs = append(attrs, style.Width(maxW), style.MaxWidth(maxW))
		return style.Of(attrs...)
	}))
}
