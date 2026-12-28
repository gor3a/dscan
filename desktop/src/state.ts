import type { DscanEvent, Disk, ItemDTO, TreeNode, AppDTO, Leftover, PlanItem, GitState, PlanProc, HistorySummary } from './lib/protocol'
import type { Selection } from './lib/selection'

export type Tab = 'cleanup' | 'projects' | 'map' | 'apps' | 'schedule' | 'toolchains' | 'history'

export interface Settings {
  staleDays: number
  lastProjectRoot?: string
  theme?: 'system' | 'light' | 'dark'
  excludes?: string[]
  schedule?: 'off' | 'daily' | 'weekly'
  scheduleAutoClean?: boolean
  projectsView?: 'project' | 'kind'
  projectsSort?: 'size' | 'oldest' | 'name'
}
export type Modal = 'about' | 'settings' | 'uninstall' | null

export interface CleanResult {
  freed: number
  trashed: number
  errors: string[]
}

export interface CleanPlanState {
  planId: string
  ids: string[] // frozen when the dialog opens; Confirm deletes the plan's items, not the live selection
  items: PlanItem[]
  missing: number
  itemsReceived: boolean
  done: boolean
  git: Record<string, GitState> // project root -> status (only projects inside a repo)
  gitReceived: boolean
  procs: PlanProc[]
  procsStatus: 'pending' | 'ok' | 'unavailable' | 'timedOut'
}

export interface TabState {
  scanning: boolean
  phase?: string
  scanned: number
  bytes: number
  currentPath?: string
  disk?: Disk
  items: ItemDTO[]
  selection: Selection
  reclaimable: number
}

export interface MapState {
  scanning: boolean
  scanned: number
  bytes: number
  currentPath?: string
  tree: TreeNode | null
}

export interface AppsState {
  scanning: boolean
  hostAppleSilicon: boolean
  apps: AppDTO[]
  leftovers: Leftover[] // for the currently-open uninstall modal
}

export interface State {
  tab: Tab
  cleanup: TabState
  projects: TabState
  toolchains: TabState
  map: MapState
  apps: AppsState
  pendingCleanIds: string[]
  result?: CleanResult
  cleanPlan: CleanPlanState | null
  history: HistorySummary
  settings: Settings
  modal: Modal
}

export type Action =
  | { type: 'setTab'; tab: Tab }
  | { type: 'startScan'; tab: Tab }
  | { type: 'stopScan' }
  | { type: 'startClean'; ids: string[] }
  | { type: 'event'; event: DscanEvent }
  | { type: 'setSelection'; selection: Selection }
  | { type: 'setSettings'; settings: Settings }
  | { type: 'openModal'; modal: Modal }
  | { type: 'openPlan'; planId: string; ids: string[] }
  | { type: 'closePlan' }

function emptyTab(): TabState {
  return { scanning: false, scanned: 0, bytes: 0, items: [], selection: new Set(), reclaimable: 0 }
}

function emptyMap(): MapState {
  return { scanning: false, scanned: 0, bytes: 0, tree: null }
}

function emptyApps(): AppsState {
  return { scanning: false, hostAppleSilicon: false, apps: [], leftovers: [] }
}

export function emptyHistory(): HistorySummary {
  return { freed: 0, trashed: 0, cleans: 0, months: [], regrowth: { bytes: 0 } }
}

export function initialState(): State {
  return {
    tab: 'cleanup',
    cleanup: emptyTab(),
    projects: emptyTab(),
    toolchains: emptyTab(),
    map: emptyMap(),
    apps: emptyApps(),
    pendingCleanIds: [],
    cleanPlan: null,
    history: emptyHistory(),
    settings: {
      staleDays: 30,
      theme: 'system',
      excludes: [],
      schedule: 'off',
      scheduleAutoClean: false,
      projectsView: 'project',
      projectsSort: 'size',
    },
    modal: null,
  }
}

