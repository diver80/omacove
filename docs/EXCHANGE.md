# Exchanging widgets with omalauncher — `omacove-data/1`

OmaCove widgets are JSX (Übersicht's format); [omalauncher](https://github.com/SimonSchubert/omalauncher)
widgets are OWL. Neither side renders the other's language. What both share is the **data**: a shell
command that prints JSON, refreshed on an interval, drawn as metrics, rows and buttons. This document fixes
that data as a small, versioned contract, so a *data widget* can move between the two:

```
omacove export --owl sys-pulse.jsx -o sys-pulse.owl   # OmaCove → omalauncher
omacove import --owl sys-pulse.owl                     # omalauncher → OmaCove (asks before it runs)
```

Version: **`omacove-data/1`** (this document). A later, incompatible version gets a new number; both tools
refuse a version they don't know.

## 1. The output: what the command prints

One JSON object on stdout ([JSON Schema](exchange.schema.json)). Every field is optional; unknown fields are
ignored, so a command can carry extra data for its own JSX `render()`.

| field | type | meaning |
|---|---|---|
| `status` | `"ok"` \| `"warn"` \| `"crit"` \| `"info"` | overall state: OmaCove's status dot and menu bar, the colour of the badge in OWL |
| `badge` | string | short text: the menu bar text in OmaCove, the header's right text in OWL |
| `metrics` | list of `{label, value, unit?, status?, progress?}` | key figures; `value` is text (`"42%"`, `"0.73"`), `progress` 0–100 draws a bar |
| `rows` | list of `{title, detail?, status?, url?}` | list lines; a row with an `https://` `url` opens it when tapped |
| `actions` | list of `{label, url}` | links that depend on the data (only `https://`); buttons that run commands are metadata, below |

```json
{"status":"warn","badge":"Load 0.73 · 84%",
 "metrics":[{"label":"Root Disk Used","value":"84%","unit":"SSD","status":"warn","progress":84}],
 "rows":[{"title":"System Uptime","detail":"3d 2h","status":"ok"}],
 "actions":[{"label":"Dashboard","url":"https://grafana.example.com"}]}
```

Why actions with commands are not in the output: a command that comes out of a command's output would run
without anyone having seen it. Commands are fixed text in the widget file, where the approval sees them.

## 2. The metadata: what the widget file declares

A JSX widget opts in with **`data: "omacove-data/1"` in `meta`**. Everything is read from the file's text,
never by running it, so it must be literal (strings, lists, objects; no `${…}`, variables or calls):

```js
export const meta = {
  title: "System Pulse",                 // en text; also omalauncher's title
  subtitle: "Load, disk and uptime",     // en text
  icon: "⚡",
  size: "medium",                        // small 3x2 · wide 6x2 · tall 3x4 · medium 6x3 (OWL grid cells)
  vault: [],                             // vault variable NAMES the command needs; never values
  data: "omacove-data/1",                // the opt-in
  strings: { de: { subtitle: "Last, Speicher und Laufzeit", refresh: "Neu laden" } },
  actions: [{ id: "monitor", label: "Monitor", command: "top", terminal: true }],
}
export const command = `…prints the JSON above…`   // a literal string: no function, no run(), no ${…}
export const refreshFrequency = 15000              // ms, ≥ 1000
```

- **Texts:** `title`, `subtitle` and each action's `label` are English. `strings.<lang>` (`de`, `fr`, …) translates
  them by key: `title`, `subtitle`, `loading`, `refresh` and the actions' `id`s. Texts from the command's JSON
  (labels, row titles) stay as the command prints them. The OWL file carries every set whole, and always a `de`
  set, so omalauncher never falls back to English with a warning: a key the widget doesn't translate gets
  the English text, except `de`'s `refresh` ("Aktualisieren"). The import drops these fill-ins again.
- **Actions:** `{id, label, command}` runs a one-line command (OWL `run()`; with `terminal: true`, OWL's
  `terminal()`), `{id, label, url}` opens an `https://` link. They are the exported widget's buttons; OmaCove
  itself draws what the widget's `render()` draws.
- **Vault:** names only. omalauncher's `secret` states only reach `http()`/`post()`/`ws()`, not `cmd()`, so on the
  phone such a command needs the variables in its Linux environment; the export lists the names in a comment.

## 3. Mapping

| contract | OmaCove (JSX) | omalauncher (OWL, level 16) |
|---|---|---|
| `command`, `refreshFrequency` | `command`, `refreshFrequency` | `source d = cmd("""…""") every 15s json` (bash in Arch Linux; needs omalauncher's Linux download) |
| `status`, `badge` | `status()`, `menubar()`, header | header text and its colour (a `warn`/`crit` badge is filled) |
| `metrics`, `rows`, `actions` (links) | `render()` (free) | the generic template: `Grid` of metrics with `Progress`, rows with `onTap: url(…)`, link buttons |
| `meta.actions` | the widget's own buttons | `Button { onTap: run('…') / terminal('…') / url("…") }` |
| `title`, `subtitle`, `strings` | `meta`, `meta.strings` | `strings { en { … } de { … } }`, `str.title` |
| `icon`, `size` | `meta.icon`, `meta.size` | `let glyph`, `size: 6x3` (`minSize: 3x2`) |
| `vault` | `meta.vault` (the grant) | `// vault: A, B` comment (names only) |
| — | `menubar`, sidebar, popover, CSS | — (a phone tile has no menu bar) |

The OWL side is one fixed template ([`sys-pulse.owl`](examples/sys-pulse.owl) is the export of
[`sys-pulse.jsx`](examples/sys-pulse.jsx)); only its values change. Its first comment carries the marker
`// omacove-data/1, template 2`.

Status colours are the Omarchy theme's: `ok` green, `warn` yellow, `crit` red, `info` (or no status) neutral
(`foreground` for text, `dark_foreground` for bars and dots), for the badge (by `status`) and for each metric's
value and bar and each row's dot (by their own `status`). Some themes (hackerman) make red and yellow shades of
green; the filled `warn`/`crit` badge still stands out there.

**Template versions.** The JSON contract stays `omacove-data/1`; the layout has its own number.

| template | marker | changes |
|---|---|---|
| 1 | `// omacove-data/1:` | first version: medium 6x4, only the translated texts in `de`, `info` blue |
| 2 | `// omacove-data/1, template 2:` | medium 6x3, every language set whole (always `de`), neutral `info`, coloured metric values, filled `warn`/`crit` badge |

The export writes template 2; the import reads both (each exactly as that template wrote it) and refuses a
newer one. A template 1 file imports to the same widget, and exporting it again gives template 2.

## 4. Export and import

- **`omacove export --owl <id>.jsx [-o file.owl]`** writes the template for a data widget (stdout without `-o`;
  `-o` never overwrites). It refuses, with the reason: a widget without the opt-in, an unknown version, a
  non-literal `meta`, `command` or `vault`, a command function, `"""` in the command, an action that isn't
  `https://` or a one-line command, texts OWL can't quote, and a widget that contains a vault *value*.
- **`omacove import --owl <file>.owl [-o file.jsx]`** reads an OWL file with the marker and writes a new JSX data
  widget into the widget folder (never over an existing file). The file must be exactly the template with its
  values: another layout, source (`android.*`, `http`, `ws`, `file`), `state`, trigger, `onTap` on the tile or
  a command built at runtime is refused, as is every OWL file without the marker.
- `export(import(x)) == x` for every file the exporter writes (comments, blank lines and indentation aside).
  The command is compared without its common indent and outer blank lines (OWL's `"""` removes them).
- The command must work in both places to be useful: POSIX/bash with a Linux branch (`uname` check), as
  `sys-pulse` does. Neither tool checks that.

## 5. Security

- **Secrets are never exported.** Only variable names travel; export reads no vault value, and refuses a
  widget whose text contains one. Imported widgets declare `meta.vault` from the names and get nothing until
  the user allows them.
- **Nothing imported runs unseen.** An import only writes a file. OmaCove treats it like any new widget: no
  command, `run()` or vault until the user allows exactly that file in the review box (`docs/SECURITY.md`). The
  import prints the generated code that comes from the OWL file (meta, command, interval) exactly as written,
  plus the command, the buttons' commands and the vault names, so they can be read first.
- **Texts stay data.** Imported texts reach the JSX only as escaped string literals, never in a comment or as
  code. Texts, button commands and urls must be one line without control characters, line separators
  (U+2028, U+2029, U+0085) or bidi controls; the command may hold newlines and tabs only. Anything else is
  refused, on export and on import. Export stops if the vault can't be loaded for the vault-value check.
- **No runtime-built commands.** Commands are fixed text on both sides; links from the JSON open only if they
  are `https://`.

## 6. Out of scope

- Free-form layouts: JSX `render()` with HTML/CSS, OWL `Canvas`, `Shader`, 3D, `screen { }`, faces, apps, panels.
- OWL-only sources: `android.*` (battery, notifications, media, …), `http()`/`ws()` from Android, `state`,
  triggers (`every`, `at`, `on`, `when`), `requires { pacman: … }`.
- HTML widgets, OmaCove's menu bar/sidebar/popover specifics, Übersicht widgets without the opt-in.
- A desktop OWL renderer or a lossless round trip of arbitrary widgets.
