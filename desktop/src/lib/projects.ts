import type { ItemDTO } from './protocol'
import type { Selection } from './selection'
import { sortItems, type SortBy } from './sortItems'

export const STALE_DAYS = 30

// staleSelection pre-checks projects untouched for more than staleDays.
export function staleSelection(
  items: ItemDTO[],
  nowSecs: number,
  staleDays: number = STALE_DAYS,
): Selection {
  const cutoff = nowSecs - staleDays * 86400
  return new Set(
    items
      .filter((i) => i.selectable && (i.modified ?? 0) > 0 && (i.modified ?? 0) < cutoff)
      .map((i) => i.id),
  )
}

export type ProjectsLayout = 'project' | 'kind'

export interface Project {
  dir: string
  name: string
  parent: string
  items: ItemDTO[] // visible artifacts only, largest first
  bytes: number
  modified: number // newest artifact modified (0 = unknown)
  selected: number // selected among items
}

export interface KindGroup {
  kind: string
  items: ItemDTO[]
  bytes: number
  selected: number
}

export interface BuildOpts {
  filter: string
  sort: SortBy
  root: string
}

export interface Age {
  text: string
  stale: boolean
}

// projectDirOf returns the project root of an artifact. The engine always sets
// `project` on projects-tab items; the parent-dir fallback exists only because
// ItemDTO is shared with tabs that have no such field.
export function projectDirOf(i: ItemDTO): string {
  return i.project ?? (i.path.slice(0, i.path.lastIndexOf('/')) || '/')
}

export function splitDir(dir: string): { name: string; parent: string } {
  const slash = dir.lastIndexOf('/')
  return { name: dir.slice(slash + 1), parent: dir.slice(0, slash) || '/' }
}

// relativeTo strips root from path. When root does not prefix path (e.g. the
// unexpanded "~" before a folder is picked) the full path is returned.
export function relativeTo(root: string, path: string): string {
  const r = root.replace(/\/+$/, '')
  return r !== '' && path.startsWith(r + '/') ? path.slice(r.length + 1) : path
}

export function matchesFilter(i: ItemDTO, query: string, root: string): boolean {
  const needle = query.trim().toLowerCase()
  if (needle === '') return true
  const dir = projectDirOf(i)
  const hay = `${splitDir(dir).name} ${relativeTo(root, dir)} ${i.kind ?? ''}`.toLowerCase()
  return hay.includes(needle)
}

export function buildProjects(items: ItemDTO[], sel: Selection, o: BuildOpts): Project[] {
  const byDir = new Map<string, Project>()
  for (const i of items) {
    if (!matchesFilter(i, o.filter, o.root)) continue
    const dir = projectDirOf(i)
    let p = byDir.get(dir)
    if (!p) {
      p = { dir, ...splitDir(dir), items: [], bytes: 0, modified: 0, selected: 0 }
      byDir.set(dir, p)
    }
    p.items.push(i)
    p.bytes += i.bytes
    p.modified = Math.max(p.modified, i.modified ?? 0)
    if (sel.has(i.id)) p.selected++
  }
  const out = [...byDir.values()]
  for (const p of out) p.items = sortItems(p.items, 'size')
  const age = (p: Project) => (p.modified > 0 ? p.modified : Infinity)
  switch (o.sort) {
    case 'size':
      out.sort((a, b) => b.bytes - a.bytes)
      break
    case 'oldest':
      out.sort((a, b) => age(a) - age(b))
      break
    case 'name':
      out.sort((a, b) => a.name.localeCompare(b.name) || a.dir.localeCompare(b.dir))
      break
  }
  return out
}

// sortByProjectName orders rows by the project name they display (not the
// artifact's parent-folder label, which differs for monorepo packages).
function sortByProjectName(rows: ItemDTO[]): ItemDTO[] {
  const key = (i: ItemDTO) => splitDir(projectDirOf(i)).name
  return [...rows].sort(
    (a, b) => key(a).localeCompare(key(b)) || projectDirOf(a).localeCompare(projectDirOf(b)),
  )
}

export function buildKindGroups(items: ItemDTO[], sel: Selection, o: BuildOpts): KindGroup[] {
  const byKind = new Map<string, ItemDTO[]>()
  for (const i of items) {
    if (!matchesFilter(i, o.filter, o.root)) continue
    const k = i.kind ?? 'node_modules'
    const rows = byKind.get(k)
    if (rows) rows.push(i)
    else byKind.set(k, [i])
  }
  return [...byKind.entries()]
    .map(([kind, rows]) => ({
      kind,
      items: o.sort === 'name' ? sortByProjectName(rows) : sortItems(rows, o.sort),
      bytes: rows.reduce((n, i) => n + i.bytes, 0),
      selected: rows.filter((i) => sel.has(i.id)).length,
    }))
    .sort((a, b) => b.bytes - a.bytes)
}

export function checkState(selected: number, total: number): 'on' | 'mixed' | 'off' {
  if (selected === 0 || total === 0) return 'off'
  return selected === total ? 'on' : 'mixed'
}

export function agoLabel(modified: number, nowSecs: number, staleDays: number): Age | null {
  if (modified <= 0) return null
  const days = Math.max(0, Math.floor((nowSecs - modified) / 86400))
  const stale = days > staleDays
  if (days >= 365) return { text: `${Math.floor(days / 365)}y ago`, stale }
  if (days >= 30) return { text: `${Math.floor(days / 30)}mo ago`, stale }
  if (days >= 1) return { text: `${days}d ago`, stale }
  return { text: 'today', stale }
}

// nestedCounts maps each directory to the number of distinct projects strictly
// inside it; excluding a dir hides them too because exclusion matches by path
// prefix. Built once per items so lookups are O(1).
export function nestedCounts(items: ItemDTO[]): Map<string, number> {
  const dirs = new Set<string>()
  for (const i of items) dirs.add(projectDirOf(i))
  const counts = new Map<string, number>()
  for (const d of dirs) {
    let a = d
    for (let idx = a.lastIndexOf('/'); idx > 0; idx = a.lastIndexOf('/')) {
      a = a.slice(0, idx)
      counts.set(a, (counts.get(a) ?? 0) + 1)
    }
  }
  return counts
}

export function excludeTitle(nested: number): string {
  return nested > 0
    ? `Exclude from scans (also hides ${nested} nested project${nested === 1 ? '' : 's'})`
    : 'Exclude from scans'
}

// hiddenSelected counts selected items that the search filter is hiding.
export function hiddenSelected(items: ItemDTO[], visible: ItemDTO[], sel: Selection): number {
  const shown = new Set(visible.map((i) => i.id))
  return items.filter((i) => sel.has(i.id) && !shown.has(i.id)).length
}

// hiddenSelectedIds returns the ids of selected items the search filter hides.
export function hiddenSelectedIds(
  items: ItemDTO[],
  sel: Selection,
  filter: string,
  root: string,
): Set<string> {
  return new Set(
    items.filter((i) => sel.has(i.id) && !matchesFilter(i, filter, root)).map((i) => i.id),
  )
}
