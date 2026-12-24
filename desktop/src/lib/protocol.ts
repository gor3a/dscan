export type AppArch = 'intel' | 'appleSilicon' | 'universal' | 'unknown'

export interface AppDTO {
  id: string
  name: string
  bundleId: string
  path: string
  bytes: number
  arch: AppArch
}

export interface Leftover {
  path: string
  label: string
  bytes: number
}

export interface PlanItem {
  id: string
  path: string
  bytes: number
  project: string // project root dir the artifact belongs to
}

export type Tier = 'SAFE' | 'REVIEW' | 'KEEP'
export type Method = 'remove' | 'trash' | 'command'

export interface ItemDTO {
  id: string
  path: string
  label: string
  bytes: number
  category: string
  tier: Tier
  method: Method
  source: 'catalog' | 'heuristic'
  selectable: boolean
  note?: string // renderer-only: why a row is protected, shown in the row
  modified?: number // unix secs, projects only
  kind?: string // project artifact kind (node_modules, .next, target, …)
  project?: string // project root dir (projects tab only)
  command?: string[]
}

export interface Disk {
  used: number
  free: number
  total: number
}

export interface TreeNode {
  name: string
  path: string
  bytes: number
  dir: boolean
  children?: TreeNode[]
}

// EventTab routes a tab-scoped event to its slice. The backend stamps it on
// every scan/clean event so two concurrent scans never cross-contaminate.
export type EventTab = 'cleanup' | 'projects' | 'map' | 'apps' | 'toolchains'

export type GitState = 'dirty' | 'clean' | 'unknown'

export interface PlanGit {
  project: string
  state: GitState
}

export interface PlanProc {
  pid: number
  name: string
  fd: 'cwd' | 'open'
  itemId: string // the plan item (artifact id) whose files the process is using
}

// --- history (internal/history Summary) ---------------------------------------

export interface HistoryCleanItem {
  path?: string
  label: string
  bytes: number
  tier?: Tier
  method?: Method
  left?: number // bytes still there after a successful remove
  err?: string // set when the item failed
}

export interface HistoryClean {
  at: number // unix secs
  source: 'desktop' | 'cli' | 'scheduled'
  tab: string // cleanup | projects | toolchains | map | apps (imported records may differ)
  freed: number
  trashed: number
  count: number // items attempted; items may be shorter or absent
  items?: HistoryCleanItem[]
}

export interface HistoryMonth {
  start: number
  freed: number
  trashed: number
  cleans: number
}

export interface HistoryDiskPoint {
  at: number
  free: number
  total: number
  reclaimable: number
}

export interface RegrownItem {
  path: string
  label: string
  kind: 'cleanup' | 'projects'
  cleanedAt: number
  cleanedBytes: number
  bytes: number // how much has grown back
}

export interface HistorySummary {
  freed: number
  trashed: number
  cleans: number
  since?: number
  months: HistoryMonth[]
  disk?: HistoryDiskPoint[]
  recent?: HistoryClean[]
  regrowth: { bytes: number; asOf?: number; items?: RegrownItem[] }
}

export type DscanEvent =
  | { event: 'disk'; tab?: EventTab; disk: Disk }
  | { event: 'item'; tab?: EventTab; item: ItemDTO }
  // numeric fields are optional: Go omits them when zero (omitempty)
  | { event: 'progress'; tab?: EventTab; scanned?: number; phase?: string; bytes?: number; path?: string }
  | { event: 'scanDone'; tab?: EventTab; reclaimable?: number }
  | { event: 'tree'; tab?: EventTab; path?: string; node: TreeNode | null }
  | { event: 'cleanResult'; tab?: EventTab; freed?: number; trashed?: number; errors?: string[]; failed?: string[] }
  | {
      event: 'cleanPlan'
      tab?: EventTab
      planId: string
      stage: 'items' | 'git' | 'procs'
      planItems?: PlanItem[]
      missing?: number
      git?: PlanGit[]
      procs?: PlanProc[]
      unavailable?: boolean
      timedOut?: boolean
    }
  | { event: 'cleanPlanDone'; tab?: EventTab; planId: string }
  | { event: 'history'; history: HistorySummary }
  | { event: 'error'; message: string }
  | { event: 'host'; tab?: EventTab; host: { arch: 'appleSilicon' | 'other' } }
  | { event: 'app'; tab?: EventTab; app: AppDTO }
  | { event: 'leftovers'; tab?: EventTab; path?: string; leftovers?: Leftover[] }

export type Request =
  | { cmd: 'scan'; kind?: 'caches' | 'projects' | 'toolchains'; root?: string; system?: boolean; excludes?: string[] }
  | { cmd: 'map'; root?: string; excludes?: string[] }
  | { cmd: 'clean'; tab: EventTab; ids: string[]; dryRun?: boolean; excludes?: string[] }
  | { cmd: 'cleanPlan'; tab: EventTab; ids: string[]; planId: string }
  | { cmd: 'trash'; tab?: EventTab; path: string; excludes?: string[] }
  | { cmd: 'cancel'; tab?: EventTab }
  | { cmd: 'apps' }
  | { cmd: 'appLeftovers'; path: string; excludes?: string[] }
  | { cmd: 'uninstall'; tab?: EventTab; paths: string[]; excludes?: string[] }
  | { cmd: 'history' }
  | { cmd: 'historyClear' }

export function parseEvent(line: string): DscanEvent {
  return JSON.parse(line) as DscanEvent
}
