import { describe, it, expect, afterEach, vi } from 'vitest'
import { plistContent, systemdUnits, applySchedule, scheduleBlocked, stableSidecar } from './schedule'
import { mkdtempSync, existsSync, readdirSync, statSync, readFileSync, mkdirSync, writeFileSync, utimesSync, chmodSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

afterEach(() => {
  delete process.env.DSCAN_SCHEDULE_DIR
})

describe('schedule', () => {
  it('plist carries bin path, notify, calendar, clean flag', () => {
    const p = plistContent('/x/dscan', false, 'daily', '/u/settings.json')
    expect(p).toContain('/x/dscan')
    expect(p).toContain('<string>notify</string>')
    expect(p).toContain('<key>Hour</key><integer>11</integer>')
    expect(p).not.toContain('--clean')
    const w = plistContent('/x/dscan', true, 'weekly', '/u/settings.json')
    expect(w).toContain('--clean')
    expect(w).toContain('<key>Weekday</key>')
    expect(p).toContain('<string>--settings</string>\n    <string>/u/settings.json</string>')
  })
  it('plist XML-escapes the settings path', () => {
    const p = plistContent('/x/dscan', false, 'daily', '/Users/a & b/<x>/settings.json')
    expect(p).toContain('<string>/Users/a &amp; b/&lt;x&gt;/settings.json</string>')
  })
  it('plist XML-escapes the bin path', () => {
    const p = plistContent('/Users/a & b/<x>/dscan', false, 'daily', '/u/settings.json')
    expect(p).toContain('<string>/Users/a &amp; b/&lt;x&gt;/dscan</string>')
  })
  // Executable token: specifiers apply, environment substitution does not.
  it.each([
    ['a space', '/home/a b/dscan', '"/home/a b/dscan"'],
    ['%', '/home/100%/dscan', '"/home/100%%/dscan"'],
    ['$', '/home/$HOME/${X}/dscan', '"/home/$HOME/${X}/dscan"'],
  ])('systemd quotes a bin path with %s', (_, bin, want) => {
    const u = systemdUnits(bin, false, 'daily', '/u/settings.json')
    expect(u.service).toContain(`ExecStart=${want} notify --settings`)
  })
  // systemd refuses quotes, backslashes and globs in the executable path, so
  // such a path is passed to env as an ordinary (escaped) argument.
  it.each([
    ['"', '/a/"q"/$x/dscan', '"/a/\\"q\\"/$$x/dscan"'],
    ["'", "/a/o'b/dscan", `"/a/o'b/dscan"`],
    ['\\', '/a/b\\c/dscan', '"/a/b\\\\c/dscan"'],
    ['[', '/a/[1]/dscan', '"/a/[1]/dscan"'],
  ])('systemd runs a bin path with %s through env', (_, bin, want) => {
    const u = systemdUnits(bin, false, 'daily', '/u/settings.json')
    expect(u.service).toContain(`ExecStart=/usr/bin/env ${want} notify --settings`)
  })
  it('systemd quotes and escapes the settings path', () => {
    const u = systemdUnits('/x/dscan', false, 'daily', '/Users/a & b/100%/settings.json')
    expect(u.service).toContain('ExecStart="/x/dscan" notify --settings "/Users/a & b/100%%/settings.json"')
    const q = systemdUnits('/x/dscan', false, 'daily', '/a/"q"\\z.json')
    expect(q.service).toContain('--settings "/a/\\"q\\"\\\\z.json"')
  })
  it('systemd units carry ExecStart + OnCalendar', () => {
    const u = systemdUnits('/x/dscan', true, 'weekly', '/u/settings.json')
    expect(u.service).toContain('ExecStart="/x/dscan" notify --clean --settings "/u/settings.json"')
    expect(u.timer).toContain('OnCalendar=Mon *-*-* 11:00:00')
  })
  it('systemd escapes $ so it is not expanded', () => {
    const u = systemdUnits('/x/dscan', false, 'daily', '/Users/$HOME/${X}/settings.json')
    expect(u.service).toContain('--settings "/Users/$$HOME/$${X}/settings.json"')
  })
  it('applySchedule re-registers an unchanged job without unloading or rewriting it', () => {
    const cases = [
      { platform: 'darwin', again: ['launchctl load -w'], banned: ['unload', 'daemon-reload'] },
      {
        platform: 'linux',
        again: ['systemctl --user enable --now dscan.timer'],
        banned: ['disable', 'stop', 'restart', 'daemon-reload'],
      },
    ] as const
    for (const c of cases) {
      const dir = mkdtempSync(join(tmpdir(), 'sched-'))
      process.env.DSCAN_SCHEDULE_DIR = dir
      const calls: string[] = []
      const runner = (cmd: string, args: string[]) => void calls.push([cmd, ...args].join(' '))
      const apply = (cad: 'daily' | 'weekly' | 'off', clean = false) =>
        applySchedule(cad, clean, '/x/dscan', '/u/s.json', c.platform, runner)
      expect(apply('daily').ok).toBe(true)
      const files = readdirSync(dir)
      const before = files.map((f) => statSync(join(dir, f)).mtimeMs)
      calls.length = 0
      expect(apply('daily').ok).toBe(true)
      expect(calls.length).toBe(c.again.length)
      c.again.forEach((x, i) => expect(calls[i]).toContain(x))
      for (const b of c.banned) expect(calls.join('\n')).not.toContain(b)
      expect(files.map((f) => statSync(join(dir, f)).mtimeMs)).toEqual(before)
      // changed content reinstalls
      calls.length = 0
      expect(apply('daily', true).ok).toBe(true)
      expect(calls.length).toBeGreaterThan(c.again.length - 1)
      if (c.platform === 'darwin') expect(calls[0]).toContain('unload')
      else expect(calls[0]).toContain('daemon-reload')
      // off still removes
      calls.length = 0
      expect(apply('off').ok).toBe(true)
      expect(calls.length).toBeGreaterThan(0)
    }
  })
  it('linux: a timer-only change (cadence) reinstalls', () => {
    const dir = mkdtempSync(join(tmpdir(), 'sched-'))
    process.env.DSCAN_SCHEDULE_DIR = dir
    const calls: string[] = []
    const runner = (cmd: string, args: string[]) => void calls.push([cmd, ...args].join(' '))
    applySchedule('daily', false, '/x/dscan', '/u/s.json', 'linux', runner)
    calls.length = 0
    expect(applySchedule('weekly', false, '/x/dscan', '/u/s.json', 'linux', runner).ok).toBe(true)
    expect(calls[0]).toContain('daemon-reload')
    expect(readFileSync(join(dir, 'dscan.timer'), 'utf8')).toContain('Mon')
  })
  it('an unreadable on-disk file takes the reinstall path, not ok:false from the compare', () => {
    const dir = mkdtempSync(join(tmpdir(), 'sched-'))
    process.env.DSCAN_SCHEDULE_DIR = dir
    mkdirSync(join(dir, 'com.gor3a.dscan.plist')) // a directory where the plist should be
    const calls: string[] = []
    const runner = (cmd: string, args: string[]) => void calls.push([cmd, ...args].join(' '))
    applySchedule('daily', false, '/x/dscan', '/u/s.json', 'darwin', runner)
    expect(calls[0]).toContain('unload') // reached the reinstall path
  })
  it('applySchedule writes then removes the unit under DSCAN_SCHEDULE_DIR', () => {
    const dir = mkdtempSync(join(tmpdir(), 'sched-'))
    process.env.DSCAN_SCHEDULE_DIR = dir
    expect(applySchedule('daily', false, '/x/dscan', '/u/settings.json', 'darwin').ok).toBe(true)
    expect(existsSync(join(dir, 'com.gor3a.dscan.plist'))).toBe(true)
    expect(applySchedule('off', false, '/x/dscan', '/u/settings.json', 'darwin').ok).toBe(true)
    expect(existsSync(join(dir, 'com.gor3a.dscan.plist'))).toBe(false)
  })
})

describe('scheduleBlocked', () => {
  it('blocks unpackaged runs unless DSCAN_SCHEDULE_DIR is set', () => {
    expect(scheduleBlocked(false)).toEqual({
      ok: false,
      error: 'Scheduled scans are only installed from the packaged app.',
    })
    expect(scheduleBlocked(true)).toBeNull()
    process.env.DSCAN_SCHEDULE_DIR = '/tmp/x'
    expect(scheduleBlocked(false)).toBeNull()
  })
})

describe('stableSidecar', () => {
  const roots: string[] = []
  afterEach(() => {
    for (const r of roots.splice(0)) rmSync(r, { recursive: true, force: true })
  })
  const mk = () => {
    const root = mkdtempSync(join(tmpdir(), 'dscan-sc-'))
    roots.push(root)
    const src = join(root, 'src-dscan')
    writeFileSync(src, 'binary-v1')
    chmodSync(src, 0o644)
    utimesSync(src, 1_700_000_000, 1_700_000_000)
    return { src, dest: join(root, 'bin') }
  }
  it('copies a missing destination, executable, at <destDir>/dscan', () => {
    const { src, dest } = mk()
    const out = stableSidecar(src, dest)
    expect(out).toBe(join(dest, 'dscan'))
    expect(readFileSync(out, 'utf8')).toBe('binary-v1')
    expect(statSync(out).mode & 0o100).toBeTruthy()
    expect(readdirSync(dest)).toEqual(['dscan'])
  })
  it('does not rewrite an unchanged destination', () => {
    const { src, dest } = mk()
    const out = stableSidecar(src, dest)
    const ino = statSync(out).ino
    stableSidecar(src, dest)
    expect(statSync(out).ino).toBe(ino)
  })
  it('replaces the destination when the source changed', () => {
    const { src, dest } = mk()
    const out = stableSidecar(src, dest)
    writeFileSync(src, 'binary-v2-longer')
    utimesSync(src, 1_800_000_000, 1_800_000_000)
    stableSidecar(src, dest)
    expect(readFileSync(out, 'utf8')).toBe('binary-v2-longer')
  })
  it('replaces the destination when size and mtime match but bytes differ', () => {
    const { src, dest } = mk()
    const out = stableSidecar(src, dest)
    writeFileSync(src, 'binary-v2')
    utimesSync(src, 1_700_000_000, 1_700_000_000)
    stableSidecar(src, dest)
    expect(readFileSync(out, 'utf8')).toBe('binary-v2')
  })
  it('returns src and does not throw when the source is missing', () => {
    const { dest } = mk()
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    expect(stableSidecar('/nonexistent/dscan', dest)).toBe('/nonexistent/dscan')
    expect(warn).toHaveBeenCalled()
    warn.mockRestore()
  })
})
