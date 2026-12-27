# OmaCove

Desktop widgets for macOS (and, with fewer features, Linux) – Übersicht-style JSX files that run a shell command and render HTML/CSS on your desktop, on a dashboard and in the menu bar – built by an AI from a single sentence, plus a keyboard launcher for apps and windows. Inspired by Omarchy and [Übersicht](https://tracesof.net/uebersicht/), written natively in Go with [`mygo`](https://github.com/egoist/mygo).

The name is short for **Omarchy on the Mac**: [Omarchy](https://omarchy.org) is DHH's opinionated Arch Linux + Hyprland setup, whose keyboard-first launcher and status bar inspired OmaCove. OmaCove is an independent project, not affiliated with Omarchy, and brings that idea to macOS without replacing the macOS desktop.

The interface is available in English and German: it follows the macOS language, and Settings → General → Language switches it.

## Features

- **Widgets are JSX files:** Every widget is one `<id>.jsx` file in the widget folder, in Übersicht's format: `command` (a shell command or a function using `run()`), `refreshFrequency`, `render(state, dispatch)`, `className` (with `css`), `updateState`, `init`. OmaCove adds `meta` (title, icon, tile size), `menubar` (the text in the menu bar) and `status` (ok/warn/crit). React hooks work (Preact). Save the file and OmaCove reloads it at once – on the desktop, the dashboard and in the popover.
- **Sidebar (macOS only):** Move the pointer to the right edge of the main display and a strip of icons fades in – one per widget, with its menu bar text under it and a dot when it warns. Click one and the widget opens next to the strip, looking as it does on the desktop; click elsewhere and it goes. The strip can also stay visible or come only with its shortcut (`⌃⌥W`).
- **On the desktop, the dashboard and in the menu bar:** Widgets sit on the desktop, below your windows, on every Space (macOS only); hold ⌥ to drag one into place. The dashboard shows them as tiles, and a widget can also show its own text in the menu bar with a popover. Four labelled switches per widget: Side, Desktop, Menu, Dash.
- **Themes:** Widgets use CSS variables (`var(--bg)`, `var(--fg)`, `var(--accent)`, `var(--red)` …) and follow the theme chosen in Settings (Tokyo Night, Catppuccin, Gruvbox, Nord, Everforest, Kanagawa, Rosé Pine …; on Omarchy the current Omarchy theme).
- **Create and change widgets with a sentence:** "+ New widget" describes a widget in one sentence; the AI (Gemini via Antigravity login or API key, or Claude) writes it, OmaCove compiles it, runs its command once and renders it, and gives the AI a round to fix what failed. Changes work the same way. Attach screenshots or mockups (button, drag & drop or ⌘V).
- **No AI at runtime:** Afterwards, widgets run locally with their own command – no AI calls, no tokens.
- **Launcher (`⌥ Space`):** One search field for apps, widgets and window layouts; driven with ↑↓ and ↵. As in [Omalauncher](https://github.com/SimonSchubert/omalauncher), a name opens what it names and a sentence goes to an agent: OmaCove's own AI, or a coding agent (Claude Code, Codex, Gemini CLI, Antigravity, opencode) that works in the widget folder and shows its steps in OmaCove. Optionally the launcher's bar floats on the desktop.
- **Coding agents write widgets too:** In the widget folder, `AGENTS.md` explains the widget format and lists the variables by name. `omacove check <id>.jsx` compiles a widget, runs its command once and renders it, with secret values shown as `$NAME`. Code written outside OmaCove runs only after you allow it – or right away, like Übersicht, with Settings → Widgets → "Run changed widgets without asking".
- **Exchange with omalauncher (preview):** A *data widget* – its command prints a small JSON contract (status, badge, metrics, rows) and its `meta` says `data: "omacove-data/1"` – exports to an OWL widget for the Android launcher [omalauncher](https://github.com/SimonSchubert/omalauncher) with `omacove export --owl <id>.jsx`, and such a file imports back with `omacove import --owl <file>.owl` (asked about before it runs; secrets travel as names only). See [docs/EXCHANGE.md](docs/EXCHANGE.md).
- **Gallery and sharing:** Add ready-made widgets (system, clock, weather, battery, focus timer) with one click. Share widgets as an `.omacove` file or via the clipboard, without secrets; a pasted `.jsx` imports too.
- **Upgrading from OmaMac 1.x:** 2.0 is a breaking rename (see the [changelog](CHANGELOG.md)). The first start moves the old data over once – the configuration folder, the Keychain entries, the Waybar modules – and converts the JSON panels to JSX widgets; the originals are kept in `.omacove/migrated/` in the widget folder.
- **Vault (macOS Keychain):** Widgets receive search terms and tokens as `$VARIABLE`; the AI only ever sees the name. The Jira Quick-Access instances add `$JIRA_<NAME>_URL`, `_EMAIL` and `_API_TOKEN` automatically.
- **Built-in modules:** Jira Quick-Access (JQL counters, board, ticket viewer; imports the instances from `~/.jira-quick-access/config.json`) and Atlassian Status.
  Two more work on the same Jira instances: **Jira Activity**, the activity stream of all sites like the Data Center gadget (your tickets or everything, optionally per project), and **Jira Week**, a Kanban board with a column per day that pages week by week, by last change, resolution or due date. Built-in modules keep their settings in the module (which instances, JQL or projects per instance) and can be duplicated, e.g. one week board per customer; the Jira instances themselves are managed under Settings.
- **Agent limits:** A built-in module shows how much of your Claude Code plan's 5-hour session and week is used, as `/usage` does, with the time until each resets and a mark where an even pace would be. It reads Claude Code's login from the keychain and sends it only to Anthropic. With Antigravity installed it also shows Antigravity's quota per group of models and your AI credits, asked from `agy` itself.
- **Log:** `~/Library/Logs/OmaCove/omacove.log` (Linux: `~/.config/omacove/omacove.log`) records failed widget commands and page errors, AI calls, Jira errors and agent starts, with vault values and tokens masked. Each widget lists its last runs, and a failing command turns it red.
- **Automatic updates** from the GitHub releases.

![Dashboard](docs/omacove-screenshots/16-dashboard.png)

![Panels](docs/omacove-screenshots/01-panels.png)

![Launcher](docs/omacove-screenshots/05-schnellstart.png)

![Agent limits](docs/omacove-screenshots/18-agenten-limits.png)

## Installation

```bash
brew install --cask diver80/tap/omacove
```

OmaCove then keeps itself up to date (signed updates from the [GitHub releases](https://github.com/diver80/omacove/releases)).

### Linux (Omarchy)

OmaCove runs on Linux too, made for [Omarchy](https://omarchy.org) (Hyprland and Waybar):

```bash
curl -fsSL https://github.com/diver80/omacove/releases/latest/download/install.sh | sh   # ~/.local/omacove.app and the omacove command
```

Waybar's tray shows an item's icon but not its text, so OmaCove's menu bar items become Waybar modules (`custom/omacove-1` … and `custom/omacove`) instead. OmaCove adds them to the Waybar configuration as it starts (backed up first; Settings › Waybar or `omacove waybar uninstall` takes them out again, `omacove waybar install` puts them back). On Omarchy's own bar (omarchy-shell) they are entries of `~/.config/omarchy/shell.json`:
- A module shows its item's text, such as "🤖 5% · 67%".
- Clicking a module opens the panel's popover. `⌘` opens the launcher, and a right-click opens the main window.
- The modules follow the panels you put in the menu bar, up to six; while a module runs, that panel has no tray icon.

`omacove open` opens the launcher from a key, for example `bindd = SUPER ALT, O, OmaCove, exec, omacove open` in `~/.config/hypr/bindings.conf`.

On Linux:
- Scripts run in zsh if it is installed, else in bash.
- Agents open in the system's terminal (`xdg-terminal-exec`) or the one chosen in the settings.
- Secrets live in the Secret Service (GNOME Keyring, KeePassXC …).
- The sidebar and the desktop layer are macOS-only: on Linux, widgets show in the top bar, their popovers, the dashboard and the main window.
- The window layouts of the launcher are macOS-only; Hyprland tiles windows itself.
- Panels whose scripts call macOS commands keep failing there.

### Android (experimental)

A prototype of OmaCove runs on Android (arm64): the dashboard, the widgets and the settings in a layout for phones. It is experimental and not part of the regular releases – APKs are published as prereleases from the `android` branch, and updates come from outside the app (for example through Obtainium). On Android the AI works only with an API key (no terminal sign-in), and the menu bar, sidebar, desktop layer and launcher are not there.

## Development

```bash
go test ./...
OMACOVE_SCREENSHOTS=1 go test ./internal/omacove -run TestGenerateScreenshots   # refresh the screenshots in docs/
go run ./cmd/omacove                                   # development run (no auto-update)
go tool mygo build -platform darwin/universal         # OmaCove.app + DMG in build.noindex/darwin-universal/ (.noindex: kept out of Spotlight/Launchpad)
./scripts/build.sh                                    # local builds for macOS, Linux and Windows (amd64 + arm64) in build.noindex/<os>-<arch>/
./scripts/build.sh mac linux                          # only some platforms; -t runs the tests first, -o sets the output folder, -h explains
```

`build.sh` publishes nothing. The desktop platforms need no cgo, so the Linux and Windows apps cross-compile on the Mac. They get a .deb, a .tar.gz with `install.sh` and a PKGBUILD, or an `OmaCove.exe` (plus an installer when NSIS is installed: `brew install makensis`). Linux is covered above; on Windows, what relies on AppleScript or the macOS terminals does not work yet. `./scripts/build.sh android` (experimental) needs the Android SDK and NDK.

## Release

1. Bump `version` in `mygo.json` and add a `## <version>` section to `CHANGELOG.md` (it becomes the release notes in the update dialog).
2. Commit, then run `./scripts/release.sh`: it tests, tags, builds, uploads the release to `diver80/omacove`, publishes it and updates the cask in `diver80/homebrew-tap`.

The secret update signing key lives at `~/Library/Application Support/mygo/update-keys/mygo-update.key` (or `MYGO_UPDATER_PRIVATE_KEY`). **Never put it in the repo, and keep a safe backup** – without it, installed apps can no longer accept updates.
