package omacove

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Widgets take their colors from a theme, as Omarchy's apps do: CSS variables such as
// var(--accent), so one switch in the settings recolors all of them. "omarchy" follows
// the theme Omarchy has set (Linux), read from ~/.config/omarchy/current/theme.

type themePalette struct {
	ID, Name                                string
	Light                                   bool
	BG, FG, Muted, Surface, Border, Accent  string
	Red, Green, Yellow, Blue, Magenta, Cyan string
}

var themePalettes = []themePalette{
	{ID: "tokyo-night", Name: "Tokyo Night", BG: "#1a1b26", FG: "#c0caf5", Muted: "#7982a9", Surface: "#24283b", Border: "#33384f", Accent: "#7aa2f7",
		Red: "#f7768e", Green: "#9ece6a", Yellow: "#e0af68", Blue: "#7aa2f7", Magenta: "#bb9af7", Cyan: "#7dcfff"},
	{ID: "catppuccin", Name: "Catppuccin", BG: "#1e1e2e", FG: "#cdd6f4", Muted: "#7f849c", Surface: "#313244", Border: "#45475a", Accent: "#89b4fa",
		Red: "#f38ba8", Green: "#a6e3a1", Yellow: "#f9e2af", Blue: "#89b4fa", Magenta: "#cba6f7", Cyan: "#94e2d5"},
	{ID: "catppuccin-latte", Name: "Catppuccin Latte", Light: true, BG: "#eff1f5", FG: "#4c4f69", Muted: "#8c8fa1", Surface: "#e6e9ef", Border: "#ccd0da", Accent: "#1e66f5",
		Red: "#d20f39", Green: "#40a02b", Yellow: "#df8e1d", Blue: "#1e66f5", Magenta: "#8839ef", Cyan: "#179299"},
	{ID: "gruvbox", Name: "Gruvbox", BG: "#282828", FG: "#ebdbb2", Muted: "#928374", Surface: "#3c3836", Border: "#504945", Accent: "#d79921",
		Red: "#fb4934", Green: "#b8bb26", Yellow: "#fabd2f", Blue: "#83a598", Magenta: "#d3869b", Cyan: "#8ec07c"},
	{ID: "nord", Name: "Nord", BG: "#2e3440", FG: "#d8dee9", Muted: "#7b88a1", Surface: "#3b4252", Border: "#434c5e", Accent: "#88c0d0",
		Red: "#bf616a", Green: "#a3be8c", Yellow: "#ebcb8b", Blue: "#81a1c1", Magenta: "#b48ead", Cyan: "#88c0d0"},
	{ID: "everforest", Name: "Everforest", BG: "#2d353b", FG: "#d3c6aa", Muted: "#859289", Surface: "#343f44", Border: "#475258", Accent: "#a7c080",
		Red: "#e67e80", Green: "#a7c080", Yellow: "#dbbc7f", Blue: "#7fbbb3", Magenta: "#d699b6", Cyan: "#83c092"},
	{ID: "kanagawa", Name: "Kanagawa", BG: "#1f1f28", FG: "#dcd7ba", Muted: "#727169", Surface: "#2a2a37", Border: "#363646", Accent: "#7e9cd8",
		Red: "#e46876", Green: "#98bb6c", Yellow: "#e6c384", Blue: "#7e9cd8", Magenta: "#957fb8", Cyan: "#7aa89f"},
	{ID: "rose-pine", Name: "Rosé Pine", BG: "#191724", FG: "#e0def4", Muted: "#6e6a86", Surface: "#1f1d2e", Border: "#26233a", Accent: "#c4a7e7",
		Red: "#eb6f92", Green: "#31748f", Yellow: "#f6c177", Blue: "#9ccfd8", Magenta: "#c4a7e7", Cyan: "#ebbcba"},
	{ID: "ristretto", Name: "Ristretto", BG: "#2c2525", FG: "#fff1f3", Muted: "#948a8b", Surface: "#403838", Border: "#5b5353", Accent: "#f38d70",
		Red: "#fd6883", Green: "#adda78", Yellow: "#f9cc6c", Blue: "#85dacc", Magenta: "#a8a9eb", Cyan: "#85dacc"},
	{ID: "matte-black", Name: "Matte Black", BG: "#121212", FG: "#bebebe", Muted: "#8a8a8d", Surface: "#1e1e1e", Border: "#333333", Accent: "#e68e0d",
		Red: "#d35f5f", Green: "#9fb36a", Yellow: "#e6b450", Blue: "#7d9ac0", Magenta: "#b88ac4", Cyan: "#7fb7b7"},
}

