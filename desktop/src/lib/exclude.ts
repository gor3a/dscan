import type { ItemDTO } from './protocol'

export function isExcluded(path: string, excludes: string[]): boolean {
  return excludes.some((e) => e !== '' && (path === e || path.startsWith(e + '/')))
}

// coversExcluded: an exclude equals or lies inside path. Cleaning such an item
// would delete the excluded folder, so it is hidden like an excluded one.
export function coversExcluded(path: string, excludes: string[]): boolean {
  if (path === '') return false // command items have no path
  return excludes.some((e) => e !== '' && (e === path || e.startsWith(path + '/')))
}

// excludeTargetFor returns the folder to exclude when the user excludes a row:
// the project root for projects, else the item path.
export function excludeTargetFor(item: ItemDTO): string {
  if (item.project) return item.project
  if (item.kind) return item.path.slice(0, item.path.lastIndexOf('/')) || '/'
  return item.path
}