// Tabs with no TabState of their own (map and apps have dedicated slices;
// schedule and history have none).
function hasNoTabState(tab: Tab): tab is 'map' | 'apps' | 'schedule' | 'history' {
  return tab === 'map' || tab === 'apps' || tab === 'schedule' || tab === 'history'
}

// activeTab returns the TabState for the current tab. The Map tab has no
// TabState (it uses the `map` slice); callers gate on `tab` and never render
// TabState-driven UI on Map, so a cleanup placeholder is harmless here.
export function activeTab(s: State): TabState {
  // map/apps/schedule/history have no per-tab scan slice; return a harmless placeholder.
  return hasNoTabState(s.tab) ? s.cleanup : s[s.tab]
}

// Only the tabs that own a TabState may be written through here.
function setTabState(s: State, tab: 'cleanup' | 'projects' | 'toolchains', t: TabState): State {
  return { ...s, [tab]: t }
}

export function reduce(s: State, a: Action): State {
  switch (a.type) {
    case 'setTab':
      return { ...s, tab: a.tab }
    case 'startScan':
      // Marks the target slice scanning. It does NOT change the visible tab —
      // a background scan (e.g. the mount apps probe) must never steal focus.
      if (a.tab === 'map') return { ...s, map: { ...emptyMap(), scanning: true } }
      if (a.tab === 'apps')
        return {
          ...s,
          apps: { ...emptyApps(), hostAppleSilicon: s.apps.hostAppleSilicon, scanning: true },
        }
      if (hasNoTabState(a.tab)) return s
      return setTabState(
        a.tab === 'projects' ? { ...s, cleanPlan: null } : s,
        a.tab,
        { ...emptyTab(), scanning: true },
      )
    case 'stopScan':
      // User stopped the in-progress scan on the visible tab: clear its scanning
      // flag. (A cancel may not produce a terminal event, so we settle the UI.)
      if (s.tab === 'map') return { ...s, map: { ...s.map, scanning: false } }
      if (s.tab === 'apps') return { ...s, apps: { ...s.apps, scanning: false } }
      if (s.tab === 'schedule' || s.tab === 'history') return s
      return setTabState(s, s.tab, { ...activeTab(s), scanning: false })
    case 'startClean':
      return { ...s, pendingCleanIds: a.ids }
    case 'setSelection':
      // Only cleanup/projects have a selectable TabState. map/apps have no
      // selection model (apps uses local component state), and activeTab() falls
      // back to the cleanup slice for them — so writing it back here would
      // clobber s.apps/s.map with a TabState. Ignore.
      if (hasNoTabState(s.tab)) return s
      return setTabState(s, s.tab, { ...activeTab(s), selection: a.selection })
    case 'setSettings':
      return { ...s, settings: a.settings }
    case 'openModal':
      return { ...s, modal: a.modal }
    case 'openPlan':
      return {
        ...s,
        cleanPlan: {
          planId: a.planId,
          ids: a.ids,
          items: [],
          missing: 0,
          itemsReceived: false,
          done: false,
          git: {},
          gitReceived: false,
          procs: [],
          procsStatus: 'pending',
        },
      }
    case 'closePlan':
      return { ...s, cleanPlan: null }
    case 'event':
      return applyEvent(s, a.event)
  }
}

