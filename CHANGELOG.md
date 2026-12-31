# Changelog

All notable changes to this project are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project
adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Homebrew cask.** `brew install --cask gor3a/tap/dscan` installs the app and
  the `dscan` command on macOS.

## [0.11.0] - 2026-12-28

### Added

- **History and regrowth.** dscan now remembers what it cleaned. A History view
  (footer link or the ⋯ menu) shows space freed per month, the most recent
  cleans with their largest items, free space over time, and what has **grown
  back** since you cleaned it; Clean up shows a one-line notice once 100 MiB or
  more of the caches you deleted is back. Cleans from the app, the terminal
  (`dscan`, `dscan --yes`) and the scheduled scan are all recorded, and
  `dscan history` prints the total, what grew back and recent cleans. The log is
  local only (`cleans.jsonl` / `scans.jsonl` in dscan's config directory); clear
  it from the view or with `dscan history --clear`, or set `DSCAN_NO_HISTORY=1`
  in dscan's environment to record nothing (an existing log is kept).
- **`dscan projects` and `dscan toolchains` in the terminal.** Each opens a
  checklist in a terminal (nothing pre-selected, kept toolchain versions locked)
  and prints a plain listing when piped. `dscan projects` takes a folder
  (default: the current directory), `--kind` and `--older-than`; `dscan
  toolchains` takes `--toolchain`. The projects confirm screen warns about
  uncommitted git changes and running programs that are using the files.
  `dscan projects FOLDER --yes` deletes build artifacts permanently; preview it
  with `--dry-run --yes`.
- **`--json`.** `dscan`, `dscan projects` and `dscan toolchains` print one JSON
  document with the scanned items, their tiers and sizes; with `--yes` it also
  reports what was cleaned and what was skipped and why. A `warnings` list says
  when excluded folders may not be honoured (unreadable settings, or an
  `--exclude` path that does not exist). `dscan history --json`
  does the same for the history.
- **`--exclude` on the command line** (repeatable), on top of the folders
  excluded in the desktop app. Both apply to every scan command. Under `sudo`,
  the folders saved by the user who ran it are honoured too.

### Changed

- Scheduled-scan notifications are specific: they name the biggest items
  ("4.8GB can be freed. Biggest: Gradle caches 2.0GB, npm cache 1.4GB.") or,
  when 100 MiB or more has grown back since you last cleaned, what grew back.
  After an auto-clean they name what was freed. They also tell you when an
  auto-clean was skipped because your settings could not be read.
- The reclaimed total in About now comes from the engine's history and includes
  terminal and scheduled cleans. The previous total is carried over on first
  launch.
- `--yes` means the same on the new commands: SAFE items only. `dscan toolchains
  --yes` therefore cleans nothing. `dscan projects --yes` needs a named folder,
  refuses a folder that is or contains a home folder, or is build output or a
  dependency cache, and skips artifacts that are in use, hold git-tracked files
  or a repository, sit under a dot folder or `Library` directly in a home folder,
  in an app bundle or a dependency tree, have a control character in their path
  or no project file, or (with `--older-than`) belong to a recently changed
  project. These can still be cleaned from the checklist, which applies only your
  excluded folders and deletes permanently. If `lsof` is missing, fails or times
  out, artifacts in use may not be detected and are cleaned.
- `dscan` now exits with status 1 when a clean action fails, including when a
  delete leaves something behind: a partly removed item is reported as `partly
  removed, <size> left` (what did go counts as freed), and one nothing could be
  removed from as `still there after the delete (permission denied, in use or
  recreated)`, as is one whose leftovers cannot be read. Leftovers of 0 bytes,
  such as an emptied `~/Library/Logs` on macOS that cannot itself be removed,
  count as cleaned.
- `dscan` now refuses an argument it does not understand, such as a folder after
  `--yes`, with status 2. Before, it was ignored.
- Without a terminal, `dscan` prints a listing instead of trying to open the
  checklist.
- The terminal checklist scrolls when the list is taller than the window,
  shortens long names in the middle, and does not accept a clean when the window
  is too small to show what will be deleted.
- A flag that takes a value, such as `--settings`, no longer accepts a following
  argument that starts with `-`; write `--settings=-name`.
- The scan commands accept `--settings` only once, and not together with
  `--no-settings`. The scheduled job (`dscan notify`) given both does not scan or
  clean; it reports the auto-clean as skipped and still exits with status 0.
- Everything after `--` is read as an argument, never as a flag.
- With `--yes`, an `--exclude` path that does not exist stops the run before
  anything is scanned; without `--yes` it is a warning.
- Documented: removing an iOS simulator runtime is followed by `simctl delete
  unavailable`, which deletes every unavailable simulator device and its data.
  This was already the case in 0.10.0.

### Fixed

- A clean could be logged under the wrong tab if you switched tabs before it
  finished.

## [0.10.0] - 2026-12-28

### Added

- **Toolchains tab.** Version-aware pruning of developer toolchains — nvm Node
  versions, Android NDK, Android system-images, JetBrains IDEs, and iOS simulator
  runtimes. dscan detects every installed version, keeps the newest plus any
  in-use one (the nvm `default` alias, simulator runtimes that still have
  devices, the newest per JetBrains product, AVD-referenced system images), and
  offers the rest as reclaimable — filesystem toolchains move to the Trash, iOS
  runtimes are removed via `simctl runtime delete`. Nothing is pre-selected; you
  opt in per version.
- **Projects tab grouping and selection.** Artifacts are grouped by project into
  expandable cards, with search, Select all / none / stale (visible cards only),
  and a By project / By kind toggle. The view and sort order are persisted.
- **Projects delete confirmation.** The Projects tab now asks before deleting,
  listing the artifacts and their sizes (including selected items a search
  filter is hiding). It also flags projects with uncommitted git changes and
  lists the running processes that are using the files; these are warnings only
  and nothing is stopped. Esc closes dialogs.
- **Curated cache catalog.** Clean up now lists specific developer caches as
  SAFE (Homebrew, Yarn, CocoaPods, Swift PM, pip, uv, Playwright browsers, the
  Go build cache, node-gyp headers, the Cargo git cache, watchOS and tvOS
  DeviceSupport) and specific application caches as REVIEW, which go to the
  Trash (Spotify, Slack, Teams, Zoom, Discord, Figma, Obsidian, Notion, Claude,
  ChatGPT, Chrome). Xcode Archives are listed as REVIEW.

### Changed

- Cleaning on the Projects tab no longer stops processes that are using the
  files; the confirmation lists them instead. Projects commands only act on
  projects-tab items.
- Clean up no longer offers all of `~/Library/Caches` (macOS) or `~/.cache`
  (Linux) as one SAFE item. Only the catalogued caches are offered, so the
  pre-selected total can be smaller than in 0.9.0.
- Xcode DerivedData is locked while Xcode is running, checked again at the
  moment of cleaning.
- Electron 43 (was 31).

### Fixed

- Excluded folders could still be cleaned when reached by another name: through
  a symlink (for example an excluded drive that `~/.cargo` points to) or, on
  macOS, with different letter case. dscan now recognises the folder itself, in
  the terminal, in scheduled auto-clean and in the app. The app checks your
  current excluded folders again before it cleans, trashes or uninstalls, no
  longer offers excluded toolchains or leftovers, and keeps rows it did not
  delete on screen with the reason. Tool actions such as `brew cleanup -s` are
  not bound by excluded folders.
- Disk map: excluding a folder rescanned with the old list, so the folder stayed
  visible until the next rescan.
- A damaged or unreadable settings file could lose your excluded folders: the
  app silently used the defaults, so "Free up" could delete items inside an
  excluded folder, and the next save overwrote the file. The app now leaves the
  file untouched, scans and cleans nothing, and names the file to fix or remove.
  `--yes` and scheduled auto-clean now also refuse a settings file that is
  `null` or has `null` excludes.
  An excluded folder stored with a trailing slash is now honoured, and the app
  refuses `/` or a relative path as an excluded folder.
- Projects tab: excluded projects could still be cleaned if they had been
  selected before the exclude.
- Projects tab: rows showed the artifact name (e.g. `.next`) instead of the
  project name.
- Documentation: on macOS dscan shows a banner with a download link when an
  update is available; it does not install updates by itself. The README and
  the 0.9.0 notes said it did.
- Excluding a folder that sits inside a cleanable item (for example a subfolder
  of a cache) now protects it: the item can no longer be cleaned. Before, the
  item stayed listed and cleaning it removed the excluded folder too. A large
  folder that contains an excluded folder stays listed, marked as protected.
- Scheduled scans now skip your excluded folders. Before, the background scan
  ignored them, and the opt-in auto-clean could delete caches inside an
  excluded folder.
- The sidecar's clean command only acts on items scanned for the tab that
  asked, on every tab (it was already the case for Projects).
- Linux AppImage: scheduled scans now run. The background job pointed at a
  path inside the AppImage's temporary mount, which is gone once the app
  quits; the app now keeps a copy of the scanner under its settings folder
  for the job to use.
- The command line and the interactive checklist now honour the folders you
  excluded in the desktop app (new `--settings <path>` and `--no-settings`).
  `--yes` and the scheduled auto-clean refuse to clean whenever the excluded
  folders cannot be established: a missing or malformed settings file, a
  mistyped flag, or an exclude that is not an absolute path.
- The first scan after launch now honours your excluded folders; it used to
  start before settings were loaded. Removing an exclude rescans without
  re-ticking rows you had unticked, and a settings load failure is shown.
- Scheduled scans install correctly when the path to dscan contains spaces or
  special characters.

## [0.9.0] - 2026-06-15

### Changed

- **macOS builds are now signed with a Developer ID certificate and notarized by
  Apple.** Downloaded `.dmg`s open without the "unidentified developer" /
  Gatekeeper prompt, and **automatic updates are now enabled on macOS** (the
  signed `.zip` + `latest-mac.yml` that `electron-updater` requires). The Go
  sidecar is signed with the hardened runtime alongside the app. macOS release
  artifacts are now built and notarized locally (CI builds Linux only); see the
  release runbook.

## [0.8.0] - 2026-06-12

### Added

- **Schedule tab.** Schedule **shutdown / sleep / restart / wake** on a timer —
  relative (`in 2h`), absolute (`at 23:00`), or recurring (daily / weekday /
  specific days), with an optional **force** (override blocked shutdowns), a
  **wake** companion, and a notified grace period you can abort. Jobs survive
  logout and reboot (launchd on macOS, systemd on Linux) and show a live
  countdown; cancel or abort any of them. Privileged actions use a native
  per-action authorization prompt (Touch ID / password on macOS, polkit on
  Linux). It's a thin front-end over the bundled `powersched` CLI.

## [0.7.0] - 2026-06-11

### Fixed

- **Tabs now scan independently.** On launch the app stays on **Clean up** and
  scans it immediately instead of jumping to the **Apps** tab with an empty
  Clean up list. Starting or rescanning one tab no longer cancels another, and
  switching tabs preserves each tab's results and in-progress scan. (The backend
  runs a scan per tab and tags every event with its tab; the UI routes by that
  tag instead of a single global "current scan".)
