import { describe, it, expect, beforeEach } from 'vitest'
import { mkdtempSync, writeFileSync, readFileSync, chmodSync, symlinkSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { Store } from './store'

let dir: string
beforeEach(() => {
  dir = mkdtempSync(join(tmpdir(), 'dscan-store-'))
})

describe('Store', () => {
  it('returns defaults when files are missing', () => {
    const s = new Store(dir)
    expect(s.getSettings()).toEqual({
      staleDays: 30,
      theme: 'system',
      excludes: [],
      schedule: 'off',
      scheduleAutoClean: false,
      projectsView: 'project',
      projectsSort: 'size',
    })
    expect(s.getHistory()).toEqual([])
  })
  it('merges partial settings and persists', () => {
    const s = new Store(dir)
    s.setSettings({ staleDays: 90 })
    s.setSettings({ lastProjectRoot: '/x' })
    expect(new Store(dir).getSettings()).toEqual({
      staleDays: 90,
      lastProjectRoot: '/x',
      theme: 'system',
      excludes: [],
      schedule: 'off',
      scheduleAutoClean: false,
      projectsView: 'project',
      projectsSort: 'size',
    })
  })
  it('persists projects view and sort', () => {
    const s = new Store(dir)
    s.setSettings({ projectsView: 'kind', projectsSort: 'oldest' })
    const got = new Store(dir).getSettings()
    expect(got.projectsView).toBe('kind')
    expect(got.projectsSort).toBe('oldest')
  })
  it('appends history entries', () => {
    const s = new Store(dir)
    s.addHistory({ at: 1, freed: 10, trashed: 2, items: 3, tab: 'cleanup' })
    expect(new Store(dir).getHistory()).toHaveLength(1)
  })
})

describe('Store with a settings file it cannot use', () => {
  const file = () => join(dir, 'settings.json')

  // Both calls must throw and name the file; the file must stay as it was.
  const expectRefused = () => {
    const s = new Store(dir)
    expect(() => s.getSettings()).toThrow(`Could not read the settings file ${file()}`)
    expect(() => s.setSettings({ staleDays: 90 })).toThrow(file())
  }

  it.each([
    ['malformed JSON', '{"excludes": ["/h/keep"],'],
    ['an empty file', ''],
    ['null', 'null'],
    ['an array', '["/h/keep"]'],
    ['a string', '"/h/keep"'],
    ['a number', '30'],
    ['excludes as a string', '{"excludes": "/h/keep"}'],
    ['excludes as an object', '{"excludes": {}}'],
    ['excludes as null', '{"excludes": null}'],
    ['a non-string exclude', '{"excludes": ["/h/keep", 1]}'],
    ['a non-string lastProjectRoot', '{"lastProjectRoot": 5}'],
    ['an unknown schedule', '{"schedule": "never"}'],
    ['a non-boolean scheduleAutoClean', '{"scheduleAutoClean": "false"}'],
  ])('refuses %s and leaves the bytes unchanged', (_name, body) => {
    writeFileSync(file(), body)
    expectRefused()
    expect(readFileSync(file(), 'utf8')).toBe(body)
  })

  it.skipIf(process.getuid?.() === 0)('refuses an unreadable file and leaves it unchanged', () => {
    const body = '{"excludes": ["/h/keep"]}'
    writeFileSync(file(), body)
    chmodSync(file(), 0o000)
    try {
      expectRefused()
    } finally {
      chmodSync(file(), 0o600)
    }
    expect(readFileSync(file(), 'utf8')).toBe(body)
  })

  it('refuses a link whose target is gone, not treating it as a first run', () => {
    symlinkSync(join(dir, 'gone.json'), file())
    expectRefused()
  })

  it('reads a good file and keeps its excludes through a write', () => {
    writeFileSync(file(), '{"excludes": ["/h/keep"], "schedule": "weekly", "scheduleAutoClean": true}')
    new Store(dir).setSettings({ staleDays: 90 })
    expect(new Store(dir).getSettings()).toMatchObject({
      staleDays: 90,
      excludes: ['/h/keep'],
      schedule: 'weekly',
      scheduleAutoClean: true,
    })
  })
})
