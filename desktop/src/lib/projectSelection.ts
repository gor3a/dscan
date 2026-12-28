import type { ItemDTO } from './protocol'
import type { Selection } from './selection'
import { staleSelection } from './projects'

// All helpers take `visible`: the artifacts currently shown (passes the search
// filter, not excluded). They never add or remove ids outside it.

const selectable = (items: ItemDTO[]) => items.filter((i) => i.selectable)

// toggleMany selects every selectable visible item, or clears them all when they
// are already fully selected.
export function toggleMany(sel: Selection, visible: ItemDTO[]): Selection {
  const group = selectable(visible)
  const all = group.length > 0 && group.every((i) => sel.has(i.id))
  const next = new Set(sel)
  for (const i of group) {
    if (all) next.delete(i.id)
    else next.add(i.id)
  }
  return next
}

export function selectVisible(sel: Selection, visible: ItemDTO[]): Selection {
  const next = new Set(sel)
  for (const i of selectable(visible)) next.add(i.id)
  return next
}

export function clearVisible(sel: Selection, visible: ItemDTO[]): Selection {
  const next = new Set(sel)
  for (const i of visible) next.delete(i.id)
  return next
}

// selectStaleVisible makes the visible part of the selection equal to the stale
// visible items, leaving hidden selections alone.
export function selectStaleVisible(
  sel: Selection,
  visible: ItemDTO[],
  nowSecs: number,
  staleDays: number,
): Selection {
  const next = clearVisible(sel, visible)
  for (const id of staleSelection(visible, nowSecs, staleDays)) next.add(id)
  return next
}

// pruneSelection drops ids that no longer exist in items (excluded or vanished).
// Returns `sel` itself when nothing was dropped so callers can skip a dispatch.
export function pruneSelection(sel: Selection, items: ItemDTO[]): Selection {
  const live = new Set(items.map((i) => i.id))
  const kept = [...sel].filter((id) => live.has(id))
  return kept.length === sel.size ? sel : new Set(kept)
}

// cleanableIds is what a clean may delete: selected AND still in items AND
// selectable.
export function cleanableIds(sel: Selection, items: ItemDTO[]): string[] {
  const live = new Set(selectable(items).map((i) => i.id))
  return [...sel].filter((id) => live.has(id)).sort()
}
