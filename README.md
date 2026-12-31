# dscan

[![CI](https://github.com/gor3a/dscan/actions/workflows/ci.yml/badge.svg)](https://github.com/gor3a/dscan/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Go Report Card](https://goreportcard.com/badge/github.com/gor3a/disk-scan)](https://goreportcard.com/report/github.com/gor3a/disk-scan)
[![Latest release](https://img.shields.io/github/v/release/gor3a/dscan)](https://github.com/gor3a/dscan/releases/latest)
[![Support on Ko-fi](https://img.shields.io/badge/Support-Ko--fi-FF5E5B?logo=ko-fi&logoColor=white)](https://ko-fi.com/gor3a)

Interactive disk scanner & cleaner for macOS and Linux — a friendly desktop app
and a terminal TUI, sharing one engine.

`dscan` scans known cache/build/package locations plus the largest items in your
home dir, groups them by category and safety tier, and lets you check off what to
clean. Regenerable caches are hard-deleted; real user data is moved to the OS
Trash; protected data (such as SSH keys and, on macOS, WhatsApp data) is never
selectable.

![The dscan desktop app](assets/dscan-desktop.png)

## Desktop app

On macOS with [Homebrew](https://brew.sh):

```
brew install --cask gor3a/tap/dscan
```

This installs the app and puts the `dscan` terminal command on your PATH.

Or download the latest `.dmg` (macOS), `.AppImage` or `.deb` (Linux) from the
**[Releases page](https://github.com/gor3a/dscan/releases/latest)**.

- **macOS**: signed with a Developer ID certificate and notarized by Apple —
  open the `.dmg`, drag dscan to Applications, and launch it normally (no
  right-click / `xattr` workaround needed). When a new version is out, dscan
  shows a banner that links to the download.
- **Linux** (unsigned): `chmod +x dscan-*.AppImage` and run it, or install the
  `.deb`.

It auto-scans on launch, pre-selects the regenerable `SAFE` caches, and reclaims
space in one click — `REVIEW` items are opt-in, `KEEP` items are locked.

Highlights:

- **Clean up** — caches & build output plus your largest files, grouped by safety
  tier; clean the pre-selected SAFE items in one click.
- **Projects** — find and clear heavy build artifacts (`node_modules`, `.next`,
  `target`, `__pycache__`, …) across a folder, grouped by project (or by kind),
  with search and bulk select.
- **Toolchains** — prune old versions of developer toolchains (nvm Node, Android
  NDK & system-images, JetBrains IDEs, iOS simulator runtimes). dscan keeps the
  newest and any in-use version of each and offers the rest as reclaimable —
  nothing is pre-selected.
- **Map** — a visual disk-usage treemap: drill into folders and Reveal, Exclude,
  or Move-to-Trash a tile.
- **Apps** (Apple Silicon) — audit installed apps by architecture, flag
  Intel-only apps that run under Rosetta, and uninstall an app together with its
  leftover support files in one step.
- **Schedule** — put the machine to sleep, shut it down, restart it or wake it
  on a timer: in 2 hours, at 23:00, or on a recurring day, with a grace period
  you can abort.
- **Exclude folders** — mark folders dscan should never scan or clean.
- **Scheduled scans** — in Settings: an optional background scan (daily or
  weekly) that notifies you, with an opt-in auto-clean of SAFE caches.
- **History** — cleans are logged (what, when, how much), with space freed per
  month and a list of what has grown back since you cleaned it. Scheduled scan
  notifications name items instead of giving a bare total.
- **Dark mode** — System / Light / Dark, following your OS by default.
- **Self-update** — Linux installs updates in the background; macOS notifies and
  links to the download.

## Screenshots

| Clean up | Projects |
| :---: | :---: |
| ![Clean up — caches & build output by safety tier](assets/dscan-cleanup.png) | ![Projects — heavy build artifacts grouped by project](assets/dscan-projects.png) |
| **Toolchains** | **Map** |
| ![Toolchains — old versions of developer toolchains](assets/dscan-toolchains.png) | ![Map — visual disk-usage treemap](assets/dscan-map.png) |
| **Apps** | **Schedule** |
| ![Apps — architecture audit on Apple Silicon](assets/dscan-apps.png) | ![Schedule — shutdown / sleep / restart / wake on a timer](assets/dscan-schedule.png) |

## Command line

The same engine runs in a terminal. Three scan commands share one set of rules:

```
dscan                          # caches, build output and your largest items
dscan projects [folder]        # build artifacts under a folder (default: the current one)
dscan toolchains               # installed toolchain versions: kept vs reclaimable
dscan history                  # space freed so far, what grew back, recent cleans
```

In a terminal each scan command opens a checklist with nothing pre-selected.
When input or output is piped or redirected, it prints a plain listing instead.

Keys (checklist): `↑/↓` move · `space` toggle · `enter` review · `enter`/`y`
confirm · `q` quit. On the confirm screen `n`, `q` or `esc` goes back. The list
scrolls to fit the window. A long name is shortened in the middle, and the one
under the cursor is also shown below the list, up to three lines, when there is
room. The confirm screen will not accept a clean if the window is too small to
show what will be deleted.

Flags for all three scans:

```
--json             print one JSON document and stop; never opens the checklist
--yes              clean the SAFE items without asking; no terminal needed
--dry-run          delete nothing, even with --yes; preview the clean instead
--exclude PATH     never list or clean this folder (repeatable)
--settings PATH    read the excluded folders from this settings.json (once)
--no-settings      ignore the desktop app's excluded folders
```

A flag that takes a value does not accept a following argument that starts with
`-`; write `--flag=value` for such a value.

Folders you excluded in the desktop app are honoured here too: dscan reads the
app's `settings.json` when it exists. Use `--settings <path>` to point at a
specific file (do this in cron jobs, which may not see the same environment),
or `--no-settings` to ignore it. Under `sudo`, the folders saved by the user who
ran it are honoured too, unless you pass either flag.

`--yes` refuses to clean if that file or its list of excluded folders cannot be
read. An `--exclude` path that does not exist is an error with `--yes` and a
warning otherwise. Excluded folders are recognised through symlinks and, on
case-insensitive disks, in any letter case.

They do not bind rows that run a tool command instead of deleting a path (such
as `brew cleanup -s` or removing an iOS simulator runtime); `--yes` never runs
those. Without `--yes`, settings that cannot be read only produce a warning, and
folders you excluded may then be listed and cleaned. `dscan history` shows what
past scans recorded, so its grown-back list can include a folder you excluded
afterwards.

### Projects

**`dscan projects FOLDER --yes` deletes build artifacts permanently; they do not
go to the Trash. Run it with `--dry-run --yes` first.** The checklist deletes
permanently too, and applies none of the `--yes` checks below.

```
dscan projects ~/work
dscan projects ~/work --kind node_modules --older-than 30d
dscan projects ~/work --dry-run --yes    # what --yes would delete and skip
```

It finds folders named `node_modules`, `.next`, `.nuxt`, `.svelte-kit`,
`.turbo`, `__pycache__` and `.gradle`; `target` beside a `Cargo.toml`; and
`dist`, `build` and `out` beside a `package.json`. `--kind` (repeatable) keeps
only the kinds you name.

`--older-than` takes `30d`, `2w` or `36h` (`m` means minutes, and anything under
`1h` is refused). Age is taken from the newest modification time among the items
directly inside the folder that holds the artifact, not counting build output.

With `--yes`, the artifact's whole project is also searched, at any depth: one
file changed within that time, or a check that cannot be completed, keeps the
project's artifacts. The project is the nearest folder with `.git`, else the
nearest one with a manifest such as `package.json`, else the folder holding the
artifact; the search goes no higher than the folder you name, so naming a
subfolder of a repository does not look at edits elsewhere in that repository.

Packages that each have a manifest, with no `.git` among them or above them up to
that folder, are separate projects: an edit in one does not keep its sibling.
`.DS_Store`, `Thumbs.db` and `desktop.ini` do not count in this search, and it
does not look inside `.git`, so commits alone may not count. Deleting or renaming
a file does not count as a change in this search.

`--dry-run --yes` lists each artifact it would delete. `--yes` refuses to run
when:

- no folder is named;
- the folder is your home folder or another user's, or contains one;
- the folder is named like an artifact, or is inside `node_modules` or `.gradle`.

It skips artifacts that:

- are under a dot folder or `Library` directly in a home folder (`Library`
  includes iCloud Drive's `~/Library/Mobile Documents`), or inside an app bundle
  (`.app`);
- are inside a dependency or vendored tree below the folder you name (`vendor`,
  `site-packages`, `bower_components`, `Pods`, `Carthage`) or a packaged app's
  `resources/app`;
- have a control character (tab, newline and similar) in their path;
- have no project file beside them (`package.json` for the JavaScript kinds,
  a Gradle build or settings file for `.gradle`; `__pycache__` needs none);
- contain files tracked by git, are a git repository, hold one directly inside
  them or inside a package scope (`@org/name`), or are in a repository where git
  cannot check them (or cannot be searched for one);
- are in use: a running process of yours has its working directory or an open
  file inside the artifact. A server started from the project root may not count.

Skipped artifacts stay on disk; you can list them with `dscan projects <folder>`
and clean them from its checklist. The summary line counts the ones held back as
skipped.

The checklist applies none of these checks, only your excluded folders: what you
select there, including folders with git-tracked files or a repository inside, is
deleted permanently. Its confirm screen warns about uncommitted git changes or a
git status that could not be checked, programs using the files, a process check
that could not run or finish, and excluded folders that are unknown. Without a
usable `git`, it says for each project in a repository that its git status could
not be checked.

The process check uses `lsof`. If it is missing, fails or times out, `--yes`
still cleans and says so. On a system without `lsof` installed (some minimal
Linux systems), artifacts that are in use are therefore **not** protected.
Uncommitted changes elsewhere in the project only produce a warning, printed
after the clean.

`--yes` does **not** protect:

- files you made or edited by hand inside any artifact and never added to git;
- output tracked by Mercurial or Subversion;
- a git repository deeper inside an artifact than described above;
- an artifact used by a process whose working directory is the project root,
  with nothing open inside the artifact;
- an artifact used by another user's process; under `sudo` that includes your
  own processes.

### Toolchains

```
dscan toolchains
dscan toolchains --toolchain nvm    # names containing "nvm", any case (repeatable)
```

The newest version of each toolchain and any version in use are kept. Older ones
are `REVIEW`: you choose them in the checklist. Versions on disk go to the Trash;
iOS simulator runtimes are removed with `simctl`, which cannot be undone; this
also runs `simctl delete unavailable`, which deletes every unavailable simulator
device and its data.
`dscan toolchains --yes` therefore cleans nothing. When it finds versions, it
says:

```
Freed 0B across 0 items (0 skipped).
Toolchain versions are REVIEW items and --yes only cleans SAFE items, so nothing was cleaned.
Run `dscan toolchains` in a terminal to choose the versions to remove.
```

### Scripts and CI

```
dscan --system                  # also scan system dirs (slow, may need permissions)
dscan --yes --dry-run           # preview the non-interactive clean
dscan --yes --json              # clean, and report what was cleaned and skipped
dscan history --json            # the history summary as JSON
dscan history --clear           # forget the history (touches no other files)
dscan --version
```

`--yes` cleans only regenerable `SAFE` items. It never touches `REVIEW` or `KEEP`
data or runs tool commands, on any command.

Every `--json` document carries `"schema": 1`. For the scans, `items` have the
same shape the desktop app uses, and `--yes` adds a `clean` object. Each entry in
`clean.skipped` has one of these reasons:

| reason | meaning |
| --- | --- |
| `review` | needs your decision |
| `keep` | protected |
| `command` | would run a tool command |
| `in-use` | a running process is using the artifact |
| `tracked` | git tracks files in it, it is or holds a repository, or that could not be checked |
| `not-a-project` | under a dot folder or `Library` directly in a home folder, inside an app bundle, a dependency or a packaged app, a control character in its path, or no project file beside it |
| `recent` | the project changed within `--older-than`, or that could not be checked |

A run that is refused (status 2, or status 1 before the scan) prints no JSON
document: stdout is empty and the reason is on stderr.

Without `--yes`, a top-level `warnings` list of texts is present when excluded
folders may not be honoured: the settings could not be read, or an `--exclude`
path does not exist. Check it before you act on `items`.

On `projects`, `--yes` also adds `clean.warnings` when at least one artifact
passed the other checks: `git` (`project`, `state`: `dirty`, `clean` or
`unknown`), `procs` (`pid`, `name`, `fd`: `cwd` or `open`, `itemId`) and
`procsStatus` (`ok`, `unavailable` or `timedOut`).

A delete can leave something behind (no permission, in use or recreated). This
applies to `dscan --yes`, the other scan commands and the checklist:

- Leftovers of 0 bytes count as cleaned, such as an emptied folder that cannot
  itself be removed (`~/Library/Logs` on macOS) or an empty subfolder.
- A partly removed item is an error, `<path>: partly removed, <size> left`. What
  did go is counted as freed.
- An item nothing could be removed from is an error, `<path>: still there after
  the delete (permission denied, in use or recreated)`. So is one whose leftovers
  cannot be read; nothing of it is counted as freed.
- On projects, if after the scan an artifact is no longer a folder, or its path
  now leads elsewhere through a symlink, it is left alone and is an error,
  `<path>: changed since the scan`. Scan again to clean it. A different real
  folder put at the same path is not detected and is deleted.

Any of these errors ends the run with status 1.

Exit codes:

- `0`: success, including nothing to clean.
- `1`: a clean action failed, including a delete that left something behind; the
  checklist could not start; the history could not be cleared; a folder could not
  be read or resolved; or `--yes` was refused because the excluded folders or your
  home folder are unknown, or an `--exclude` path does not exist.
- `2`: bad flags or arguments, such as `--settings` with `--no-settings`, or a
  folder that `--yes` refuses. Nothing was scanned or cleaned.

## Install the CLI

The Homebrew cask above already includes the `dscan` command. Otherwise:

With a Go toolchain installed:

```
go install github.com/gor3a/disk-scan@latest   # installs the `disk-scan` binary into $GOBIN
```

Or build from a checkout as `dscan`:

```
go build -o ~/.local/bin/dscan .   # ensure ~/.local/bin is on your PATH
```

## Safety

- SAFE (caches, build output) → hard-deleted (regenerates on next use).
- REVIEW (user data) → moved to the OS Trash, recoverable (rows removed by a
  tool command are the exception, see below):
  - macOS: via Finder, so items get "Put Back" support.
  - Linux: via `gio trash`, or the XDG trash spec (`~/.local/share/Trash`
    with `.trashinfo` records) when `gio` is unavailable.
  - Trashing never overwrites an existing trashed item and works across
    filesystems (copy + remove fallback).
- KEEP (SSH keys, keyrings, Postman and WhatsApp data, kept toolchain versions,
  Xcode DerivedData while Xcode runs, large folders holding one you excluded) →
  shown but never selectable. Scans do not list caches, build artifacts and
  toolchain versions that hold an excluded folder.
- Rows removed by a tool command do not go to the Trash and are permanent:
  iOS simulator runtimes (REVIEW, via `simctl`) and cleanups such as
  `brew cleanup -s` (SAFE).
- In the app and the checklist, a confirm screen summarizes what will be cleaned
  before anything is touched (`--yes` has none). For projects it also warns about
  uncommitted git changes and running programs that are using the files. Without
  a usable `git`, the checklist says the git status could not be checked; the app
  shows no git warning.
  `--dry-run` performs no deletion at all.
- dscan keeps a local log of its cleans and scans (names, paths, sizes and
  results, never file contents) in its config directory:
  `~/Library/Application Support/dscan` on macOS, `~/.config/dscan` (or
  `$XDG_CONFIG_HOME/dscan`) on Linux. Clean totals are kept until you clear the
  log. The newest 100 cleans keep their item lists (the 500 largest items each).
  Scan snapshots are kept for two years, one per day for Clean up and one for
  Projects; only the latest scan of each keeps its item list. The log never
  leaves your machine. Clear it from the History view or with
  `dscan history --clear`. To record nothing, set `DSCAN_NO_HISTORY=1` in the
  environment dscan runs in. This does not delete an existing log, so clear it
  first. There is no in-app setting; scheduled scans and an app opened from the
  desktop do not normally see variables set in your shell.

## Contributing

Contributions are welcome — especially new catalog entries for caches we don't
yet recognize. See **[CONTRIBUTING.md](CONTRIBUTING.md)** for the dev setup, the
TDD workflow, the safety rules around deletion, and how to add a catalog entry.

Please also read our **[Code of Conduct](CODE_OF_CONDUCT.md)**. To report a
security issue, see **[SECURITY.md](SECURITY.md)** (do not open a public issue).

## Support

dscan is free and open source. If it reclaimed some space for you and you'd like
to say thanks, you can **[buy me a coffee on Ko-fi](https://ko-fi.com/gor3a)** ☕.
It's always appreciated and never required.

## License

[MIT](LICENSE) © gor3a