- **Apps tab crash** — opening **Apps** while Clean up had results turned the tab
  into a blank screen (`apps is not iterable`); the selection logic no longer
  runs on tabs that have no selectable list.

### Changed

- **macOS permissions** — the packaged app and its bundled engine are now ad-hoc
  signed and de-quarantined at build time, and the app declares Desktop /
  Downloads / Documents usage strings, so a locally-installed build stops
  re-asking for permission on every launch. (Full Developer ID signing +
  notarization, which also covers downloaded builds, remains a follow-up.)

### Added

- Per-tab screenshots in the README (Clean up, Projects, Map, Apps).

## [0.6.1] - 2026-06-11

### Added

- Release scripts (`scripts/release.sh`, `scripts/publish.sh`) that automate the
  version bump, CHANGELOG promotion, tagging, and release publishing.
- Repository governance — `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`,
  and GitHub pull-request / issue templates.
- A `shellcheck` lint workflow and `scripts/lint.sh`.

## [0.6.0] - 2026-06-10

### Added

- **App architecture audit (macOS)** — a new **Apps** tab on Apple Silicon Macs
  that lists installed apps with an **Intel / Universal / Apple Silicon** badge,
  flags Intel-only apps that run under Rosetta, and offers Reveal, **Find Apple
  Silicon version** (Mac App Store, falling back to a web search), and
  **Uninstall** (the app bundle plus its matching support files, all moved to the
  Trash so they're recoverable). Hidden on Intel Macs and Linux.
- **Per-tab Reload / Stop** — every tab now has a single toggle that rescans when
  idle and stops an in-progress scan.
- **Keyboard shortcuts** — ⌘/Ctrl+R rescans the current tab, ⌘/Ctrl+1–4 switch
  tabs, Esc stops a scan, and ⌘/Ctrl+, opens Settings.

### Changed

- Disabled the browser's built-in shortcuts (reload / zoom / view-source); a
  custom application menu keeps copy/paste and adds a Dev menu with DevTools in
  development builds only.
- Removed the Ko-fi button from the footer.

## [0.5.1] - 2026-06-07

### Changed

- **Custom title bar** — replaced the native window chrome with an in-app title
  bar carrying its own minimize / maximize / close controls (drag to move,
  double-click to maximize), consistent across macOS and Linux in light and dark.

## [0.5.0] - 2026-06-07

### Added

- **Disk map** — a visual **Map** tab: pick a folder and see its contents as a
  drill-down treemap sized by bytes, with Reveal / Exclude / Move-to-Trash on a
  tile.
- **Exclude folders** — mark folders dscan should never scan or clean, from a
  result row or a managed list in Settings.
- **Scheduled scans** — an optional background scan (Off / Daily / Weekly) that
  notifies you when there's space to reclaim, with an opt-in auto-clean of SAFE
  caches. Uses a LaunchAgent (macOS) / systemd user timer (Linux).
- **Self-update** — the app checks GitHub for new releases: Linux downloads and
  installs in the background; macOS notifies and links to the download (full
  auto-install arrives with code signing).

### Changed

- Replaced all emoji icons with the **lucide** icon set for a cleaner, consistent
  look in both light and dark themes.

## [0.4.0] - 2026-06-07

### Added

- **Dark mode** — a **System / Light / Dark** theme (default follows the OS),
  chosen in Settings. Neutral-slate dark palette that recolors the whole app and
  tracks OS changes live.

## [0.3.1] - 2026-06-07

### Added

- **Intel macOS build** — releases now include both Apple Silicon
  (`-arm64.dmg`) and Intel (`-x64.dmg`) builds; each bundles a universal Go
  sidecar.
- **Sort** — cleanup lists show biggest-first; the Projects tab has a
  Size / Oldest / Name sort control.

### Fixed

- The Projects tab's disk gauge now reflects real usage (the projects scan emits
  a disk-usage event).

