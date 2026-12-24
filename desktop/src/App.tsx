import { useEffect, useMemo, useReducer, useRef, useState } from 'react'
import { reduce, initialState, activeTab, type Tab, type Settings } from './state'
import { toggle, toggleGroup, selectedTotal, defaultSelection } from './lib/selection'
import { staleSelection, hiddenSelectedIds } from './lib/projects'
import { cleanableIds, pruneSelection } from './lib/projectSelection'
import type { ProjectsLayout } from './lib/projects'
import type { SortBy } from './lib/sortItems'
import { resolveTheme } from './lib/theme'
import { applyExcludes, excludeTargetFor, canExclude, ROOT_EXCLUDE_REFUSED } from './lib/exclude'
import { humanBytes } from './lib/format'
import { HeroBar } from './components/HeroBar'
import { CleanConfirmDialog } from './components/CleanConfirmDialog'
import { Group } from './components/Group'
import { Tabs } from './components/Tabs'
import { RescanButton } from './components/RescanButton'
import { ScanLine } from './components/ScanLine'
import { ProjectsView } from './components/ProjectsView'
import { ToolchainsView } from './components/ToolchainsView'
import { MapView } from './components/MapView'
import { AppsView } from './components/AppsView'
import { HistoryView } from './components/HistoryView'
import { RegrowthBanner } from './components/RegrowthBanner'
import { visibleRegrowth } from './lib/history'
import { ScheduleView } from './components/schedule/ScheduleView'
import { UpdateBanner } from './components/UpdateBanner'
import { Modal } from './components/Modal'
import type { UpdateStatus } from './lib/update'
import { SupportButton } from './components/SupportButton'
import { TopBar } from './components/TopBar'
import { Menu } from './components/Menu'
import { AboutModal } from './components/AboutModal'
import { UninstallModal } from './components/UninstallModal'
import { SettingsModal } from './components/SettingsModal'
import type { DscanEvent, Request, Tier, ItemDTO, TreeNode, EventTab } from './lib/protocol'

const KOFI = 'https://ko-fi.com/gor3a'
const CONTACT = 'https://minasameh.com/contact'

declare global {
  interface Window {
    dscan: {
      send: (r: Request) => void
      pickFolder: () => Promise<string | null>
      openExternal: (url: string) => void
      onEvent: (cb: (e: DscanEvent) => void) => () => void
      appInfo: () => Promise<{ version: string; platform: string; isPackaged: boolean }>
      reveal: (p: string) => void
      findNative: (name: string) => Promise<void>
      uninstall: () => Promise<{ ok: boolean; reason?: 'dev' | 'managed' }>
      getSettings: () => Promise<Settings>
      setSettings: (p: Partial<Settings>) => Promise<Settings>
      setSchedule: (opts: {
        cadence: 'off' | 'daily' | 'weekly'
        autoClean: boolean
      }) => Promise<{ ok: boolean; error?: string }>
      update: {
        onStatus: (cb: (s: UpdateStatus) => void) => () => void
        check: () => Promise<void>
        install: () => Promise<void>
        openReleases: () => Promise<void>
      }
      win: {
        minimize: () => void
        maximize: () => void
        close: () => void
        onMaximized: (cb: (max: boolean) => void) => () => void
      }
    }
  }
}

const nowSecs = () => Math.floor(Date.now() / 1000)

// The main process's reason, without Electron's IPC wrapper around it.
const settingsFailure = (what: string, e: unknown) => {
  const why = String((e as Error)?.message ?? e).replace(/^Error invoking remote method '[^']*': (Error: )?/, '')
  // Only a file that cannot be read is the user's to fix. A failed write
  // (disk full) leaves a good file that must not be removed.
  const advice = why.startsWith('Could not read the settings file ')
    ? ' Fix or remove that file, then reopen dscan. Removing it resets your settings, including excluded folders.'
    : ''
  return `${what} ${why}.${advice}`
}

