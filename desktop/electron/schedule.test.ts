import { describe, it, expect, afterEach } from 'vitest'
import { plistContent, systemdUnits, applySchedule } from './schedule'
import { mkdtempSync, existsSync } from 'node:fs'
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
  it('systemd quotes and escapes the settings path', () => {
    const u = systemdUnits('/x/dscan', false, 'daily', '/Users/a & b/100%/settings.json')
    expect(u.service).toContain('ExecStart=/x/dscan notify --settings "/Users/a & b/100%%/settings.json"')
    const q = systemdUnits('/x/dscan', false, 'daily', '/a/"q"\\z.json')
    expect(q.service).toContain('--settings "/a/\\"q\\"\\\\z.json"')
  })
  it('systemd units carry ExecStart + OnCalendar', () => {
    const u = systemdUnits('/x/dscan', true, 'weekly', '/u/settings.json')
    expect(u.service).toContain('ExecStart=/x/dscan notify --clean --settings "/u/settings.json"')
    expect(u.timer).toContain('OnCalendar=Mon *-*-* 11:00:00')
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