## [0.3.0] - 2026-06-06

### Added

- **Top menu** — a logo header with a `⋯` dropdown: Contact us, Support (Ko-fi),
  Settings, About, and **Uninstall**. Uninstall self-removes the app and its data
  to the Trash (OS-aware; dev/package-managed installs show a notice instead).
- **More project types** — the Projects tab now finds `.next`, `.nuxt`,
  `.svelte-kit`, `.turbo`, `__pycache__`, `.gradle`, and (gated by a sibling
  manifest) `target`/`dist`/`build`/`out`, grouped by kind.
- **Settings** — adjustable staleness threshold and a remembered project folder,
  persisted across launches.
- **Reclaim history & stats** — every clean is logged; About shows your all-time
  reclaimed total.
- **Reveal in Finder** — a per-row action to inspect an item before cleaning.
- **Safer project cleaning** — processes holding a project folder are signalled to
  stop (`lsof`-based, best-effort) before its artifacts are removed.

### Fixed

- Auto-selection now re-derives as items stream in and when the staleness
  threshold changes, until you manually toggle.

## [0.2.1] - 2026-06-06

### Added

- **Projects (node_modules) cleaner** — a new Projects tab finds `node_modules`
  directories under a chosen folder (default `~`, via a native folder picker),
  shows each project's size and last-used date, auto-selects stale ones
  (untouched > 30 days), and reclaims their space. Nested `node_modules` are
  skipped; the walk is single-filesystem and permission-tolerant.