export default function App() {
  const [s, dispatch] = useReducer(reduce, undefined, initialState)
  const projectsRoot = useRef('~')
  const mapRoot = useRef('~')
  const startedCleanup = useRef(false)
  const startedProjects = useRef(false)
  const startedMap = useRef(false)
  const startedToolchains = useRef(false)
  const planSeq = useRef(0)
  // Auto-selection follows incoming items until the user manually toggles.
  const touched = useRef<Record<Tab, boolean>>({ cleanup: false, projects: false, toolchains: false, map: false, apps: false, schedule: false, history: false })
  // Clean up rows the user had unticked, kept across a rescan they did not ask
  // for, so the default selection cannot tick them again.
  const unticked = useRef(new Set<string>())
  const [settingsError, setSettingsError] = useState('')
  // Apart from settingsError: a refused exclude must not hide a failed save.
  const [excludeRefused, setExcludeRefused] = useState(false)
  const [trashTarget, setTrashTarget] = useState<TreeNode | null>(null)

  const [menuOpen, setMenuOpen] = useState(false)
  const [version, setVersion] = useState('')
  const [platform, setPlatform] = useState('')
  const [update, setUpdate] = useState<UpdateStatus>({ state: 'none' })
  const [projectsFilter, setProjectsFilter] = useState('')
  const [settingsLoaded, setSettingsLoaded] = useState(false)

  useEffect(() => window.dscan.onEvent((e) => dispatch({ type: 'event', event: e })), [])

  // Load persisted version/settings once and ask for the history summary.
  useEffect(() => {
    window.dscan.appInfo().then((i) => {
      setVersion(i.version)
      setPlatform(i.platform)
    })
    window.dscan.getSettings().then(
      (set) => {
        if (set.lastProjectRoot) projectsRoot.current = set.lastProjectRoot
        dispatch({ type: 'setSettings', settings: set })
        setSettingsLoaded(true)
      },
      // settingsLoaded stays false: scanning would ignore the excludes, saving
      // would write defaults and the schedule effect would remove the saved job.
      (e) => setSettingsError(settingsFailure('Could not load your settings, so nothing was scanned.', e)),
    )
    // History lives in the engine; it answers with a `history` event and pushes
    // a fresh one after every clean and scan.
    window.dscan.send({ cmd: 'history' })
  }, [])

  // Apply the theme: toggle `dark` on <html> from the setting + OS preference.
  useEffect(() => {
    const mql = window.matchMedia('(prefers-color-scheme: dark)')
    const apply = () => {
      const mode = resolveTheme(s.settings.theme ?? 'system', mql.matches)
      document.documentElement.classList.toggle('dark', mode === 'dark')
    }
    apply()
    mql.addEventListener('change', apply)
    return () => mql.removeEventListener('change', apply)
  }, [s.settings.theme])

  // Subscribe to update status from the main process.
  useEffect(() => window.dscan.update.onStatus(setUpdate), [])

  // On macOS, run the apps scan once on mount to learn the host arch (drives
  // Apps-tab visibility) and pre-populate the list for when the tab is opened.
  useEffect(() => {
    if (platform === 'darwin' && settingsLoaded && !startedApps.current) {
      startedApps.current = true
      scanApps()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [platform, settingsLoaded])

  // (Re)apply the OS scheduled-scan job when the schedule settings change.
  // Not before settings load: the initial 'off' would remove the saved job.
  useEffect(() => {
    if (!settingsLoaded) return
    window.dscan.setSchedule({
      cadence: s.settings.schedule ?? 'off',
      autoClean: s.settings.scheduleAutoClean ?? false,
    })
  }, [settingsLoaded, s.settings.schedule, s.settings.scheduleAutoClean])

  const excludes = useMemo(() => s.settings.excludes ?? [], [s.settings.excludes])
  // Until the excludes are known, regrowth could name an excluded folder.
  const history = useMemo(
    () => (settingsLoaded ? s.history : { ...s.history, regrowth: { bytes: 0 } }),
    [s.history, settingsLoaded],
  )
  const cleanupRegrowth = useMemo(() => visibleRegrowth(history, excludes, 'cleanup'), [history, excludes])

  // Nothing is saved or scanned until the settings are in: the excludes are not
  // known yet, or never will be if they could not be loaded.
  const saveSettings = (partial: Partial<Settings>) => {
    if (!settingsLoaded) return
    window.dscan
      .setSettings(partial)
      .catch((e) => setSettingsError(settingsFailure('Could not save your settings.', e)))
  }

  const scanCleanup = () => {
    if (!settingsLoaded) return
    touched.current.cleanup = false
    dispatch({ type: 'startScan', tab: 'cleanup' })
    window.dscan.send({ cmd: 'scan', kind: 'caches', excludes })
  }
  const scanProjects = (root: string) => {
    if (!settingsLoaded) return // the excludes are not known yet
    touched.current.projects = false
    projectsRoot.current = root
    dispatch({ type: 'startScan', tab: 'projects' })
    window.dscan.send({ cmd: 'scan', kind: 'projects', root: root === '~' ? '' : root, excludes })
  }
  const scanMap = (root: string, ex = excludes) => {
    if (!settingsLoaded) return // the excludes are not known yet
    mapRoot.current = root
    dispatch({ type: 'startScan', tab: 'map' })
    window.dscan.send({ cmd: 'map', root: root === '~' ? '' : root, excludes: ex })
  }
  const scanToolchains = () => {
    if (!settingsLoaded) return
    touched.current.toolchains = false
    dispatch({ type: 'startScan', tab: 'toolchains' })
    window.dscan.send({ cmd: 'scan', kind: 'toolchains', excludes })
  }

  const startedApps = useRef(false)
  const scanApps = () => {
    if (!settingsLoaded) return
    dispatch({ type: 'startScan', tab: 'apps' })
    window.dscan.send({ cmd: 'apps' })
  }

  // Saving from the modal before the settings are in would write the defaults.
  const openSettings = () => {
    if (settingsLoaded) dispatch({ type: 'openModal', modal: 'settings' })
  }

  const showApps = platform === 'darwin' && s.apps.hostAppleSilicon
  // Views with nothing to scan, select or clean: no rescan button, hero or scan line.
  const passive = s.tab === 'schedule' || s.tab === 'history'
  const currentScanning =
    s.tab === 'map'
      ? s.map.scanning
      : s.tab === 'apps'
        ? s.apps.scanning
        : passive
          ? false
          : activeTab(s).scanning
  const reloadCurrent = () => {
    if (s.tab === 'cleanup') {
      unticked.current.clear()
      scanCleanup()
    } else if (s.tab === 'projects') scanProjects(projectsRoot.current)
    else if (s.tab === 'toolchains') scanToolchains()
    else if (s.tab === 'map') scanMap(mapRoot.current)
    else if (s.tab === 'apps') scanApps()
  }
  const stopCurrent = () => {
    window.dscan.send({ cmd: 'cancel', tab: s.tab as EventTab })
    dispatch({ type: 'stopScan' })
  }

  // App keyboard shortcuts. Browser defaults (⌘R reload, devtools, zoom) are
  // disabled in the main process, so ⌘R is free to mean "rescan" here.
  useEffect(() => {
    const tabs: Tab[] = ['cleanup', 'projects', 'toolchains', 'map', ...(showApps ? (['apps'] as Tab[]) : []), 'schedule']
    const onKey = (e: KeyboardEvent) => {
      const mod = e.metaKey || e.ctrlKey
      if (mod && e.key.toLowerCase() === 'r') {
        e.preventDefault()
        reloadCurrent()
      } else if (mod && e.key === ',') {
        e.preventDefault()
        openSettings()
      } else if (mod && /^[1-9]$/.test(e.key)) {
        const target = tabs[Number(e.key) - 1]
        if (target) {
          e.preventDefault()
          dispatch({ type: 'setTab', tab: target })
        }
      } else if (e.key === 'Escape' && currentScanning && s.modal === null) {
        stopCurrent()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s.tab, currentScanning, showApps, s.modal, excludes, settingsLoaded])

  // Scans wait for the settings: one sent earlier would carry no excludes.
  useEffect(() => {
    if (!settingsLoaded || startedCleanup.current) return
    startedCleanup.current = true
    scanCleanup()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [settingsLoaded])

  useEffect(() => {
    if (!settingsLoaded) return
    if (s.tab === 'projects' && !startedProjects.current) {
      startedProjects.current = true
      scanProjects(projectsRoot.current)
    }
    if (s.tab === 'map' && !startedMap.current) {
      startedMap.current = true
      scanMap(s.settings.lastProjectRoot ?? '~')
    }
    if (s.tab === 'toolchains' && !startedToolchains.current) {
      startedToolchains.current = true
      scanToolchains()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s.tab, settingsLoaded])

  const t = activeTab(s)
  const items = useMemo(
    () => applyExcludes(t.items, excludes),
    [t.items, excludes],
  )
  // Dialog markers follow the Projects slice, not the active tab (the dialog is global).
  const hiddenIds = useMemo(
    () =>
      hiddenSelectedIds(
        applyExcludes(s.projects.items, excludes),
        s.projects.selection,
        projectsFilter,
        projectsRoot.current,
      ),
    [s.projects.items, s.projects.selection, excludes, projectsFilter],
  )
  // The plan ids are frozen; an exclude made while it is open would still be
  // deleted. Close the plan on any real change of the excludes array.
  const prevExcludes = useRef(excludes)
  useEffect(() => {
    if (prevExcludes.current === excludes) return
    const removed = prevExcludes.current.some((e) => !excludes.includes(e))
    prevExcludes.current = excludes
    setExcludeRefused(false)
    if (s.cleanPlan) dispatch({ type: 'closePlan' })
    // Cached rows were scanned around the old excludes: without a rescan an
    // unprotected folder stays locked and hidden ones stay missing.
    if (removed) {
      for (const id of defaultSelection(s.cleanup.items)) {
        if (s.cleanup.selection.has(id)) unticked.current.delete(id)
        else if (touched.current.cleanup) unticked.current.add(id)
      }
      scanCleanup()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [excludes])
  const setSelection = (sel: Set<string>) => dispatch({ type: 'setSelection', selection: sel })
  const onToggle = (id: string) => {
    touched.current[s.tab] = true
    setSelection(toggle(t.selection, id, items))
  }
  const onToggleGroup = (tier: Tier) => {
    touched.current[s.tab] = true
    setSelection(toggleGroup(t.selection, items, tier))
  }

  // Bulk selection from ProjectsView (card / select all / none / stale / kind group).
  const onSelect = (sel: Set<string>) => {
    touched.current.projects = true
    setSelection(sel)
  }
  const setProjectsPref = (partial: { projectsView?: ProjectsLayout; projectsSort?: SortBy }) => {
    dispatch({ type: 'setSettings', settings: { ...s.settings, ...partial } })
    saveSettings(partial)
  }

  // Excluded or vanished items must never stay selected: drop their ids whenever
  // the visible items change on the Projects tab. (Does not mark the tab touched.)
  useEffect(() => {
    if (s.tab !== 'projects') return
    const pruned = pruneSelection(t.selection, items)
    if (pruned !== t.selection) setSelection(pruned)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s.tab, items])

  // A row that just became protected loses its selection, so removing the
  // exclude later does not silently bring it back.
  useEffect(() => {
    const locked = items.filter((i) => i.note && t.selection.has(i.id))
    if (locked.length === 0) return
    const next = new Set(t.selection)
    for (const i of locked) next.delete(i.id)
    setSelection(next)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [items, t.selection])

  // Re-derive the default selection as items stream in / the threshold changes,
  // until the user manually toggles this tab.
  useEffect(() => {
    if (s.tab === 'map' || s.tab === 'apps' || passive || touched.current[s.tab] || items.length === 0)
      return
    if (s.tab === 'projects') {
      setSelection(staleSelection(items, nowSecs(), s.settings.staleDays))
      return
    }
    const next = defaultSelection(items)
    if (s.tab === 'cleanup') for (const id of unticked.current) next.delete(id)
    setSelection(next)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s.tab, items.length, s.settings.staleDays])

  // After a trash on the Map tab, re-map the current root.
  useEffect(() => {
    if (s.result && s.tab === 'map') scanMap(mapRoot.current)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [s.result])

  // Non-Projects tabs keep the one-click flow. Projects goes through the plan
  // dialog: openCleanPlan -> CleanConfirmDialog -> confirmProjectsClean.
  const doClean = () => {
    // Only rows still visible: an exclude may have hidden a selected row.
    const ids = cleanableIds(t.selection, items)
    dispatch({ type: 'startClean', ids })
    window.dscan.send({ cmd: 'clean', ids, tab: s.tab as EventTab, excludes })
  }
  const openCleanPlan = () => {
    const ids = cleanableIds(t.selection, items)
    const planId = `plan-${Date.now().toString(36)}-${++planSeq.current}`
    dispatch({ type: 'openPlan', planId, ids })
    window.dscan.send({ cmd: 'cleanPlan', tab: 'projects', ids, planId })
  }
  // Deletes exactly the ids the user was shown (frozen in the plan), not the
  // live selection.
  const confirmProjectsClean = (ids: string[]) => {
    dispatch({ type: 'closePlan' })
    dispatch({ type: 'startClean', ids })
    window.dscan.send({ cmd: 'clean', ids, tab: 'projects', excludes })
  }
  const onChangeFolder = async () => {
    if (!settingsLoaded) return
    const dir = await window.dscan.pickFolder()
    if (dir) {
      scanProjects(dir)
      saveSettings({ lastProjectRoot: dir })
    }
  }
  const onExclude = (item: ItemDTO) => {
    const target = excludeTargetFor(item)
    // A row directly under the disk root has the root as its folder.
    if (!canExclude(target)) return setExcludeRefused(true)
    const next = [...excludes, target]
    dispatch({ type: 'setSettings', settings: { ...s.settings, excludes: next } })
    saveSettings({ excludes: next })
  }
  const onMapExclude = (path: string) => {
    if (!canExclude(path)) return setExcludeRefused(true)
    const next = [...excludes, path]
    dispatch({ type: 'setSettings', settings: { ...s.settings, excludes: next } })
    saveSettings({ excludes: next })
    scanMap(mapRoot.current, next)
  }
  const onMapChangeFolder = async () => {
    if (!settingsLoaded) return
    const dir = await window.dscan.pickFolder()
    if (dir) {
      scanMap(dir)
      saveSettings({ lastProjectRoot: dir })
    }
  }
  const confirmTrash = () => {
    if (trashTarget) window.dscan.send({ cmd: 'trash', path: trashTarget.path, tab: 'map', excludes })
    setTrashTarget(null)
  }

  const onRequestLeftovers = (path: string) => window.dscan.send({ cmd: 'appLeftovers', path, excludes })
  const onUninstallApp = (paths: string[]) => {
    dispatch({ type: 'startClean', ids: [paths[0]] }) // the app bundle's id is its path
    window.dscan.send({ cmd: 'uninstall', paths, tab: 'apps', excludes })
  }

  const closeModal = () => dispatch({ type: 'openModal', modal: null })

  return (
    <div className="flex h-screen flex-col text-ink">
      <TopBar onToggleMenu={() => setMenuOpen((o) => !o)} />
      {menuOpen && (
        <Menu
          onContact={() => {
            setMenuOpen(false)
            window.dscan.openExternal(CONTACT)
          }}
          onSupport={() => {
            setMenuOpen(false)
            window.dscan.openExternal(KOFI)
          }}
          onCheckUpdates={() => {
            setMenuOpen(false)
            window.dscan.update.check()
          }}
          onSettings={() => {
            setMenuOpen(false)
            openSettings()
          }}
          onHistory={() => {
            setMenuOpen(false)
            dispatch({ type: 'setTab', tab: 'history' })
          }}
          onAbout={() => {
            setMenuOpen(false)
            dispatch({ type: 'openModal', modal: 'about' })
          }}
          onUninstall={() => {
            setMenuOpen(false)
            dispatch({ type: 'openModal', modal: 'uninstall' })
          }}
        />
      )}

      <div className="flex items-end justify-between pr-5">
        <Tabs tab={s.tab} onTab={(tab: Tab) => dispatch({ type: 'setTab', tab })} showApps={showApps} />
        <div className="pb-1">
          {!passive && (
            <RescanButton scanning={currentScanning} onReload={reloadCurrent} onStop={stopCurrent} />
          )}
        </div>
      </div>

      {s.tab !== 'map' && s.tab !== 'apps' && !passive && (
        <HeroBar
          reclaimable={selectedTotal(items, t.selection)}
          disk={t.disk}
          onClean={s.tab === 'projects' ? openCleanPlan : doClean}
          busy={!settingsLoaded || s.pendingCleanIds.length > 0 || s.cleanPlan !== null}
        />
      )}
      {s.tab === 'cleanup' && (
        <RegrowthBanner
          bytes={cleanupRegrowth.bytes}
          labels={cleanupRegrowth.items.map((i) => i.label)}
          onDetails={() => dispatch({ type: 'setTab', tab: 'history' })}
        />
      )}
      <ScanLine
        scanning={
          s.tab === 'map' ? s.map.scanning : s.tab === 'apps' || passive ? false : t.scanning
        }
        phase={s.tab === 'map' ? 'map' : t.phase}
        scanned={s.tab === 'map' ? s.map.scanned : t.scanned}
        bytes={s.tab === 'map' ? s.map.bytes : t.bytes}
        currentPath={s.tab === 'map' ? s.map.currentPath : t.currentPath}
        onStop={() => window.dscan.send({ cmd: 'cancel', tab: s.tab as EventTab })}
      />

      {s.tab === 'cleanup' ? (
        <div className="flex-1 overflow-y-auto pb-6">
          {(['SAFE', 'REVIEW', 'KEEP'] as const).map((tier) => (
            <Group
              key={tier}
              tier={tier}
              items={items}
              selection={t.selection}
              onToggle={onToggle}
              onToggleGroup={onToggleGroup}
              onExclude={onExclude}
            />
          ))}
        </div>
      ) : s.tab === 'projects' ? (
        <ProjectsView
          items={items}
          selection={t.selection}
          root={projectsRoot.current}
          nowSecs={nowSecs()}
          staleDays={s.settings.staleDays}
          view={s.settings.projectsView ?? 'project'}
          sort={s.settings.projectsSort ?? 'size'}
          filter={projectsFilter}
          onToggle={onToggle}
          onSelect={onSelect}
          onViewChange={(v) => setProjectsPref({ projectsView: v })}
          onSortChange={(by) => setProjectsPref({ projectsSort: by })}
          onChangeFolder={onChangeFolder}
          onFilterChange={setProjectsFilter}
          onExclude={onExclude}
        />
      ) : s.tab === 'map' ? (
        <MapView
          tree={s.map.tree}
          scanning={s.map.scanning}
          scanned={s.map.scanned}
          bytes={s.map.bytes}
          currentPath={s.map.currentPath}
          root={mapRoot.current}
          onChangeFolder={onMapChangeFolder}
          onReveal={(p) => window.dscan.reveal(p)}
          onExclude={onMapExclude}
          excludes={excludes}
          onTrash={(node) => setTrashTarget(node)}
        />
      ) : s.tab === 'apps' ? (
        <AppsView
          apps={s.apps.apps}
          scanning={s.apps.scanning}
          leftovers={s.apps.leftovers}
          onReveal={(p) => window.dscan.reveal(p)}
          onFindNative={(name) => window.dscan.findNative(name)}
          onRequestLeftovers={onRequestLeftovers}
          onUninstall={onUninstallApp}
        />
      ) : s.tab === 'toolchains' ? (
        <ToolchainsView items={items} selection={t.selection} onToggle={onToggle} />
      ) : s.tab === 'history' ? (
        <HistoryView
          history={history}
          excludes={excludes}
          onReveal={(p) => window.dscan.reveal(p)}
          onClear={() => window.dscan.send({ cmd: 'historyClear' })}
        />
      ) : (
        <ScheduleView />
      )}

      {settingsError && (
        <div role="alert" className="break-words border-t border-line bg-surface px-5 py-2 text-[12.5px] text-review">
          {settingsError}
        </div>
      )}
      {excludeRefused && (
        <div role="alert" className="break-words border-t border-line bg-surface px-5 py-2 text-[12.5px] text-review">
          {ROOT_EXCLUDE_REFUSED}
        </div>
      )}

      {s.result && (
        <div className="flex items-center gap-3 border-t border-line bg-surface px-5 py-2 text-[12.5px] text-safe">
          <span>
            Reclaimed {humanBytes(s.result.freed + s.result.trashed)}
            {s.result.errors.length > 0 && ` · ${s.result.errors.length} skipped: ${s.result.errors[0]}`}
          </span>
          <span className="text-ink-soft">— enjoying dscan?</span>
          <span className="ml-auto">
            <SupportButton onClick={() => window.dscan.openExternal(KOFI)} />
          </span>
        </div>
      )}

      <UpdateBanner
        status={update}
        platform={platform}
        onInstall={() => window.dscan.update.install()}
        onDownload={() => window.dscan.update.openReleases()}
      />

      <footer className="flex items-center border-t border-line bg-surface px-5 py-1.5 text-[11.5px] text-ink-soft">
        <span className="font-display text-[13px] text-ink">dscan</span>
        <button
          onClick={() => dispatch({ type: 'setTab', tab: 'history' })}
          className="ml-auto hover:text-ink"
        >
          {s.history.cleans > 0
            ? `${humanBytes(s.history.freed + s.history.trashed)} freed all time · History`
            : 'History'}
        </button>
      </footer>

      {s.modal === 'about' && (
        <AboutModal
          version={version}
          reclaimedAllTime={s.history.freed + s.history.trashed}
          cleans={s.history.cleans}
          onClose={closeModal}
          onContact={() => window.dscan.openExternal(CONTACT)}
          onSupport={() => window.dscan.openExternal(KOFI)}
        />
      )}
      {s.modal === 'settings' && (
        <SettingsModal
          settings={s.settings}
          onChange={(set: Settings) => {
            dispatch({ type: 'setSettings', settings: set })
            saveSettings(set)
          }}
          onClose={closeModal}
        />
      )}
      {s.modal === 'uninstall' && <UninstallModal onClose={closeModal} />}

      {s.cleanPlan && (
        <CleanConfirmDialog
          key={s.cleanPlan.planId}
          plan={s.cleanPlan}
          hiddenIds={hiddenIds}
          onCancel={() => dispatch({ type: 'closePlan' })}
          onConfirm={confirmProjectsClean}
        />
      )}
      {trashTarget && (
        <Modal onClose={() => setTrashTarget(null)}>
          <h2 className="font-display text-xl text-ink">Move to Trash?</h2>
          <p className="mt-2 text-[13px] text-ink-soft">
            <span className="font-mono">{trashTarget.path}</span> ({humanBytes(trashTarget.bytes)}) will be
            moved to the Trash. You can restore it from there.
          </p>
          <div className="mt-5 flex gap-2">
            <button
              onClick={() => setTrashTarget(null)}
              className="flex-1 rounded-xl border border-line px-4 py-2.5 font-semibold text-ink"
            >
              Cancel
            </button>
            <button
              onClick={confirmTrash}
              className="flex-1 rounded-xl bg-[#b91c1c] px-4 py-2.5 font-semibold text-white"
            >
              Move to Trash
            </button>
          </div>
        </Modal>
      )}
    </div>
  )
}
