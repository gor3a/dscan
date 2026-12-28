import { homedir } from 'node:os'
import { join } from 'node:path'
import { writeFileSync, readFileSync, rmSync, existsSync, mkdirSync, statSync, copyFileSync, utimesSync, chmodSync, renameSync } from 'node:fs'
import { execFileSync } from 'node:child_process'

export type Cadence = 'off' | 'daily' | 'weekly'
const LABEL = 'com.gor3a.dscan'

// AppImage: the bundled sidecar sits in a temporary mount that vanishes when the
// app quits. Keep a stable copy for the scheduled job; returns src on any error.
export function stableSidecar(src: string, destDir: string): string {
  try {
    const dest = join(destDir, 'dscan')
    const s = statSync(src)
    mkdirSync(destDir, { recursive: true })
    let same = false
    try {
      const d = statSync(dest)
      same =
        d.size === s.size &&
        Math.floor(d.mtimeMs / 1000) === Math.floor(s.mtimeMs / 1000) &&
        readFileSync(src).equals(readFileSync(dest))
    } catch {
      // missing destination
    }
    if (!same) {
      const tmp = `${dest}.${process.pid}.tmp`
      try {
        copyFileSync(src, tmp)
        chmodSync(tmp, 0o755)
        utimesSync(tmp, s.atime, s.mtime)
        renameSync(tmp, dest)
      } catch (e) {
        rmSync(tmp, { force: true })
        throw e
      }
    }
    return dest
  } catch (e) {
    console.warn('stableSidecar:', e)
    return src
  }
}

const xmlEscape = (v: string) => v.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')

// One ExecStart argument: quoted so spaces stay inside it; backslash and quote
// are escaped, % is doubled (specifiers) and $ is doubled ($VAR expansion).
const systemdQuote = (v: string) =>
  `"${v.replace(/\\/g, '\\\\').replace(/"/g, '\\"').replace(/%/g, '%%').replace(/\$/g, '$$$$')}"`

