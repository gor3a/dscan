import type { ItemDTO } from './protocol'

export const COVERS_EXCLUDE_NOTE = 'Contains a folder you excluded'

// canExclude: the disk root and relative paths protect nothing.
export function canExclude(path: string): boolean {
  return /^\/+[^/]/.test(path)
}

export const ROOT_EXCLUDE_REFUSED = 'The whole disk cannot be excluded.'

export function isExcluded(path: string, excludes: string[]): boolean {
  return excludes.some((e) => e !== '' && (path === e || path.startsWith(e + '/')))
}

// coversExcluded: an exclude equals or lies inside path. Cleaning such an item
// would delete the excluded folder, so it is hidden like an excluded one.
export function coversExcluded(path: string, excludes: string[]): boolean {
  if (path === '') return false // command items have no path
  return excludes.some((e) => e !== '' && (e === path || e.startsWith(path + '/')))
}

// applyExcludes is what the lists may show. Excluded rows are hidden, and so
// are catalog and project rows that cover an exclude. A large-folder row that
// covers one stays, locked, so the user still sees where the space is.
export function applyExcludes(items: ItemDTO[], excludes: string[]): ItemDTO[] {
  return items.flatMap((i): ItemDTO[] => {
    if (isExcluded(i.path, excludes)) return []
    if (!coversExcluded(i.path, excludes)) return [i]
    if (i.source !== 'heuristic' || i.category !== 'Large files') return []
    return [{ ...i, tier: 'KEEP', selectable: false, note: COVERS_EXCLUDE_NOTE }]
  })
}

// excludeTargetFor returns the folder to exclude when the user excludes a row:
// the project root for projects, else the item path.
export function excludeTargetFor(item: ItemDTO): string {
  if (item.project) return item.project
  if (item.kind) return item.path.slice(0, item.path.lastIndexOf('/')) || '/'
  return item.path
}
