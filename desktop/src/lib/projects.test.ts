import { describe, it, expect } from 'vitest'
import {
  staleSelection,
  STALE_DAYS,
  projectDirOf,
  splitDir,
  relativeTo,
  buildProjects,
  buildKindGroups,
  checkState,
  agoLabel,
  nestedCounts,
  excludeTitle,
  hiddenSelected,
  hiddenSelectedIds,
} from './projects'
import type { ItemDTO } from './protocol'

const DAY = 86400
function proj(id: string, agoDays: number, nowSecs: number): ItemDTO {
  return {
    id,
    path: id,
    label: id,
    bytes: 100,
    category: 'Projects',
    tier: 'SAFE',
    method: 'remove',
    source: 'heuristic',
    selectable: true,
    modified: nowSecs - agoDays * DAY,
  }
}

describe('staleSelection', () => {
  it('selects projects older than STALE_DAYS, leaves recent', () => {
    const now = 1_700_000_000
    const items = [proj('old', 200, now), proj('recent', 2, now), proj('edge', STALE_DAYS + 1, now)]
    const sel = staleSelection(items, now)
    expect(sel.has('old')).toBe(true)
    expect(sel.has('edge')).toBe(true)
    expect(sel.has('recent')).toBe(false)
  })

  it('uses the given staleDays threshold', () => {
    const now = 1_700_000_000
    const items = [proj('a', 45, now), proj('b', 10, now)]
    expect([...staleSelection(items, now, 30)]).toEqual(['a'])
    expect([...staleSelection(items, now, 90)]).toEqual([])
  })
})

const art = (
  path: string,
  project: string,
  kind: string,
  bytes = 100,
  modified = 0,
): ItemDTO => ({
  id: path,
  path,
  label: project.slice(project.lastIndexOf('/') + 1),
  bytes,
  category: 'Projects',
  tier: 'SAFE',
  method: 'remove',
  source: 'heuristic',
  selectable: true,
  modified,
  kind,
  project,
})
const O = { filter: '', sort: 'size' as const, root: '/r' }

describe('splitDir / projectDirOf / relativeTo', () => {
  it('splits a dir into name and parent', () => {
    expect(splitDir('/r/work/app')).toEqual({ name: 'app', parent: '/r/work' })
    expect(splitDir('/app')).toEqual({ name: 'app', parent: '/' })
  })
  it('uses the engine project, falling back to the artifact parent for items without one', () => {
    expect(projectDirOf(art('/r/a/node_modules', '/r/a', 'node_modules'))).toBe('/r/a')
    const bare = { ...art('/r/b/node_modules', '/r/b', 'node_modules'), project: undefined }
    expect(projectDirOf(bare)).toBe('/r/b')
  })
  it('makes paths root-relative, degrading to the full path when root does not prefix it', () => {
    expect(relativeTo('/r', '/r/a/b')).toBe('a/b')
    expect(relativeTo('/r/', '/r/a/b')).toBe('a/b')
    expect(relativeTo('~', '/Users/me/a')).toBe('/Users/me/a')
    expect(relativeTo('', '/x/y')).toBe('/x/y')
  })
})

describe('buildProjects', () => {
  it('groups artifacts by project dir with sums, newest modified, selected count', () => {
    const items = [
      art('/r/app/node_modules', '/r/app', 'node_modules', 300, 10),
      art('/r/app/.next', '/r/app', '.next', 100, 50),
      art('/r/lib/target', '/r/lib', 'target', 50, 5),
    ]
    const out = buildProjects(items, new Set(['/r/app/.next']), O)
    expect(out.map((p) => p.dir)).toEqual(['/r/app', '/r/lib'])
    expect(out[0]).toMatchObject({ name: 'app', parent: '/r', bytes: 400, modified: 50, selected: 1 })
    expect(out[0].items.map((i) => i.kind)).toEqual(['node_modules', '.next'])
  })

  it('keys by dir so same-basename projects stay separate', () => {
    const items = [art('/r/a/app/node_modules', '/r/a/app', 'node_modules'), art('/r/b/app/node_modules', '/r/b/app', 'node_modules')]
    expect(buildProjects(items, new Set(), O)).toHaveLength(2)
  })

  it('names a .next-only project after the project, not the artifact', () => {
    const out = buildProjects([art('/r/web/.next', '/r/web', '.next')], new Set(), O)
    expect(out[0].name).toBe('web')
  })

  it('filters by project name, root-relative path and kind; ignores case and padding', () => {
    const items = [
      art('/r/work/web/node_modules', '/r/work/web', 'node_modules'),
      art('/r/play/game/target', '/r/play/game', 'target'),
    ]
    const dirs = (f: string) => buildProjects(items, new Set(), { ...O, filter: f }).map((p) => p.dir)
    expect(dirs('work')).toEqual(['/r/work/web'])
    expect(dirs('  GAME ')).toEqual(['/r/play/game'])
    expect(dirs('target')).toEqual(['/r/play/game'])
    expect(dirs('zzz')).toEqual([])
    expect(dirs('')).toHaveLength(2)
  })

  it('sorts by size, oldest (unknown last) and name', () => {
    const items = [
      art('/r/b/node_modules', '/r/b', 'node_modules', 10, 100),
      art('/r/a/node_modules', '/r/a', 'node_modules', 30, 50),
      art('/r/c/node_modules', '/r/c', 'node_modules', 20, 0),
    ]
    const by = (sort: 'size' | 'oldest' | 'name') =>
      buildProjects(items, new Set(), { ...O, sort }).map((p) => p.name)
    expect(by('size')).toEqual(['a', 'c', 'b'])
    expect(by('oldest')).toEqual(['a', 'b', 'c'])
    expect(by('name')).toEqual(['a', 'b', 'c'])
  })
})

