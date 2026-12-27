# omacove
OmaCove 2.0 (formerly OmaMac): desktop widgets for macOS as Übersicht-style JSX files – on the desktop layer, in the sidebar, on the
dashboard and in the menu bar – written by an AI from one sentence, plus a keyboard launcher. One pure-Go binary (`cmd/omacove`, code in
`internal/omacove`, widget runtime in `internal/omacove/widgetrt`) on [`mygo`](https://github.com/egoist/mygo) 1.0 (retained, signal-based
UI). Also runs on Linux (Omarchy: Waybar/Quickshell); an Android build exists as an unpublished prototype.

## Product
- **For** people who live in the menu bar and on the keyboard: developers on macOS (primary, the maintainer's daily driver) and
  Omarchy/Hyprland on Linux.
- **Must do well:** a widget from one sentence; widgets refresh locally by their own command with **no AI at runtime**; vault secrets stay
  secret; the launcher (`⌥ Space`) and the sidebar are instant; coding agents can write widgets in the widget folder and check them with
  `omacove check <id>.jsx`; 1.x users keep their panels (converted to JSX on first start), approvals and Keychain entries.
- **Won't:** no OmaCove account, server or telemetry; no Electron; no AI call while widgets refresh; never run a command the user hasn't
  allowed; never show or export a secret value. Windows and Android builds exist but are best effort / prototype.

## Design
Native mygo UI, calm and dense, Omarchy-inspired; reuse the components in `views_common.go` before making new ones. Widgets themselves are
HTML/CSS rendered by Preact in a web view and use the theme's CSS variables (`var(--bg)`, `var(--fg)`, `var(--accent)` …, `theme.go`). Check
every view you change empty, full, failing (red widget), small and large, light and dark, and in the places a widget appears (desktop,
sidebar, dashboard tile, popover). The UI is German and English (see Language).

## Widgets (JSX, Übersicht's format)
- One `<id>.jsx` file per widget in the widget folder (`~/.config/omacove/panels/`): `command` (shell string or a function using `run()`),
  `refreshFrequency`, `render`, `className`/`css`, `updateState`, `init`, plus OmaCove's `meta`, `menubar`, `status`. Imports come from
  `"uebersicht"` or `"omacove"` (`"omamac"` still works).
- esbuild compiles them (`widget_compile.go`); the logic runs in goja, one engine per widget (`widget_logic.go`, `widget_engine.go`); pages
  render with Preact in web views served from the `widget://` scheme (`serveWidgets`). The widget folder's own `AGENTS.md`
  (`widget_guide.go`) is what coding agents in that folder read – keep it in step with the format.
- 1.x names keep working: `omamac` command, `.omamac` share files, `~/.config/omamac` (moved, link left), the Keychain service
  `de.diver80.omamac`. Don't rename these without a migration.

- **Data widgets / omalauncher (`exchange.go`, `docs/EXCHANGE.md`):** `meta.data: "omacove-data/1"` opts a widget into
  `omacove export --owl` (one generic OWL template) and `import --owl` (only files that are exactly that template). Both read
  the source text, never run it; import only writes a new, unapproved file; vault names only. Keep the contract, the schema
  (`docs/exchange.schema.json`) and the golden `docs/examples/sys-pulse.owl` in step (`TestExchange*`).

## Security
The rules below are what every change must hold. Where the code on this branch does not hold one yet, list it under "Known gaps"
(with its issue); never add a new one.

- **Widget commands run with your rights:** `runWidgetShell` (`widget_engine.go`) runs `scriptShell() -c <command>` in the widget folder with
  the vault variables its approval grants as environment variables and a timeout (`commandTimeout`). Treat every command and every `run()` string
  as untrusted input.
- **Approve before first run (model: `docs/SECURITY.md`):** a widget's approval is the fingerprint of its whole `.jsx` file
  (`commandFingerprint`, `approvals` in `panel_watch.go`, stored in `approved-commands.json` next to the config, outside the widget
  folder) and covers exactly the version the review box showed (`allowPanelShown`: if the file changed meanwhile, nothing is
  allowed). Nothing runs before that – not what the built-in AI writes or refines, not a file an agent or editor writes, not an
  import, not a restored AI step; until then OmaCove loads no logic, runs no command and serves no bundle. Only OmaCove's own
  templates are allowed as delivered (`shipped`). The AI's own check is dry (`checkWidgetMode` with `dry`): compile, load and
  render, no `command`, `run()`, `fetch()` or vault. Every path that runs a command – the engine's loop, `WidgetBridge.Run`,
  `runWidgetCommand` – goes through `widgetAllowed`; never add one around it. `omacove check` runs a file once because its
  caller asked; real vault values only for an allowed file in the widget folder and only its grant, otherwise placeholders.
- **Vault per widget:** a widget gets only the variables in its static `meta.vault` (a literal list, read from the text, never by
  running it; computed values grant nothing), stored with the shown fingerprint in `approved-vault.json` (`vaultFor`,
  `widgetVaultEnv`). Without `meta.vault`: the names its code uses, fixed at approval. Approvals from before the grants are
  migrated once to the names the code and the local scripts it calls inside the widget folder use – never the whole vault.
- **"Run changed widgets without asking"** (`Config.TrustWidgetFolder`) runs unapproved code, but **without any vault value**
  (`vaultFor` needs the approval of exactly that code).
- **Web views run widget JavaScript:** a page reaches Go only through `WidgetBridge` (`mygo.BindAs("OmaCove", …)`). Each page is
  bound to its widget(s) when OmaCove creates it, by a one-time token in its URL (`claimPage`, `pageServes` in
  `widget_engine.go`); a foreign page gets 403 for the widget's document and bundle. Every bridge method that reads, runs,
  opens or changes something starts with the one check `bridgeAllows` (`Run`: `pageCallers`), which resolves the calling page
  to what OmaCove created it for and never trusts an id the page passes: `Hello`, `Dispatch`, `Refresh`, `Run` need the page's
  own widget, its code given to that page and allowed now; `Move`, `ToggleDesktop`, `OnDesktop`, `SidebarStudio` the page's own
  widget (they run nothing); `Open` a page whose widget code is all allowed. Global calls are host-only: the sidebar page
  (`hostSidebar`: `SidebarHello`, `SidebarOpen`, `SidebarPeek`, `SidebarStudio` at any widget) and the desktop layer
  (`hostDesktop`: `SetDesktopMode`, `Regions`) get their own token kind (`mintHost`/`claimHost`). A new bridge method goes
  through `bridgeAllows` and into the table test in `widget_bridge_ownership_test.go`. A desktop page shared by several widgets
  gets only the vault variables all of them are granted. Tokens are released when their page closes (`pageGone`, swept in
  `mintHost`); above 256 unclaimed tokens the oldest go. `Open` (`openURL`) only opens `http(s)://` and `mailto:`. `fetch()`
  in the goja engine allows only `http(s)://`. Never pass vault values into a page or into `initialState`.
- **Files stay in the widget folder:** imports (`widget_compile.go`) and the `files/` route resolve symlinks and refuse anything
  outside the folder and OmaCove's vault, approvals and config; widgets import only runtime modules and data files.
- **Known gaps:** none. The PR that fixes a gap updates this section in the same PR.
- **Vault values never reach an AI prompt:** the AI and agents get names and descriptions only (`credentialCatalogText`, `omacove vars`).
  `omacove check` hands a widget only its granted variables (`onlyVariables` + `vaultFor`, `cli.go`). Values live in ONE
  Keychain / Secret Service item (`secrets.go`), in the 0600 vault file only as fallback. Export/share carries names only.
- **Never print secrets:** logs, `omacove check` output, errors, tests and chat show `$NAME`, never a value (`maskSecrets`, `applog.go`,
  `maskingWriter` in `cli.go`). Claude Code's login (`agent_usage.go`) goes only to Anthropic, never stored or logged.
- **AI CLI sandboxing:** background agents (`agent_run.go`) run in the widget folder only, may edit only files there and run only
  `omacove check/vars/log` (`claudeAgentTools`); keep their tool/sandbox flags restrictive and their output bounded. Prompts quote user
  text; never build a shell line from it.
- **Android:** no shell commands and no `run()` (`isMobile()`); widgets use `fetch()` instead, and AI works only through API keys.
- Not a concern: protecting the user from their own widgets once approved; local attackers with the user's account.

## Commands
- `go vet ./... && go test -race -count=1 ./...`: the check (see below)
- `./scripts/smoke.sh`: builds `omacove` and runs `omacove check` on a good and a broken JSX widget in a throwaway HOME with
  `OMACOVE_NO_KEYCHAIN=1` (see below)
- `go run ./cmd/omacove`: development run (no auto-update); `./scripts/build.sh [mac|linux|windows|android]`: local builds, publishes nothing
- `OMACOVE_SCREENSHOTS=1 go test ./internal/omacove -run TestGenerateScreenshots`: refresh `docs/omacove-screenshots`

## Check your work
`go vet ./... && go test -race -count=1 ./...` must pass before you say a change is done. CI (`.github/workflows/check.yml`, checks
`linux` and `macos`) runs it again from a fresh checkout, builds `./cmd/omacove` and runs `scripts/smoke.sh`, which uses the real program:
a valid widget must exit 0 with `Menu bar: "CI ok" · status: "ok"`, a widget whose command fails must exit 1. Then start the app
(`go run ./cmd/omacove`) and use what you changed. Rules the check holds: widgets compile, load and render; a failing command turns the
widget red; secrets are masked; held widgets don't run; DE/EN texts exist (`i18n_test.go`); the rename keeps 1.x data (`rename_test.go`).
- **Never touch the user's real data in tests:** not `~/.config/omacove/` or `~/.config/omamac/` (config, widgets,
  `approved-commands.json`, vault), not `~/Library/Logs/OmaCove`, not the Keychain or Secret Service. Use `t.TempDir()` +
  `t.Setenv("HOME", …)` and swap the stores with `useMemSecrets(t)` (`secrets_test.go`). Running the binary (smoke tests, trying
  `omacove check`) needs `OMACOVE_NO_KEYCHAIN=1` and a throwaway HOME: a config without a vault file seeds example values and saves them
  over the `vault:` entries of the real Keychain item, `-config` does not redirect that (issue #9). `smoke.sh` sets both and aborts if the
  throwaway HOME resolves to the caller's real HOME or a child process doesn't see `OMACOVE_NO_KEYCHAIN=1`/`OMAMAC_NO_KEYCHAIN=1`.
- **UI-thread discipline (mygo 1.0):** UI state belongs to the main thread. Goroutines (widget runs, AI, agents, Jira, bridge calls from
  web views) work on snapshots/clones and apply results only through `a.updateUI(func(){…})` (`ui.go`) or `mygo.RunOnMain`; never block
  the UI thread on network, scripts, AI or a widget's JavaScript (goja calls are time-limited by `guard`).
- **Reactive rendering (`state.go`):** state a control edits is a `*ui.Signal` made in `initSignals`; plain fields are read inside
  `a.live(…)` (a `ui.DynamicOn` keyed on `a.rev`) and every change to them ends with `a.touch()` – through `a.do(fn)` in handlers or
  `updateUI` from goroutines. Inside `live`, read signals with `Peek`. Keep text inputs out of live sections where you can (a rebuilt
  section loses their focus); anything that must follow typed text uses `ui.DynamicOn(sig.Get, …)` or `ui.Show`. Give elements in lists
  stable keys from IDs, never loop indices of reorderable lists.
- **Race-free headless UI tests:** tests that render use `ui.NewTester` / `ui.Render` and must stay clean under `-race`; don't start
  widget engines, file watchers or refresh goroutines in them unless the test waits for and stops them.
- **macOS + Linux (+ Android):** pure Go, `CGO_ENABLED=0` for desktop, so macOS/Linux/Windows cross-compile. Branch on `goos`
  (`platform.go`, tests override it; `isMobile()` for Android/iOS) or `//go:build` tags (`widget_desktop_darwin.go`/`_other.go`).
  macOS-only commands (`osascript`, `sips`, `security`, `open`) need a Linux path or a clear failure. Apps started from Finder/Dock get a
  short `PATH`: find CLIs via `loginShellPath()` plus `/opt/homebrew/bin`, `/usr/local/bin`, `~/.local/bin` (`agents.go`). After
  OS-specific changes also run `GOOS=darwin go vet ./... && GOOS=linux go vet ./...`. Android needs cgo and the NDK (`purego`, mygo's
  mobile host), so `GOOS=android` can't be vetted without them; test mobile paths with `goos = "android"` in tests and build the APK with
  `./scripts/build.sh android` where the NDK is installed.

## Language
- Code, comments, commits, PRs, `README.md`, `CHANGELOG.md`, `AGENTS.md`, `factory/`: English.
- UI strings: written in **German** in the code and wrapped in `T("…")` (`i18n.go`); every one needs its English entry in `enMessages`
  (`i18n_en.go`), keyed by the German text, format verbs kept (`fmt.Sprintf(T("%d Widgets erstellt"), n)`).
- `HANDOFF.md` and answers to the maintainer: German, concise, unless he writes English.

## How we work
- **One agent leads:** the one the person talks to. It cuts the work into tasks, hands them on, follows each to the end and answers for it.
- **The roles are kept apart.** No agent holds two of them for the same change.
- **One GitHub issue, one fresh session, one branch and worktree;** the PR body says `Closes #<n>`. The parts of one feature join its branch.
- **Fix the cause.** A bug fix comes with a test that failed before it. The same kind of problem twice: change the design. Never skip,
  delete or loosen a test to make it pass. The one exception: a CI skip that names an open issue next to it,
  removed in the PR that closes that issue.
- **A second agent, in a fresh session that didn't write the change, reviews it before it merges,** a small fix included, against Security,
  UI-thread/reactive rendering and macOS/Linux rules above. It looks for what breaks, not for style. A change to Security gets two reviewers.
- **After you open a pull request,** read failed checks and comments, fix the cause, and go on until it is through.
- **Merge** only when the review has nothing open **and** all required checks (`linux`, `macos`) are green. Then the agent may merge or turn
  on `gh pr merge --auto --squash`, also into `main`. The maintainer decides the merge when the change touches something under "Ask first".
- **Releases are the maintainer's alone, on his Mac** (`scripts/release.sh`: signing key, tag, cask). Agents never bump the version for a
  release, tag, run `release.sh`, publish a release or touch `diver80/homebrew-tap`. They may add `CHANGELOG.md` lines under the next version.
- **What the person agreed stays agreed.** Don't ask twice, and don't narrow or delay it without saying so.
- The last message about every change ends with `Reviewed by: <which agent, and what it found>` or `Not reviewed`.
- When a person corrects you, a review finds a real problem, or a check fails for a reason you should have known, add the missing fact to
  the file it belongs in, in the same pull request.

## HANDOFF.md
Local, untracked, in German. Resuming? Read it first. Asked to hand off? Overwrite it (don't append): HEAD/branch/PR, goal and exact next
steps, decisions and rejected options, open risks and unrun checks, relevant paths. Workstream done: reset it to idle.

## The factory
`factory/` says how this team is set up. Read your role's page, and follow the page of the work that fits. Give what you hand on the result
wanted, what is left out and how to check it.
- `factory/roles/`: one page for each role, with what it does and never does
- `factory/workflows/`: one page for each kind of work, with its steps, who does each, and where a person comes in

It can be changed: another role, another order, another place where a person decides. To do that:
1. Read `npx --yes github:AgentlyLabs/openfactory#v1.17.0 guide factory`: it says what a page can hold.
2. Change the page, or add one.
3. Run `npx --yes github:AgentlyLabs/openfactory#v1.17.0 setup`, which adds the agent files a new role needs.
4. Run `npx --yes github:AgentlyLabs/openfactory#v1.17.0` and repair what it finds about `factory/`. Only when that is nothing is the change done.

## Ask first
Reading, tests, builds, edits in this project, branches, PRs and the merges above go without asking. Ask before you delete data, send a
message, spend money, change who has access, touch the real config/Keychain, or do anything that can't be undone. Never release.
