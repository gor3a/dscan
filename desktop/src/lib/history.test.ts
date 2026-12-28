import { describe, it, expect } from 'vitest'
import { visibleRegrowth, sourceLabel, tabLabel, cleanAmount, outcome } from './history'
import type { HistorySummary } from './protocol'

const GB = 1024 ** 3
const h: HistorySummary = {
  freed: 0,
  trashed: 0,
  cleans: 0,
  months: [],
  regrowth: {
    bytes: 6 * GB,
    items: [
      { path: '/h/.npm', label: 'npm cache', kind: 'cleanup', cleanedAt: 1, cleanedBytes: 9, bytes: 3 * GB },
      { path: '/w/app/node_modules', label: 'app', kind: 'projects', cleanedAt: 1, cleanedBytes: 9, bytes: 2 * GB },
      { path: '/skip/x/node_modules', label: 'x', kind: 'projects', cleanedAt: 1, cleanedBytes: 9, bytes: GB },
    ],
  },
}

describe('visibleRegrowth', () => {
  it('returns everything without filters', () => {
    const r = visibleRegrowth(h, [])
    expect(r.items).toHaveLength(3)
    expect(r.bytes).toBe(6 * GB)
  })
  it('drops rows under excluded folders and re-sums', () => {
    const r = visibleRegrowth(h, ['/skip'])
    expect(r.items.map((i) => i.label)).toEqual(['npm cache', 'app'])
    expect(r.bytes).toBe(5 * GB)
  })
  it('drops a row that contains an excluded folder, like the lists do', () => {
    const r = visibleRegrowth(h, ['/h/.npm/keep'])
    expect(r.items.map((i) => i.label)).toEqual(['app', 'x'])
    expect(r.bytes).toBe(3 * GB)
  })
  it('keeps rows the engine did not list in the total, less the excluded listed ones', () => {
    const cut = { ...h, regrowth: { ...h.regrowth, bytes: 10 * GB } }
    expect(visibleRegrowth(cut, []).bytes).toBe(10 * GB)
    expect(visibleRegrowth(cut, ['/skip']).bytes).toBe(9 * GB)
  })
  it('never goes below zero', () => {
    const short = { ...h, regrowth: { ...h.regrowth, bytes: GB } }
    expect(visibleRegrowth(short, ['/h', '/w']).bytes).toBe(0)
  })
  it('sums only the listed rows of a kind, since unlisted rows have no known kind', () => {
    const cut = { ...h, regrowth: { ...h.regrowth, bytes: 10 * GB } }
    expect(visibleRegrowth(cut, [], 'projects').bytes).toBe(3 * GB)
    expect(visibleRegrowth(cut, ['/skip'], 'cleanup').bytes).toBe(3 * GB)
  })
  it('can be limited to one kind', () => {
    const r = visibleRegrowth(h, [], 'cleanup')
    expect(r.items.map((i) => i.label)).toEqual(['npm cache'])
    expect(r.bytes).toBe(3 * GB)
  })
  it('tolerates a summary without rows', () => {
    expect(visibleRegrowth({ ...h, regrowth: { bytes: 0 } }, [])).toEqual({ bytes: 0, items: [] })
  })
})

describe('labels', () => {
  it('names sources and tabs', () => {
    expect(sourceLabel('desktop')).toBe('App')
    expect(sourceLabel('cli')).toBe('Terminal')
    expect(sourceLabel('scheduled')).toBe('Scheduled')
    expect(tabLabel('cleanup')).toBe('Clean up')
    expect(tabLabel('projects')).toBe('Projects')
    expect(tabLabel('schedule')).toBe('Clean') // an imported record with a tab we do not know
  })
  it('describes what a clean freed', () => {
    expect(cleanAmount({ freed: 3 * GB, trashed: 0 })).toBe('3.0 GB freed')
    expect(cleanAmount({ freed: 0, trashed: 2 * GB })).toBe('2.0 GB to Trash')
    expect(cleanAmount({ freed: GB, trashed: 2 * GB })).toBe('1.0 GB freed · 2.0 GB to Trash')
    expect(cleanAmount({ freed: 0, trashed: 0 })).toBe('nothing freed')
  })
  it('describes what happened to an item', () => {
    expect(outcome({ label: 'a', bytes: 1, method: 'remove' })).toBe('deleted')
    expect(outcome({ label: 'a', bytes: 1, method: 'trash' })).toBe('to Trash')
    expect(outcome({ label: 'a', bytes: 1, method: 'command' })).toBe('ran')
    expect(outcome({ label: 'a', bytes: 1, method: 'remove', err: 'busy' })).toBe('failed')
    expect(outcome({ label: 'a', bytes: 9, method: 'remove', left: 4 })).toBe('partly deleted')
    expect(outcome({ label: 'a', bytes: 9, method: 'remove', left: 0 })).toBe('deleted')
  })
})