function applyEvent(s: State, e: DscanEvent): State {
  // cleanResult applies to the tab that initiated the clean, carried on the event
  // (falls back to the visible tab for safety).
  if (e.event === 'cleanResult') {
    const result = { freed: e.freed ?? 0, trashed: e.trashed ?? 0, errors: e.errors ?? [] }
    const tab = e.tab ?? s.tab
    if (tab === 'map' || tab === 'schedule' || tab === 'history') return { ...s, pendingCleanIds: [], result }
    // Rows the engine refused or failed to delete stay listed.
    const failed = new Set(e.failed)
    const cleaned = new Set(s.pendingCleanIds.filter((id) => !failed.has(id)))
    if (tab === 'apps') {
      const apps = s.apps.apps.filter((a) => !cleaned.has(a.id))
      return { ...s, apps: { ...s.apps, apps, leftovers: [] }, pendingCleanIds: [], result }
    }
    const t = s[tab]
    const items = t.items.filter((i) => !cleaned.has(i.id))
    const selection = new Set([...t.selection].filter((id) => !cleaned.has(id)))
    return {
      ...setTabState(s, tab, { ...t, items, selection }),
      pendingCleanIds: [],
      result,
    }
  }

  // Clean-plan events carry `tab` but belong to State.cleanPlan, never a tab
  // slice, so they are handled before the generic tab routing below. Events for
  // a dismissed or superseded plan (planId mismatch) are dropped.
  if (e.event === 'cleanPlan' || e.event === 'cleanPlanDone') {
    const p = s.cleanPlan
    if (!p || p.planId !== e.planId) return s
    if (e.event === 'cleanPlanDone') {
      // A procs stage that never arrived is "couldn't check", never "all clear".
      return {
        ...s,
        cleanPlan: { ...p, done: true, procsStatus: p.procsStatus === 'pending' ? 'unavailable' : p.procsStatus },
      }
    }
    switch (e.stage) {
      case 'items':
        return {
          ...s,
          cleanPlan: { ...p, items: e.planItems ?? [], missing: e.missing ?? 0, itemsReceived: true },
        }
      case 'git': {
        const git: Record<string, GitState> = {}
        for (const g of e.git ?? []) git[g.project] = g.state
        return { ...s, cleanPlan: { ...p, git, gitReceived: true } }
      }
      case 'procs':
        return {
          ...s,
          cleanPlan: {
            ...p,
            procs: e.procs ?? [],
            procsStatus: e.unavailable ? 'unavailable' : e.timedOut ? 'timedOut' : 'ok',
          },
        }
      default:
        return s
    }
  }

  // Apps slice: host/app/leftovers route here, never to a TabState.
  if (e.event === 'host') {
    return { ...s, apps: { ...s.apps, hostAppleSilicon: e.host.arch === 'appleSilicon' } }
  }
  if (e.event === 'app') {
    return { ...s, apps: { ...s.apps, apps: [...s.apps.apps, e.app] } }
  }
  if (e.event === 'leftovers') {
    return { ...s, apps: { ...s.apps, leftovers: e.leftovers ?? [] } }
  }

  // Map slice: the tree event terminates the map scan.
  if (e.event === 'tree') {
    return { ...s, map: { ...s.map, scanning: false, tree: e.node } }
  }

  // `error` is not tab-scoped; it has no slice to update.
  if (e.event === 'error') return s

  // The history summary is global: it belongs to no tab slice.
  if (e.event === 'history') return { ...s, history: e.history }

  // Everything else is tab-scoped scan progress. Route strictly by event.tab so
  // concurrent scans on different tabs never cross-contaminate.
  const tab = e.tab
  if (!tab) return s
  if (tab === 'map') {
    if (e.event === 'progress') {
      return {
        ...s,
        map: { ...s.map, scanned: e.scanned ?? 0, bytes: e.bytes ?? 0, currentPath: e.path },
      }
    }
    return s
  }
  if (tab === 'apps') {
    if (e.event === 'scanDone') return { ...s, apps: { ...s.apps, scanning: false } }
    return s // progress during apps scan: ignore (no per-file UI)
  }

  const t = s[tab]
  let nt: TabState
  switch (e.event) {
    case 'disk':
      nt = { ...t, disk: e.disk }
      break
    case 'item': {
      const idx = t.items.findIndex((i) => i.id === e.item.id)
      const items =
        idx === -1 ? [...t.items, e.item] : t.items.map((i, k) => (k === idx ? e.item : i))
      nt = { ...t, items }
      break
    }
    case 'progress':
      nt = { ...t, scanned: e.scanned ?? 0, phase: e.phase, bytes: e.bytes ?? 0, currentPath: e.path }
      break
    case 'scanDone':
      nt = { ...t, scanning: false, reclaimable: e.reclaimable ?? 0 }
      break
    default:
      return s
  }
  return setTabState(s, tab, nt)
}