- **Progressive scanning** — both tabs now render results as they stream, with a
  live phase/count/size line, the current path being walked, and a **Stop**
  button. Cleaning works **mid-scan**: cleaned rows disappear with a "Reclaimed"
  summary while the scan keeps running.

## [0.2.0] - 2026-06-06

### Added

- **Desktop GUI** (`desktop/`) — an Electron + React app aimed at non-technical
  users. Auto-scans on launch with a branded splash screen, shows the items
  grouped by safety tier with `SAFE` caches pre-selected, a one-click "Free up
  X" button, per-tier select-all (checked / indeterminate / locked), a confirm
  step, and a "You reclaimed X" summary.
- Headless `dscan serve` mode: the engine speaks newline-delimited JSON over
  stdio (scan streams `disk`/`item`/`progress`/`scanDone`; `clean` reports
  freed/trashed/errors), used by the GUI sidecar. CLI/TUI unchanged.
- App icon and branding (gauge + check mark); macOS `.dmg` and Linux
  `AppImage`/`.deb` packaging via electron-builder, built and published from CI.

### Changed

- `internal/engine` extracted from `main.go` (shared scan orchestration with a
  streaming callback, cancellation, and disk-usage reporting).

### Fixed

- Cleaning now tolerates macOS TCC/SIP-protected paths (e.g.
  `~/Library/Caches/com.apple.HomeKit`): protected entries are skipped instead of
  aborting the whole clean with a permission error.