// DefaultTheme is the widgets' theme until the user picks another.
const DefaultTheme = "tokyo-night"

// ThemeOmarchy follows Omarchy's current theme.
const ThemeOmarchy = "omarchy"

func paletteByID(id string) (themePalette, bool) {
	for _, p := range themePalettes {
		if p.ID == id {
			return p, true
		}
	}
	return themePalette{}, false
}

// currentPalette resolves the configured theme.
func currentPalette(id string) themePalette {
	if id == ThemeOmarchy || id == "" && goos == "linux" {
		if p, ok := omarchyPalette(); ok {
			return p
		}
	}
	if p, ok := paletteByID(id); ok {
		return p
	}
	p, _ := paletteByID(DefaultTheme)
	return p
}

var hexColor = regexp.MustCompile(`#[0-9a-fA-F]{6}`)

// omarchyPalette reads Omarchy's current theme: its colors.toml when there is one, else
// a palette of the same name.
func omarchyPalette() (themePalette, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return themePalette{}, false
	}
	dir := filepath.Join(home, ".config", "omarchy", "current", "theme")
	target, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return themePalette{}, false
	}
	name := filepath.Base(target)
	if b, err := os.ReadFile(filepath.Join(home, ".config", "omarchy", "current", "theme.name")); err == nil {
		name = strings.TrimSpace(string(b))
	}
	base, ok := paletteByID(name)
	if !ok {
		base, _ = paletteByID(DefaultTheme)
	}
	base.ID, base.Name = ThemeOmarchy, "Omarchy ("+name+")"
	f, err := os.Open(filepath.Join(target, "colors.toml"))
	if err != nil {
		return base, true
	}
	defer f.Close()
	colors := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		if hex := hexColor.FindString(v); hex != "" {
			colors[strings.TrimSpace(k)] = hex
		}
	}
	set := func(dst *string, keys ...string) {
		for _, k := range keys {
			if v := colors[k]; v != "" {
				*dst = v
				return
			}
		}
	}
	set(&base.BG, "background")
	set(&base.FG, "foreground")
	set(&base.Accent, "accent", "color4")
	set(&base.Red, "color1")
	set(&base.Green, "color2")
	set(&base.Yellow, "color3")
	set(&base.Blue, "color4")
	set(&base.Magenta, "color5")
	set(&base.Cyan, "color6")
	set(&base.Muted, "color8")
	set(&base.Surface, "selection_background", "color0")
	return base, true
}

// themeCSS is the :root block with the theme's variables, for the widget pages.
func themeCSS(id string) string {
	p := currentPalette(id)
	scheme := "dark"
	if p.Light {
		scheme = "light"
	}
	return fmt.Sprintf(`:root { color-scheme: %s;
  --bg: %s; --fg: %s; --muted: %s; --surface: %s; --border: %s; --accent: %s;
  --red: %s; --green: %s; --yellow: %s; --blue: %s; --magenta: %s; --cyan: %s;
  --background: var(--bg); --foreground: var(--fg); }
`, scheme, p.BG, p.FG, p.Muted, p.Surface, p.Border, p.Accent, p.Red, p.Green, p.Yellow, p.Blue, p.Magenta, p.Cyan)
}

// themeNames lists the themes for the settings: id and name.
func themeChoices() (ids, names []string) {
	if goos == "linux" {
		ids = append(ids, ThemeOmarchy)
		names = append(names, T("Wie Omarchy"))
	}
	for _, p := range themePalettes {
		ids = append(ids, p.ID)
		names = append(names, p.Name)
	}
	return ids, names
}
