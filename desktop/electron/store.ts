import { readFileSync, writeFileSync, renameSync, existsSync, lstatSync } from 'node:fs'
import { join } from 'node:path'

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
export interface HistoryEntry {
  at: number
  freed: number
  trashed: number
  items: number
  tab: 'cleanup' | 'projects'
}

const DEFAULT_SETTINGS: Settings = {
  staleDays: 30,
  theme: 'system',
  excludes: [],
  schedule: 'off',
  scheduleAutoClean: false,
  projectsView: 'project',
  projectsSort: 'size',
}

// parseSettings checks only the fields where a wrong shape is dangerous or
// crashes: excludes (what must not be deleted), schedule and scheduleAutoClean
// (install an unattended job), lastProjectRoot (the UI calls string methods).
function parseSettings(text: string): Partial<Settings> {
  const v: unknown = JSON.parse(text)
  if (typeof v !== 'object' || v === null || Array.isArray(v)) throw new Error('not a JSON object')
  const { excludes, schedule, scheduleAutoClean, lastProjectRoot } = v as Record<string, unknown>
  if (excludes !== undefined && !(Array.isArray(excludes) && excludes.every((e) => typeof e === 'string')))
    throw new Error('"excludes" must be a list of folder paths')
  if (schedule !== undefined && !['off', 'daily', 'weekly'].includes(schedule as string))
    throw new Error('"schedule" must be "off", "daily" or "weekly"')
  if (scheduleAutoClean !== undefined && typeof scheduleAutoClean !== 'boolean')
    throw new Error('"scheduleAutoClean" must be true or false')
  if (lastProjectRoot != null && typeof lastProjectRoot !== 'string')
    throw new Error('"lastProjectRoot" must be a folder path')
  return v as Partial<Settings>
}

// Store reads/writes typed JSON files under a base directory (the app's
// userData in production, a temp dir in tests).
export class Store {
  constructor(private base: string) {}

  // Defaults are for a first run only. A file that is there but unusable
  // throws: defaults would drop the excludes, and the next write would replace
  // the file with them.
  getSettings(): Settings {
    const p = join(this.base, 'settings.json')
    try {
      return { ...DEFAULT_SETTINGS, ...parseSettings(readFileSync(p, 'utf8')) }
    } catch (e) {
      // A link to a missing target also reads as ENOENT, so look at the link.
      if ((e as NodeJS.ErrnoException).code === 'ENOENT' && !lstatSync(p, { throwIfNoEntry: false }))
        return { ...DEFAULT_SETTINGS }
      throw new Error(`Could not read the settings file ${p}: ${(e as Error).message}`)
    }
  }

  setSettings(partial: Partial<Settings>): Settings {
    const next = { ...this.getSettings(), ...partial }
    this.write('settings.json', next)
    return next
  }

  getHistory(): HistoryEntry[] {
    const p = join(this.base, 'history.json')
    if (!existsSync(p)) return []
    try {
      return JSON.parse(readFileSync(p, 'utf8')) as HistoryEntry[]
    } catch {
      return []
    }
  }

  addHistory(entry: HistoryEntry): void {
    this.write('history.json', [...this.getHistory(), entry])
  }

  private write(file: string, obj: unknown): void {
    const p = join(this.base, file)
    const tmp = p + '.tmp'
    writeFileSync(tmp, JSON.stringify(obj, null, 2))
    renameSync(tmp, p)
  }
}