## [0.1.0] - 2026-06-02

Initial release.

### Added

- Interactive TUI (Bubble Tea) that scans the disk, groups items by category and
  safety tier (`SAFE` / `REVIEW` / `KEEP`), and lets you check off what to clean,
  with a running freed-space total and a confirm screen before any deletion.
- OS-aware catalog of common cache/build/package locations plus a heuristic pass
  that surfaces the largest otherwise-unknown items in `$HOME`.
- Cleaner with three methods: hard-delete (`SAFE` caches/build), OS Trash
  (`REVIEW` user data — Finder "Put Back" on macOS, `gio trash`/freedesktop
  `.trashinfo` on Linux), and tool-commands (e.g. `brew cleanup`,
  `simctl delete unavailable`). `KEEP` items are never selectable.
- Safety hardening: empty-path guard, collision-safe and cross-filesystem-safe
  trashing, prefix-based scan de-duplication, and a side-effect-free `--dry-run`.
- `--yes` non-interactive mode that cleans only regenerable `SAFE` items (no TTY
  required) for scripts/CI; `--system` to include system dirs; `--version`.
- Cross-platform: macOS and Linux. Builds and tests run on both in CI.

[Unreleased]: https://github.com/gor3a/dscan/compare/v0.11.0...HEAD
[0.11.0]: https://github.com/gor3a/dscan/releases/tag/v0.11.0
[0.10.0]: https://github.com/gor3a/dscan/releases/tag/v0.10.0
[0.9.0]: https://github.com/gor3a/dscan/releases/tag/v0.9.0
[0.8.0]: https://github.com/gor3a/dscan/releases/tag/v0.8.0
[0.7.0]: https://github.com/gor3a/dscan/releases/tag/v0.7.0
[0.6.1]: https://github.com/gor3a/dscan/releases/tag/v0.6.1
[0.6.0]: https://github.com/gor3a/dscan/releases/tag/v0.6.0
[0.5.1]: https://github.com/gor3a/dscan/releases/tag/v0.5.1
[0.5.0]: https://github.com/gor3a/dscan/releases/tag/v0.5.0
[0.4.0]: https://github.com/gor3a/dscan/releases/tag/v0.4.0
[0.3.1]: https://github.com/gor3a/dscan/releases/tag/v0.3.1
[0.3.0]: https://github.com/gor3a/dscan/releases/tag/v0.3.0
[0.2.1]: https://github.com/gor3a/dscan/releases/tag/v0.2.1
[0.2.0]: https://github.com/gor3a/dscan/releases/tag/v0.2.0
[0.1.0]: https://github.com/gor3a/dscan/releases/tag/v0.1.0
