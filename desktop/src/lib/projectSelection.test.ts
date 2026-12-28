import { describe, it, expect } from 'vitest'
import {
  toggleMany,
  selectVisible,
  clearVisible,
  selectStaleVisible,
  pruneSelection,
  cleanableIds,
} from './projectSelection'
import type { ItemDTO } from './protocol'

const DAY = 86400
const NOW = 1_700_000_000
const it_ = (id: string, agoDays = 1, selectable = true): ItemDTO => ({
  id,
  path: id,
  label: id,
  bytes: 1,
  category: 'Projects',
  tier: 'SAFE',
  method: 'remove',
  source: 'heuristic',
  selectable,
  modified: NOW - agoDays * DAY,
  kind: 'node_modules',
  project: '/r/' + id,
})

describe('toggleMany', () => {
  const vis = [it_('a'), it_('b')]
  it('selects all when none or some are selected', () => {
    expect([...toggleMany(new Set(), vis)].sort()).toEqual(['a', 'b'])
    expect([...toggleMany(new Set(['a']), vis)].sort()).toEqual(['a', 'b'])
  })
  it('clears all when all are selected', () => {
    expect([...toggleMany(new Set(['a', 'b']), vis)]).toEqual([])
  })
  it('never touches ids outside the visible set and skips unselectable items', () => {
    const next = toggleMany(new Set(['hidden']), [it_('a'), it_('lock', 1, false)])
    expect([...next].sort()).toEqual(['a', 'hidden'])
  })
})

describe('selectVisible / clearVisible', () => {
  it('act on visible ids only', () => {
    const vis = [it_('a'), it_('b')]
    expect([...selectVisible(new Set(['hidden']), vis)].sort()).toEqual(['a', 'b', 'hidden'])
    expect([...clearVisible(new Set(['a', 'hidden']), vis)]).toEqual(['hidden'])
  })
})

describe('selectStaleVisible', () => {
  it('replaces the visible part with the stale subset and keeps hidden selections', () => {
    const vis = [it_('old', 200), it_('new', 2)]
    const next = selectStaleVisible(new Set(['new', 'hidden']), vis, NOW, 30)
    expect([...next].sort()).toEqual(['hidden', 'old'])
  })
})

describe('pruneSelection', () => {
  it('drops ids no longer in items', () => {
    const next = pruneSelection(new Set(['a', 'gone']), [it_('a')])
    expect([...next]).toEqual(['a'])
  })
  it('returns the same set when nothing changes', () => {
    const sel = new Set(['a'])
    expect(pruneSelection(sel, [it_('a')])).toBe(sel)
  })
})

describe('cleanableIds', () => {
  it('sends only selected ids that are still visible (excluded ones are not in items)', () => {
    expect(cleanableIds(new Set(['b', 'a', 'excluded']), [it_('a'), it_('b'), it_('c')])).toEqual(['a', 'b'])
  })
})