describe('buildKindGroups', () => {
  it('groups by kind, largest group first, rows sorted by the active sort', () => {
    const items = [
      art('/r/a/node_modules', '/r/a', 'node_modules', 10),
      art('/r/b/node_modules', '/r/b', 'node_modules', 90),
      art('/r/a/target', '/r/a', 'target', 500),
    ]
    const g = buildKindGroups(items, new Set(['/r/b/node_modules']), O)
    expect(g.map((x) => x.kind)).toEqual(['target', 'node_modules'])
    expect(g[1]).toMatchObject({ bytes: 100, selected: 1 })
    expect(g[1].items.map((i) => i.id)).toEqual(['/r/b/node_modules', '/r/a/node_modules'])
  })
  it('applies the same filter as the project view', () => {
    const items = [art('/r/a/node_modules', '/r/a', 'node_modules'), art('/r/b/target', '/r/b', 'target')]
    expect(buildKindGroups(items, new Set(), { ...O, filter: 'b' }).map((x) => x.kind)).toEqual(['target'])
  })
})

describe('checkState', () => {
  it('maps counts to a tri-state', () => {
    expect(checkState(0, 3)).toBe('off')
    expect(checkState(2, 3)).toBe('mixed')
    expect(checkState(3, 3)).toBe('on')
    expect(checkState(0, 0)).toBe('off')
  })
})

describe('agoLabel', () => {
  const now = 1_700_000_000
  it('returns null for unknown modified so it never shows as ancient', () => {
    expect(agoLabel(0, now, 30)).toBeNull()
  })
  it('labels age and flags stale past staleDays', () => {
    expect(agoLabel(now - 5 * DAY, now, 30)).toEqual({ text: '5d ago', stale: false })
    expect(agoLabel(now - 45 * DAY, now, 30)).toEqual({ text: '1mo ago', stale: true })
    expect(agoLabel(now - 45 * DAY, now, 90)).toEqual({ text: '1mo ago', stale: false })
    expect(agoLabel(now, now, 30)).toEqual({ text: 'today', stale: false })
    expect(agoLabel(now - 800 * DAY, now, 30)).toEqual({ text: '2y ago', stale: true })
  })
})

describe('nestedCounts / excludeTitle', () => {
  const items = [
    art('/r/app/node_modules', '/r/app', 'node_modules'),
    art('/r/app/sub/node_modules', '/r/app/sub', 'node_modules'),
    art('/r/app2/node_modules', '/r/app2', 'node_modules'),
  ]
  it('counts only true descendants, not string-prefix siblings', () => {
    const counts = nestedCounts(items)
    expect(counts.get('/r/app')).toBe(1)
    expect(counts.get('/r/app2') ?? 0).toBe(0)
    expect(counts.get('/r/app/sub') ?? 0).toBe(0)
  })
  it('words the exclude tooltip', () => {
    expect(excludeTitle(1)).toBe('Exclude from scans (also hides 1 nested project)')
    expect(excludeTitle(3)).toBe('Exclude from scans (also hides 3 nested projects)')
    expect(excludeTitle(0)).toBe('Exclude from scans')
  })
})

describe('buildKindGroups name sort', () => {
  it('sorts rows by displayed project name, not artifact parent label', () => {
    const items = [
      art('/r/mono/packages/x/dist', '/r/mono', 'dist'),
      art('/r/zeta/dist', '/r/zeta', 'dist'),
      art('/r/alpha/dist', '/r/alpha', 'dist'),
    ]
    items[0].label = 'x'
    const g = buildKindGroups(items, new Set(), { ...O, sort: 'name' })
    expect(g[0].items.map((i) => splitDir(projectDirOf(i)).name)).toEqual(['alpha', 'mono', 'zeta'])
  })
})

describe('hiddenSelected', () => {
  it('counts selected items that are not visible', () => {
    const a = art('/r/a/node_modules', '/r/a', 'node_modules')
    const b = art('/r/b/node_modules', '/r/b', 'node_modules')
    expect(hiddenSelected([a, b], [a], new Set([a.id, b.id]))).toBe(1)
    expect(hiddenSelected([a, b], [a, b], new Set([a.id]))).toBe(0)
  })
})

describe('hiddenSelectedIds', () => {
  const a = art('/r/work/web/node_modules', '/r/work/web', 'node_modules')
  const b = art('/r/play/game/target', '/r/play/game', 'target')
  it('returns selected ids the filter hides', () => {
    const sel = new Set([a.id, b.id])
    expect([...hiddenSelectedIds([a, b], sel, 'game', '/r')]).toEqual([a.id])
    expect(hiddenSelectedIds([a, b], sel, '', '/r').size).toBe(0)
    expect(hiddenSelectedIds([a, b], new Set([b.id]), 'game', '/r').size).toBe(0)
  })
})
