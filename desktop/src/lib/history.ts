import type { HistoryCleanItem, HistorySummary, RegrownItem } from './protocol'
import { coversExcluded, isExcluded } from './exclude'
import { humanBytes } from './format'

// Regrowth below this is not worth a banner on the Clean up tab.
export const REGROWTH_BANNER_MIN = 100 * 1024 * 1024

// visibleRegrowth is the regrowth the user should see: rows inside or around an
// excluded folder are dropped (the snapshot may be older than the exclude),
// optionally limited to one kind. The engine lists only the largest rows, so the
// unfiltered total is its own, less the excluded rows we can see. Unlisted rows
// have no known kind: a kind total sums the listed rows only.
export function visibleRegrowth(
  h: HistorySummary,
  excludes: string[],
  kind?: RegrownItem['kind'],
): { bytes: number; items: RegrownItem[] } {
  const excluded = (i: RegrownItem) => isExcluded(i.path, excludes) || coversExcluded(i.path, excludes)
  const all = h.regrowth.items ?? []
  const items = all.filter((i) => !excluded(i) && (!kind || i.kind === kind))
  const sum = (rows: RegrownItem[]) => rows.reduce((n, i) => n + i.bytes, 0)
  const bytes = kind ? sum(items) : Math.max(0, h.regrowth.bytes - sum(all.filter(excluded)))
  return { bytes, items }
}

export function sourceLabel(source: string): string {
  return source === 'cli' ? 'Terminal' : source === 'scheduled' ? 'Scheduled' : 'App'
}

const TAB_LABEL: Record<string, string> = {
  cleanup: 'Clean up',
  projects: 'Projects',
  toolchains: 'Toolchains',
  map: 'Map',
  apps: 'Apps',
}

export function tabLabel(tab: string): string {
  return TAB_LABEL[tab] ?? 'Clean'
}

export function cleanAmount(c: { freed: number; trashed: number }): string {
  if (c.freed > 0 && c.trashed > 0) return `${humanBytes(c.freed)} freed · ${humanBytes(c.trashed)} to Trash`
  if (c.trashed > 0) return `${humanBytes(c.trashed)} to Trash`
  if (c.freed > 0) return `${humanBytes(c.freed)} freed`
  return 'nothing freed'
}

export function outcome(i: HistoryCleanItem): 'failed' | 'to Trash' | 'ran' | 'partly deleted' | 'deleted' {
  if (i.err) return 'failed'
  if (i.method === 'trash') return 'to Trash'
  if (i.method === 'command') return 'ran'
  if ((i.left ?? 0) > 0) return 'partly deleted'
  return 'deleted'
}

// day formats a unix-seconds timestamp as "Nov 3", adding the year when it is
// not the current one.
export function day(at: number, now: Date = new Date()): string {
  const d = new Date(at * 1000)
  return d.toLocaleDateString(
    'en-US',
    d.getFullYear() === now.getFullYear()
      ? { month: 'short', day: 'numeric' }
      : { month: 'short', day: 'numeric', year: 'numeric' },
  )
}

export function monthName(start: number, month: 'short' | 'long' = 'short'): string {
  return new Date(start * 1000).toLocaleDateString('en-US', { month })
}
