package omacove

import (
	"fmt"
	"strings"
)

// widgetGuide is how a widget file works: AGENTS.md and the AI's prompt share it, so a
// widget a coding agent writes and one OmaCove's AI writes follow the same rules.
func widgetGuide() string {
	return fmt.Sprintf(`## A widget

A widget is ONE `+"`<id>.jsx`"+` file, written like an Übersicht widget (JSX, ES modules).
OmaCove shows it on the desktop, in the sidebar at the screen's edge (its `+"`meta.icon`"+`, the
first part of its menu bar text under it; a click opens the widget next to it, as on the
desktop), on its dashboard, in the menu bar and in a popover.

`+"```jsx"+`
import { css, run } from "uebersicht"

export const meta = { title: "Docker", icon: "🐳", subtitle: "Running containers", size: "small" }

// a shell command (/bin/zsh -c, in this folder) or a function(dispatch) – see below
export const command = "docker ps --format '{{.Names}}\\t{{.Status}}'"
export const refreshFrequency = 30000 // ms; false = only once

// the menu bar text and the status dot: strings or functions of the state
export const menubar = ({ output }) => "🐳 " + output.trim().split("\n").filter(Boolean).length
export const status = ({ error }) => (error ? "crit" : "ok") // ok | warn | crit | info

export const className = css`+"`"+`
  top: 24px; right: 24px; width: 260px; padding: 14px 16px;
  color: var(--fg); background: color-mix(in srgb, var(--bg) 85%%, transparent);
  border: 1px solid var(--border); border-radius: 14px;
  h3 { margin: 0 0 8px; font-size: 13px; color: var(--accent); }
  .row { display: flex; justify-content: space-between; font-size: 12px; color: var(--muted); }
`+"`"+`

export const render = ({ output, error }) => {
  if (error) return <div><h3>🐳 Docker</h3><div className="row">{error}</div></div>
  const rows = output.trim().split("\n").filter(Boolean).map((l) => l.split("\t"))
  return (
    <div>
      <h3>🐳 Docker</h3>
      {rows.map(([name, st]) => <div className="row" key={name}><span>{name}</span><b>{st}</b></div>)}
    </div>
  )
}
`+"```"+`

Exports (all optional except render):

- `+"`command`"+`: a shell string, run every `+"`refreshFrequency`"+` ms (default 1000). Its stdout becomes
  `+"`state.output`"+`, stderr of a failed run `+"`state.error`"+`. It is stopped after %d seconds.
  Or `+"`command = async (dispatch) => { … }`"+`: call `+"`run(\"cmd\")`"+` (a promise of stdout) as
  often as you like and `+"`dispatch({ type: \"DATA\", … })`"+` the result. For HTTP/HTTPS APIs you can
  also call `+"`fetch(url, init)`"+` (returns a promise with `+"`ok`, `status`, `text()`, `json()`"+`),
  which works on mobile (Android/iOS) too, where shell commands are not available.
- `+"`refreshFrequency`"+`: ms between runs, `+"`false`"+` for once. Keep it as slow as the data allows
  (system values 2000–5000, web APIs 60000 or more).
- `+"`render(state, dispatch)`"+`: JSX (React/Preact; hooks work). `+"`dispatch(event)`"+` from buttons.
- `+"`initialState`"+` and `+"`updateState(event, previous)`"+`: your own state; without updateState an
  event is merged into the state. A command's event is `+"`{ type: \"UB/COMMAND_RAN\", output, error }`"+`.
- `+"`init(dispatch)`"+`: runs once at start (timers: `+"`setInterval(() => dispatch({type: \"TICK\"}), 1000)`"+`).
- `+"`className`"+`: a string or `+"`css`…``"+` for the widget's box. Position it with top/left/right/bottom
  on the desktop; without a position OmaCove stacks it on the right. The user moves it with ⌥-drag.
- `+"`meta`"+`: `+"`title`, `icon`, `subtitle`, `size`"+` (dashboard tile: small, medium, tall or wide) and
  `+"`vault`"+`: the vault variables the command and run() calls use, e.g. `+"`vault: [\"JIRA_X_API_TOKEN\"]`"+` – a fixed list of strings (OmaCove reads it from the text; computed values grant nothing).
  A widget gets only these, and only after the user allowed its code in OmaCove.
  Optional `+"`data: \"omacove-data/1\"`"+` (with `+"`strings`, `actions`"+`): a data widget whose literal command prints
  status, badge, metrics, rows as JSON; `+"`omacove export --owl <id>.jsx`"+` makes an omalauncher widget of it (docs/EXCHANGE.md in the OmaCove repo).

Approval: a new or changed widget file – also one OmaCove's AI wrote – runs nothing (no
command, no run(), no JavaScript, no fetch) until the user allows exactly that code in OmaCove.
`+"`omacove check`"+` runs a file that is not allowed with placeholders () instead of the values.
- `+"`menubar`"+`: the menu bar text, short ("🐳 3", "⚡ 12%%"). `+"`status`"+`: ok, warn, crit or info.

Modules:

- `+"`uebersicht`"+`: `+"`css`, `styled`, `keyframes`, `injectGlobal`, `run`"+`.
- `+"`omacove`"+`: `+"`open(url)`"+` (opens a link or app URL), `+"`refresh()`"+` (runs the command now),
  `+"`<Panel subtitle metrics rows actions />`"+` (metrics: label, value, unit, status, progress 0–100; rows: left, right, badge, status, url; actions: label + command or url) and
  `+"`panelState(base, output)`"+` (merges JSON or KEY=VALUE output into such a panel).
- `+"`react`"+` / `+"`preact`"+` (hooks), and data files next to the widget (.json, .css, .txt, .svg):
  `+"`import data from \"./data.json\"`"+`. No other scripts: all code stays in the widget file.

Look:

- Use the theme's CSS variables, never fixed colours: `+"`%s`"+`.
  They follow the user's Omarchy theme. Backgrounds: `+"`color-mix(in srgb, var(--bg) 85%%, transparent)`"+`.
- Small and calm: 12–13px text, tabular numbers, rounded 12–16px, no big headings, no shadows.
- Links (`+"`<a href>`"+`) open in the browser. Nothing is fetched from the web in render: use the command.
- On the dashboard and in the popover the box is laid out inline (no position), so don't rely on it.
`, int(commandTimeout.Seconds()), strings.Join(themeVarNames(), "`, `"))
}

// themeVarNames lists the CSS variables of the theme palette.
func themeVarNames() []string {
	return []string{"--bg", "--fg", "--muted", "--surface", "--border", "--accent", "--red", "--green", "--yellow", "--blue", "--magenta", "--cyan"}
}
