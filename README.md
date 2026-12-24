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
Trash; protected data (browser profiles, messaging apps, SSH keys) is never
selectable.

![The dscan desktop app](assets/dscan-desktop.png)

## Desktop app

Download the latest `.dmg` (macOS), `.AppImage` or `.deb` (Linux) from the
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

```
dscan              # scan + interactive checklist
dscan --system     # also scan system dirs (slow, may need permissions)
dscan --dry-run    # preview what would be cleaned, delete nothing
dscan --yes        # non-interactive: clean all SAFE items (caches/build), no TTY needed
dscan --yes --dry-run   # preview the non-interactive clean
dscan history      # space freed so far, what grew back, recent cleans
dscan history --clear   # forget the history (touches no other files)
dscan --version
```

Keys (interactive): `↑/↓` move · `space` toggle · `enter` review · `enter`/`y` confirm · `q` quit.

`--yes` is for scripts/CI: it cleans only regenerable `SAFE` items and never
touches `REVIEW`/`KEEP` data or runs tool-commands.

Folders you excluded in the desktop app are honoured here too: dscan reads the
app's `settings.json` when it exists. Use `--settings <path>` to point at a
specific file (do this in cron jobs, which may not see the same environment),
or `--no-settings` to ignore it. `--yes` refuses to clean if that file cannot
be read. `dscan history` is the exception: it shows what past scans recorded,
so its grown-back list can include a folder you excluded afterwards.

## Install the CLI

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
- REVIEW (user data) → moved to the OS Trash, recoverable:
  - macOS: via Finder, so items get "Put Back" support.
  - Linux: via `gio trash`, or the XDG trash spec (`~/.local/share/Trash`
    with `.trashinfo` records) when `gio` is unavailable.
  - Trashing never overwrites an existing trashed item and works across
    filesystems (copy + remove fallback).
- KEEP (browser/messaging/SSH) → shown but never selectable.
- A confirm screen summarizes deletes vs trash vs tool-cleanups before anything
  is touched; `--dry-run` performs no deletion at all.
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
