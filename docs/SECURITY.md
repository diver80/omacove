# Widgets, approvals and the vault

OmaCove runs code that others write: its own AI, coding agents in the widget folder,
editors, shared `.omacove` files. Text the AI reads (a web page, a mail, a ticket) can carry
a prompt injection, so **AI output counts as untrusted code**, just like a file from outside.

## Rules

1. **Nothing runs before an explicit approval of exactly that code.** A widget's approval is
   the SHA-256 of its whole `.jsx` file (`commandFingerprint`/`sourceFingerprint`). That file
   is everything that executes: the `command` string or function, every `run()` call, `init`,
   `updateState`, `render` and any `fetch()` in the engine or the web view. Until it is
   allowed OmaCove does not load its logic, does not run its command, and serves its pages no
   bundle (they show "waiting for your approval"). This holds for widgets the built-in AI
   creates or refines, files an agent writes, imports, and restoring an earlier AI step. The
   review box shows the full code, the vault variables it will get and the web addresses it
   names; its "Allow" button allows the fingerprint it showed: if the file changed meanwhile,
   nothing is allowed. Only OmaCove's own templates are allowed as delivered.
2. **All code is in the one file.** Widgets import only OmaCove's runtime modules and data
   files (`.json`, `.css`, `.txt`, `.svg`) inside the widget folder; no other scripts, no
   `node_modules`, nothing outside the folder or hidden. Symlinks are resolved first: the real
   file must be inside the folder, and OmaCove's vault, approvals and config (by name, or any
   file directly in the config folder) are refused. So the file's fingerprint covers
   everything that runs, and no widget can bundle the vault's file into its page.
3. **A widget gets only the vault variables it declares.** `export const meta = { vault:
   ["JIRA_X_API_TOKEN"] }`. The list is part of the approved code and shown before approval.
   It is read from the file's text, never by running it, so it must be a literal list of
   strings; a computed value (a variable, a condition, a call, `${…}`) grants nothing, and the
   review box says so. "Allow" stores exactly the list the box showed, bound to the shown
   fingerprint.
   Widgets without `meta.vault` get the names their code uses (`$NAME`, `${NAME}`,
   `process.env.NAME`, `os.Getenv("NAME")`, `os.environ[...]`, `ENV[...]`, `ENVIRON[...]`,
   `printenv NAME`), worked out when they are allowed and kept with the approval in
   `approved-vault.json` next to the config. **Migration:** on the first start with this
   version every widget that is already allowed keeps the names its code uses plus the ones
   read by the local scripts it calls inside the widget folder (`bash ./jira.sh`,
   `python3 tools/sync.py`, `node x.js`, `./run.sh`) – no longer the whole vault. When such a
   migrated widget fails, its error says what it gets now, names the scripts OmaCove could
   not read (outside the folder, missing) and how to fix it: list the variable in
   `meta.vault` and allow the widget again.
4. **"Run changed widgets without asking"** (trust the folder, as Übersicht does) runs
   unapproved code, but **without any vault value**: secrets need an approval.
5. **Built-in modules cannot be claimed.** Only OmaCove's known kinds are built in, never a
   widget file, and a module carries no script: `Normalize` clears unknown `builtin_kind`
   values and strips commands from modules, so AI output, state files in the folder and
   imports cannot skip the approval that way.
6. **`omacove check`** uses real vault values only for a file in the widget folder whose code
   is allowed in OmaCove, and only its granted variables. Any other file runs with
   placeholders (`SHOP_TOKEN=$SHOP_TOKEN`) and says so. The AI's own check of a widget it
   wrote is dry: compile, load and render in OmaCove's JS engine without command, `run()`,
   `fetch()` or vault; its command first runs after the approval.
7. **Pages run commands only as their own widget.** `OmaCove.Run(id, …)` from a web view is
   refused unless that page was served widget `id` and given its code; a call without a
   known page is refused. The desktop layer runs all widgets of a display in one page (one
   JS context), where OmaCove cannot tell which widget called: a `run()` there gets only the
   vault variables that every widget with code in that page was granted, so no widget
   borrows another's grant.
8. **Every bridge call acts only for the calling page's own widget** (#17). A page reaches
   Go only through `WidgetBridge`; every method that reads, runs, opens or changes something
   first goes through one check (`bridgeAllows`) that resolves the calling page to what
   OmaCove created it for – never to an id the page passes. `Hello`, `Dispatch`, `Refresh`
   (and `Run`) need a page created for that widget whose code it was given, and the widget's
   code allowed as it is now. `Move`, `ToggleDesktop`, `OnDesktop` and `SidebarStudio` (from a
   widget page) only change or read the page's own widget and run nothing, so they also work
   for a held widget (to take it off the desktop). `Open` (no id) needs a widget page whose
   code is all allowed, and opens only `http(s)://` and `mailto:`. Global calls belong to
   OmaCove's own host pages, bound by their own token kind: `SidebarHello`, `SidebarOpen`,
   `SidebarPeek` and `SidebarStudio` at any widget only from the sidebar page (no widget code
   runs there); `SetDesktopMode` and `Regions` only from a desktop layer. A widget page's
   token cannot load the sidebar or a desktop layer, nor the other way round. `Log` only
   writes a shortened line to the log.

## Network (fetch) – decision

Approved widget code may use the network (`fetch` in the engine and in the web view, `curl`
in commands): that is what most widgets are for, and Übersicht widgets expect it. A
Content-Security-Policy would break images, fonts and APIs of ordinary widgets without
stopping a determined exfiltration (images, links, `run("curl …")`). Instead the approval
covers the network: unapproved code has none (no bundle in the page, no engine, `fetch()`
refused in the AI check and while reading a widget's meta), and the review box lists the
addresses the code names.

## Residual risks

- Approved code can send what it can read (its granted vault values, its command's output)
  anywhere; the approval is the user's judgement of that code. URLs built at runtime are not
  listed in the review box.
- Widgets that share a desktop page share a JS context: approved widget A can read widget B's
  state there and call `run()` (or `Refresh`, `Move`, `ToggleDesktop`, `SetDesktopMode`) as
  B – with only the vault variables both are granted. A widget whose page-side `run()` needs
  its own vault variables should not share the desktop with widgets that lack them (its
  command and engine-side `run()` are unaffected).
- The "trust the folder" setting runs unapproved code (without vault values) – including its
  network access.
- Data files a widget imports may change without a new approval (they hold no code).
- The import check resolves links and checks the real path, but esbuild opens that path
  again afterwards: a process that can write into the widget folder and swaps a directory
  in that path for a link between check and read (TOCTOU) can still get a file from outside
  into the bundle. Such a process can already change the widget folder; the `files/`
  route does not have this gap (it opens through an `os.Root` of the folder).

## Which page is which widget

OmaCove binds every widget page to its widget(s) when it creates the page: the page's URL
carries a one-time random token, and the first page that loads it owns it. Only that page
gets the widget's document, code, state and bridge calls (`run()` and the others, rule 8) –
a widget's code cannot load another widget's page or code into its own page to act as that
widget, and a call from an unknown page is refused. Tokens are released when their page
closes (swept with the next page OmaCove creates); of tokens no page has loaded yet at most
256 are kept, the oldest go first.