// The ExecStart executable differs from an argument: % is still doubled, but $
// is taken literally, and systemd refuses quotes, backslashes and glob
// characters in it. Such a path goes through env as an ordinary argument.
const systemdExec = (v: string) =>
  /["'\\*?[]/.test(v) ? `/usr/bin/env ${systemdQuote(v)}` : `"${v.replace(/%/g, '%%')}"`

export function plistContent(
  binPath: string,
  autoClean: boolean,
  cadence: Cadence,
  settingsPath: string,
): string {
  const cleanArg = autoClean ? '\n    <string>--clean</string>' : ''
  const cal =
    cadence === 'weekly'
      ? '<key>Weekday</key><integer>1</integer><key>Hour</key><integer>11</integer><key>Minute</key><integer>0</integer>'
      : '<key>Hour</key><integer>11</integer><key>Minute</key><integer>0</integer>'
  return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>${LABEL}</string>
  <key>ProgramArguments</key><array>
    <string>${xmlEscape(binPath)}</string>
    <string>notify</string>${cleanArg}
    <string>--settings</string>
    <string>${xmlEscape(settingsPath)}</string>
  </array>
  <key>StartCalendarInterval</key><dict>${cal}</dict>
</dict></plist>
`
}

export function systemdUnits(
  binPath: string,
  autoClean: boolean,
  cadence: Cadence,
  settingsPath: string,
): { service: string; timer: string } {
  const cleanArg = autoClean ? ' --clean' : ''
  const onCal = cadence === 'weekly' ? 'Mon *-*-* 11:00:00' : '*-*-* 11:00:00'
  return {
    service: `[Unit]
Description=dscan scheduled scan
[Service]
Type=oneshot
ExecStart=${systemdExec(binPath)} notify${cleanArg} --settings ${systemdQuote(settingsPath)}
`,
    timer: `[Unit]
Description=dscan scheduled scan timer
[Timer]
OnCalendar=${onCal}
Persistent=true
[Install]
WantedBy=timers.target
`,
  }
}

export interface ScheduleResult {
  ok: boolean
  error?: string
}

// scheduleBlocked: an unpackaged run (npm run dev) shares the production
// userData and LaunchAgent label but resolves a dev sidecar, so it must not
// install the job. DSCAN_SCHEDULE_DIR (tests / local override) lifts the block.
export function scheduleBlocked(isPackaged: boolean): ScheduleResult | null {
  if (isPackaged || process.env.DSCAN_SCHEDULE_DIR) return null
  return { ok: false, error: 'Scheduled scans are only installed from the packaged app.' }
}

function commandExists(cmd: string): boolean {
  try {
    execFileSync('/bin/sh', ['-c', `command -v ${cmd}`], { stdio: 'ignore', timeout: 5000 })
    return true
  } catch {
    return false
  }
}

// applySchedule installs (or, for 'off', removes) the recurring job. With
// DSCAN_SCHEDULE_DIR set, it only writes/removes the unit file and skips the
// launchctl/systemctl activation — used by tests and local dev.
export function applySchedule(
  cadence: Cadence,
  autoClean: boolean,
  binPath: string,
  settingsPath: string,
  platform: NodeJS.Platform = process.platform,
  runner?: (cmd: string, args: string[]) => void, // tests inject a spy
): ScheduleResult {
  const override = process.env.DSCAN_SCHEDULE_DIR
  const run =
    runner ??
    ((cmd: string, args: string[]) => {
      if (override) return
      try {
        execFileSync(cmd, args, { stdio: 'ignore', timeout: 5000 })
      } catch {
        /* best-effort */
      }
    })
  // True when path already holds exactly content. Unchanged files are neither
  // rewritten nor unloaded (unloading would SIGTERM a run in progress); the job
  // is only re-registered. An unreadable file counts as changed (reinstall).
  const unchanged = (path: string, content: string) => {
    try {
      return readFileSync(path, 'utf8') === content
    } catch {
      return false
    }
  }
  try {
    if (platform === 'darwin') {
      const dir = override ?? join(homedir(), 'Library', 'LaunchAgents')
      mkdirSync(dir, { recursive: true })
      const file = join(dir, `${LABEL}.plist`)
      const plist = cadence === 'off' ? '' : plistContent(binPath, autoClean, cadence, settingsPath)
      if (cadence !== 'off' && unchanged(file, plist)) {
        run('launchctl', ['load', '-w', file]) // no-op if already loaded
        return { ok: true }
      }
      run('launchctl', ['unload', file])
      if (cadence === 'off') {
        if (existsSync(file)) rmSync(file)
        return { ok: true }
      }
      writeFileSync(file, plist)
      run('launchctl', ['load', '-w', file])
      return { ok: true }
    }
    if (platform === 'linux') {
      if (!override && !commandExists('systemctl')) return { ok: false, error: 'unavailable' }
      const dir = override ?? join(homedir(), '.config', 'systemd', 'user')
      mkdirSync(dir, { recursive: true })
      const svc = join(dir, 'dscan.service')
      const tmr = join(dir, 'dscan.timer')
      if (cadence === 'off') {
        run('systemctl', ['--user', 'disable', '--now', 'dscan.timer'])
        if (existsSync(svc)) rmSync(svc)
        if (existsSync(tmr)) rmSync(tmr)
        return { ok: true }
      }
      const u = systemdUnits(binPath, autoClean, cadence, settingsPath)
      if (unchanged(svc, u.service) && unchanged(tmr, u.timer)) {
        run('systemctl', ['--user', 'enable', '--now', 'dscan.timer']) // idempotent
        return { ok: true }
      }
      writeFileSync(svc, u.service)
      writeFileSync(tmr, u.timer)
      run('systemctl', ['--user', 'daemon-reload'])
      run('systemctl', ['--user', 'enable', '--now', 'dscan.timer'])
      return { ok: true }
    }
    return { ok: false, error: 'unsupported platform' }
  } catch (e) {
    return { ok: false, error: String(e) }
  }
}
