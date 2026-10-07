import { describe, it, expect, beforeEach } from 'vitest'
import { mkdtempSync } from 'node:fs'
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
