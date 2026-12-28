import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, act, waitFor } from '@testing-library/react'
import App from './App'
import { mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { Store } from '../electron/store'
import type { DscanEvent, ItemDTO } from './lib/protocol'

const NOW = Math.floor(Date.now() / 1000)
// Recent mtime: the stale auto-selection stays empty, so any selection seen at
// clean time came from the user's explicit bulk select (touched must hold).
const art = (project: string, bytes: number): ItemDTO => ({
  id: `${project}/node_modules`,
  path: `${project}/node_modules`,
  label: project.slice(project.lastIndexOf('/') + 1),
  bytes,
  category: 'Projects',
  tier: 'SAFE',
  method: 'remove',
  source: 'heuristic',
  selectable: true,
  modified: NOW,
  kind: 'node_modules',
  project,
})

let emit: (e: DscanEvent) => void
const send = vi.fn()

beforeEach(() => {
  send.mockClear()
  window.matchMedia = ((q: string) => ({
    matches: false,
    media: q,
    addEventListener: () => {},
    removeEventListener: () => {},
  })) as unknown as typeof window.matchMedia
  window.dscan = {
    send,
    onEvent: (cb: (e: DscanEvent) => void) => {
      emit = cb
      return () => {}
    },
    appInfo: () => Promise.resolve({ version: '0', platform: 'linux', isPackaged: false }),
    getSettings: () => Promise.resolve({ staleDays: 30 }),
    setSettings: vi.fn(() => Promise.resolve({ staleDays: 30 })),
    setSchedule: () => Promise.resolve({ ok: true }),
    update: { onStatus: () => () => {} },
    reveal: vi.fn(),
    win: { onMaximized: () => () => {}, minimize: vi.fn(), maximize: vi.fn(), close: vi.fn() },
  } as unknown as typeof window.dscan
})

async function openProjects() {
  render(<App />)
  await act(async () => {})
  fireEvent.click(screen.getByRole('button', { name: 'Projects' }))
}

const planOf = (a: ItemDTO) => ({ id: a.id, path: a.path, bytes: a.bytes, project: a.project as string })

// Streams the engine's plan reply for the cleanPlan request already sent.
function answerPlan(items: ItemDTO[], missing = 0) {
  const req = send.mock.calls.find((c) => c[0].cmd === 'cleanPlan')![0]
  act(() => {
    emit({ event: 'cleanPlan', tab: 'projects', planId: req.planId, stage: 'items', planItems: items.map(planOf), missing })
    emit({ event: 'cleanPlanDone', tab: 'projects', planId: req.planId })
  })
  return req
}

describe('App projects clean path', () => {
  it('opens the confirm dialog instead of cleaning, then cleans only the plan ids', async () => {
    await openProjects()
    const a = art('/r/a', 500)
    const b = art('/r/b', 100)
    act(() => {
      emit({ event: 'item', tab: 'projects', item: a })
      emit({ event: 'item', tab: 'projects', item: b })
    })

    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    // Exclude project a (first card, largest): prune must drop its id.
    fireEvent.click(screen.getAllByLabelText(/^Exclude from scans/)[0])
    await waitFor(() => expect(screen.queryByText('a')).not.toBeInTheDocument())

    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))

    // Free up asks for a plan; it must NOT delete yet.
    expect(send).toHaveBeenCalledTimes(1)
    expect(send.mock.calls[0][0]).toMatchObject({ cmd: 'cleanPlan', tab: 'projects', ids: [b.id] })
    expect(send.mock.calls.some((c) => c[0].cmd === 'clean')).toBe(false)

    answerPlan([b])
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Delete permanently/ }))

    expect(send).toHaveBeenCalledTimes(1)
    expect(send.mock.calls[0][0]).toMatchObject({ cmd: 'clean', tab: 'projects', ids: [b.id] })
    expect(send.mock.calls[0][0]).not.toHaveProperty('killLockers')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('Cancel sends no clean and closes the dialog', async () => {
    await openProjects()
    const a = art('/r/a', 500)
    act(() => emit({ event: 'item', tab: 'projects', item: a }))
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    answerPlan([a])
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(send).not.toHaveBeenCalled()
  })

  it('Confirm sends the plan ids, not the live selection, when they differ', async () => {
    await openProjects()
    const a = art('/r/a', 500)
    const c = art('/r/c', 300)
    act(() => {
      emit({ event: 'item', tab: 'projects', item: a })
      emit({ event: 'item', tab: 'projects', item: c })
    })
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    expect(send.mock.calls[0][0]).toMatchObject({ cmd: 'cleanPlan', ids: expect.arrayContaining([a.id, c.id]) })
    // engine drops c from the plan (missing: 1); selection still holds a and c
    answerPlan([a], 1)
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Delete permanently/ }))
    expect(send).toHaveBeenCalledTimes(1)
    const msg = send.mock.calls[0][0]
    expect(msg).toMatchObject({ cmd: 'clean', tab: 'projects' })
    expect(msg).not.toHaveProperty('killLockers')
    expect(msg.ids).toEqual([a.id])
    expect(msg.ids).not.toContain(c.id)
  })

  it('confirms only the plan ids even if the live selection grows while the dialog is open', async () => {
    await openProjects()
    const a = art('/r/a', 500)
    act(() => emit({ event: 'item', tab: 'projects', item: a }))
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    answerPlan([a])
    // a new project streams in and is selected while the dialog is open
    const late = art('/r/late', 900)
    act(() => emit({ event: 'item', tab: 'projects', item: late }))
    fireEvent.click(screen.getByRole('button', { name: 'Select all', hidden: true }))
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Delete permanently/ }))
    expect(send).toHaveBeenCalledTimes(1)
    expect(send.mock.calls[0][0].ids).toEqual([a.id])
    expect(send.mock.calls[0][0].ids).not.toContain(late.id)
  })

  it('lifted filter drives hiddenIds: dialog marks the selected project the filter hides', async () => {
    await openProjects()
    const alpha = art('/r/alpha', 500)
    const beta = art('/r/beta', 300)
    act(() => {
      emit({ event: 'item', tab: 'projects', item: alpha })
      emit({ event: 'item', tab: 'projects', item: beta })
    })
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    fireEvent.change(screen.getByLabelText('Search projects'), { target: { value: 'beta' } })
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    // the plan covers the whole selection, hidden project included
    expect(send.mock.calls.find((c) => c[0].cmd === 'cleanPlan')![0].ids).toEqual(
      expect.arrayContaining([alpha.id, beta.id]),
    )
    answerPlan([alpha, beta])
    expect(screen.getByText('1 hidden by filter')).toBeInTheDocument()
  })

  it('hidden markers survive switching tabs while the dialog is open', async () => {
    await openProjects()
    const alpha = art('/r/alpha', 500)
    const beta = art('/r/beta', 300)
    act(() => {
      emit({ event: 'item', tab: 'projects', item: alpha })
      emit({ event: 'item', tab: 'projects', item: beta })
    })
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    fireEvent.change(screen.getByLabelText('Search projects'), { target: { value: 'beta' } })
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    answerPlan([alpha, beta])
    fireEvent.keyDown(window, { key: '1', ctrlKey: true })
    expect(screen.getByText('1 hidden by filter')).toBeInTheDocument()
  })

  it('closes the plan without cleaning when excludes change while it is open', async () => {
    await openProjects()
    const a = art('/r/a', 500)
    const b = art('/r/b', 100)
    act(() => {
      emit({ event: 'item', tab: 'projects', item: a })
      emit({ event: 'item', tab: 'projects', item: b })
    })
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    answerPlan([a, b])
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    send.mockClear()
    // keyboard can reach Exclude behind the overlay; jsdom click ignores it
    fireEvent.click(screen.getAllByLabelText(/^Exclude from scans/)[0])
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(send.mock.calls.some((c) => c[0].cmd === 'clean')).toBe(false)
  })

  it('disables Free up while a plan is open or a clean is pending', async () => {
    await openProjects()
    const a = art('/r/a', 500)
    act(() => emit({ event: 'item', tab: 'projects', item: a }))
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    expect(screen.getByRole('button', { name: /Free up/ })).toBeDisabled()
    answerPlan([a])
    fireEvent.click(screen.getByRole('button', { name: /Delete permanently/ }))
    // dialog closed, clean in flight (no cleanResult yet)
    expect(screen.getByRole('button', { name: /Free up/ })).toBeDisabled()
    act(() => emit({ event: 'cleanResult', tab: 'projects', freed: 500 }))
  })

  it('still confirms exactly the plan ids when the plan carries git and process warnings', async () => {
    await openProjects()
    const a = art('/r/a', 500)
    act(() => emit({ event: 'item', tab: 'projects', item: a }))
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    const req = send.mock.calls.find((c) => c[0].cmd === 'cleanPlan')![0]
    act(() => {
      emit({ event: 'cleanPlan', tab: 'projects', planId: req.planId, stage: 'items', planItems: [planOf(a)], missing: 0 })
      emit({ event: 'cleanPlan', tab: 'projects', planId: req.planId, stage: 'git', git: [{ project: '/r/a', state: 'dirty' }] })
      emit({
        event: 'cleanPlan',
        tab: 'projects',
        planId: req.planId,
        stage: 'procs',
        procs: [{ pid: 7, name: 'node', fd: 'cwd', itemId: a.id }],
      })
      emit({ event: 'cleanPlanDone', tab: 'projects', planId: req.planId })
    })

    expect(screen.getByText('1 project has uncommitted changes')).toBeInTheDocument()
    expect(screen.getByText('1 process is using these files')).toBeInTheDocument()

    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Delete permanently/ }))
    expect(send).toHaveBeenCalledTimes(1)
    const msg = send.mock.calls[0][0]
    expect(msg.ids).toEqual([a.id])
    expect(msg).not.toHaveProperty('killLockers')
  })
})

describe('App schedule apply', () => {
  const setup = (saved: Record<string, unknown>) => {
    const setSchedule = vi.fn((_o: { cadence: string; autoClean: boolean }) => Promise.resolve({ ok: true }))
    let resolve!: (v: unknown) => void
    const pending = new Promise((r) => (resolve = r))
    Object.assign(window.dscan, { setSchedule, getSettings: () => pending })
    return { setSchedule, load: () => act(async () => resolve(saved)) }
  }

  it('does not touch the job before settings load, then applies the saved cadence', async () => {
    const { setSchedule, load } = setup({ staleDays: 30, schedule: 'daily', scheduleAutoClean: true })
    render(<App />)
    await act(async () => {})
    expect(setSchedule).not.toHaveBeenCalled()
    await load()
    expect(setSchedule).toHaveBeenCalledWith({ cadence: 'daily', autoClean: true })
    expect(setSchedule.mock.calls.some((c) => c[0].cadence === 'off')).toBe(false)
  })

  it('applies off after load when saved off', async () => {
    const { setSchedule, load } = setup({ staleDays: 30 })
    render(<App />)
    await act(async () => {})
    expect(setSchedule).not.toHaveBeenCalled()
    await load()
    expect(setSchedule).toHaveBeenCalledWith({ cadence: 'off', autoClean: false })
  })
})

describe('App cleanup clean path with excludes', () => {
  const cat = (path: string, label: string): ItemDTO => ({
    id: path,
    path,
    label,
    bytes: 1000,
    category: 'Caches',
    tier: 'SAFE',
    method: 'remove',
    source: 'catalog',
    selectable: true,
  })

  it('never sends a still-selected row that an exclude beneath it hid', async () => {
    render(<App />)
    await act(async () => {})
    const a = cat('/h/.npm', 'npm cache')
    const b = cat('/h/.pip', 'pip cache')
    const keep = cat('/h/.npm/keep', 'keep dir')
    act(() => {
      emit({ event: 'item', tab: 'cleanup', item: a })
      emit({ event: 'item', tab: 'cleanup', item: b })
      emit({ event: 'item', tab: 'cleanup', item: keep })
    })
    // Touch the tab: toggle pip off and on so the selection is user-owned.
    fireEvent.click(screen.getByText('pip cache'))
    fireEvent.click(screen.getByText('pip cache'))
    // Exclude a folder inside the selected npm row.
    const row = screen.getByText('keep dir').closest('.group') as HTMLElement
    fireEvent.click(row.querySelector('[aria-label="Exclude from scans"]') as HTMLElement)
    await waitFor(() => expect(screen.queryByText('npm cache')).not.toBeInTheDocument())

    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    const req = send.mock.calls.find((c) => c[0].cmd === 'clean')![0]
    expect(req.ids).toEqual(['/h/.pip'])
  })

  const large: ItemDTO = {
    ...cat('/h/Documents', '/h/Documents'),
    bytes: 5000,
    category: 'Large files',
    tier: 'REVIEW',
    method: 'trash',
    source: 'heuristic',
  }

  it('keeps a selected large-folder row visible but protected once an exclude lands beneath it', async () => {
    render(<App />)
    await act(async () => {})
    act(() => {
      emit({ event: 'item', tab: 'cleanup', item: large })
      emit({ event: 'item', tab: 'cleanup', item: cat('/h/.pip', 'pip cache') })
      emit({ event: 'item', tab: 'cleanup', item: cat('/h/Documents/work', 'work dir') })
    })
    fireEvent.click(screen.getByText('/h/Documents'))
    // Exclude the folder inside it, then drop that row's own selection from view.
    const inner = screen.getByText('work dir').closest('.group') as HTMLElement
    fireEvent.click(inner.querySelector('[aria-label="Exclude from scans"]') as HTMLElement)
    await waitFor(() => expect(screen.queryByText('work dir')).not.toBeInTheDocument())

    // Visible without expanding anything, locked, and says why.
    const row = screen.getByText('/h/Documents').closest('.group') as HTMLElement
    expect(row).toHaveTextContent('Contains a folder you excluded')
    expect(row.querySelector('[aria-label="protected"]')).not.toBeNull()
    expect(row.querySelector('[role="checkbox"]')).toBeNull()
    fireEvent.click(screen.getByText('/h/Documents'))

    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    const req = send.mock.calls.find((c) => c[0].cmd === 'clean')![0]
    expect(req.ids).toEqual(['/h/.pip'])
  })

  it('shows a scanned protected row with its reason and keeps it out of the clean ids', async () => {
    window.dscan.getSettings = () =>
      Promise.resolve({ staleDays: 30, excludes: ['/h/Documents/work'] }) as ReturnType<
        typeof window.dscan.getSettings
      >
    render(<App />)
    await act(async () => {})
    act(() => {
      emit({ event: 'item', tab: 'cleanup', item: { ...large, tier: 'KEEP', selectable: false } })
      emit({ event: 'item', tab: 'cleanup', item: cat('/h/.pip', 'pip cache') })
    })
    const row = screen.getByText('/h/Documents').closest('.group') as HTMLElement
    expect(row).toHaveTextContent('Contains a folder you excluded')

    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    const req = send.mock.calls.find((c) => c[0].cmd === 'clean')![0]
    expect(req.ids).toEqual(['/h/.pip'])
  })
})

describe('App scans and excludes', () => {
  const scans = () => send.mock.calls.map((c) => c[0]).filter((r) => r.cmd === 'scan')

  it('waits for settings before the first scan, so it carries the excludes', async () => {
    let resolve: (v: unknown) => void = () => {}
    const pending = new Promise((r) => (resolve = r))
    Object.assign(window.dscan, { getSettings: () => pending })
    render(<App />)
    await act(async () => {})
    fireEvent.click(screen.getByRole('button', { name: 'Projects' }))
    expect(scans()).toEqual([])

    await act(async () => resolve({ staleDays: 30, excludes: ['/h/keep'] }))
    expect(scans().map((r) => [r.kind, r.excludes])).toEqual([
      ['caches', ['/h/keep']],
      ['projects', ['/h/keep']],
    ])
  })

  it('rescans cleanup once when an exclude is removed', async () => {
    Object.assign(window.dscan, {
      getSettings: () => Promise.resolve({ staleDays: 30, excludes: ['/h/keep', '/h/other'] }),
    })
    render(<App />)
    await act(async () => {})
    send.mockClear()

    fireEvent.keyDown(window, { key: ',', metaKey: true })
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove' })[0])
    expect(scans()).toEqual([{ cmd: 'scan', kind: 'caches', excludes: ['/h/other'] }])
  })

  const safe = (path: string): ItemDTO => ({
    id: path,
    path,
    label: path,
    bytes: 1000,
    category: 'Caches',
    tier: 'SAFE',
    method: 'remove',
    source: 'catalog',
    selectable: true,
  })
  const stream = (...paths: string[]) =>
    act(() => {
      for (const p of paths) emit({ event: 'item', tab: 'cleanup', item: safe(p) })
      emit({ event: 'scanDone', tab: 'cleanup' })
    })
  const cleanIds = () => {
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    return send.mock.calls.find((c) => c[0].cmd === 'clean')![0].ids
  }
  const withExcludes = (excludes: string[]) =>
    Object.assign(window.dscan, { getSettings: () => Promise.resolve({ staleDays: 30, excludes }) })

  it('keeps an unticked row unticked across the rescans caused by removing excludes', async () => {
    withExcludes(['/h/keep', '/h/other'])
    render(<App />)
    await act(async () => {})
    stream('/h/.npm', '/h/.pip')
    fireEvent.click(screen.getByText('/h/.npm'))

    fireEvent.keyDown(window, { key: ',', metaKey: true })
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove' })[0])
    // A second removal lands while the first rescan has streamed nothing yet.
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove' })[0])
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    stream('/h/.npm', '/h/.pip', '/h/new')

    expect(cleanIds()).toEqual(['/h/.pip', '/h/new'])
  })

  it('applies the normal default again on an explicit reload', async () => {
    withExcludes(['/h/keep'])
    render(<App />)
    await act(async () => {})
    stream('/h/.npm', '/h/.pip')
    fireEvent.click(screen.getByText('/h/.npm'))
    fireEvent.keyDown(window, { key: ',', metaKey: true })
    fireEvent.click(screen.getByRole('button', { name: 'Remove' }))
    fireEvent.click(screen.getByRole('button', { name: 'Done' }))
    stream('/h/.npm', '/h/.pip')

    fireEvent.keyDown(window, { key: 'r', metaKey: true })
    stream('/h/.npm', '/h/.pip')
    expect(cleanIds()).toEqual(['/h/.npm', '/h/.pip'])
  })

  it('sends no scan when an exclude is added, and Cmd+R then sends the current excludes', async () => {
    withExcludes(['/h/keep'])
    render(<App />)
    await act(async () => {})
    stream('/h/.npm')
    send.mockClear()

    fireEvent.click(screen.getByRole('button', { name: 'Exclude from scans' }))
    expect(scans()).toEqual([])

    fireEvent.keyDown(window, { key: 'r', metaKey: true })
    expect(scans()).toEqual([{ cmd: 'scan', kind: 'caches', excludes: ['/h/keep', '/h/.npm'] }])
  })

  const sent = (cmd: string) => send.mock.calls.map((c) => c[0]).filter((r) => r.cmd === cmd)
  const mapTree = () =>
    act(() => {
      emit({
        event: 'tree',
        tab: 'map',
        path: '/h',
        node: { name: 'h', path: '/h', bytes: 100, dir: true, children: [{ name: 'f', path: '/h/f', bytes: 100, dir: false }] },
      })
    })
  const openMapTile = async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Map' }))
    mapTree()
    fireEvent.click(screen.getByTitle(/^\/h\/f/))
  }

  it('rescans the map with the folder that was just excluded', async () => {
    withExcludes(['/h/keep'])
    render(<App />)
    await act(async () => {})
    await openMapTile()
    send.mockClear()

    fireEvent.click(screen.getByRole('button', { name: 'Exclude' }))
    expect(sent('map').map((r) => r.excludes)).toEqual([['/h/keep', '/h/f']])
  })

  it('sends the current excludes with clean, trash and the toolchains scan', async () => {
    withExcludes(['/h/keep'])
    render(<App />)
    await act(async () => {})
    stream('/h/.npm')
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Toolchains' }))
    await openMapTile()
    fireEvent.click(screen.getByRole('button', { name: /Move to Trash/ }))
    fireEvent.click(screen.getAllByRole('button', { name: /Move to Trash/ }).at(-1)!)

    expect(sent('clean').map((r) => r.excludes)).toEqual([['/h/keep']])
    expect(sent('trash').map((r) => r.excludes)).toEqual([['/h/keep']])
    expect(sent('scan').find((r) => r.kind === 'toolchains').excludes).toEqual(['/h/keep'])
  })

  it('says why a row was not removed', async () => {
    render(<App />)
    await act(async () => {})
    stream('/h/.npm')
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    act(() => {
      emit({ event: 'cleanResult', tab: 'cleanup', errors: ['npm: in an excluded folder'], failed: ['/h/.npm'] })
    })
    expect(screen.getByText(/npm: in an excluded folder/)).toBeInTheDocument()
  })

  it('sends the current excludes with the projects clean', async () => {
    withExcludes(['/h/keep'])
    await openProjects()
    const a = art('/r/a', 500)
    act(() => emit({ event: 'item', tab: 'projects', item: a }))
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    answerPlan([a])
    fireEvent.click(screen.getByRole('button', { name: /Delete permanently/ }))
    expect(sent('clean').map((r) => r.excludes)).toEqual([['/h/keep']])
  })

  it('sends the current excludes with the leftovers and uninstall requests', async () => {
    Object.assign(window.dscan, {
      appInfo: () => Promise.resolve({ version: '0', platform: 'darwin', isPackaged: false }),
    })
    withExcludes(['/h/keep'])
    render(<App />)
    await act(async () => {})
    act(() => {
      emit({ event: 'host', tab: 'apps', host: { arch: 'appleSilicon' } })
    })
    fireEvent.click(screen.getByRole('button', { name: 'Apps' }))
    act(() => {
      emit({ event: 'app', tab: 'apps', app: { id: '/A.app', name: 'A', bundleId: 'com.a', path: '/A.app', bytes: 10, arch: 'intel' } })
    })
    fireEvent.click(screen.getByTitle('Uninstall'))
    fireEvent.click(screen.getByRole('button', { name: 'Move to Trash' }))
    expect(sent('appLeftovers').map((r) => r.excludes)).toEqual([['/h/keep']])
    expect(sent('uninstall').map((r) => r.excludes)).toEqual([['/h/keep']])
  })

  it('shows a settings load failure and neither scans nor touches the schedule', async () => {
    const setSchedule = vi.fn(() => Promise.resolve({ ok: true }))
    Object.assign(window.dscan, { setSchedule, getSettings: () => Promise.reject(new Error('ipc')) })
    render(<App />)
    await act(async () => {})
    fireEvent.keyDown(window, { key: 'r', metaKey: true })

    expect(screen.getByRole('alert')).toHaveTextContent('Could not load your settings')
    expect(scans()).toEqual([])
    expect(setSchedule).not.toHaveBeenCalled()
  })
})

describe('App history', () => {
  it('asks the engine for history on mount and shows its totals in About', async () => {
    render(<App />)
    await act(async () => {})
    expect(send.mock.calls.filter((c) => c[0].cmd === 'history')).toHaveLength(1)

    act(() =>
      emit({
        event: 'history',
        history: { freed: 3 * 1024 ** 3, trashed: 1024 ** 3, cleans: 2, months: [], regrowth: { bytes: 0 } },
      }),
    )
    fireEvent.click(screen.getByLabelText('Menu'))
    fireEvent.click(screen.getByText('About'))
    expect(screen.getByText('4.0 GB')).toBeInTheDocument()
    expect(screen.getByText(/across 2 cleans/)).toBeInTheDocument()
  })

  it('opens History from the footer and from the menu, and a tab leaves it', async () => {
    render(<App />)
    await act(async () => {})
    expect(screen.getByRole('button', { name: 'History' })).toBeInTheDocument() // no cleans yet: plain link
    act(() =>
      emit({
        event: 'history',
        history: {
          freed: 3 * 1024 ** 3,
          trashed: 0,
          cleans: 1,
          months: [],
          recent: [{ at: NOW, source: 'scheduled', tab: 'cleanup', freed: 3 * 1024 ** 3, trashed: 0, count: 14 }],
          regrowth: { bytes: 0 },
        },
      }),
    )
    fireEvent.click(screen.getByRole('button', { name: '3.0 GB freed all time · History' }))
    expect(screen.getByRole('region', { name: 'History' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Free up/ })).not.toBeInTheDocument() // no hero bar here

    fireEvent.click(screen.getByRole('button', { name: 'Projects' }))
    expect(screen.queryByRole('region', { name: 'History' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByLabelText('Menu'))
    fireEvent.click(screen.getByText('History'))
    expect(screen.getByRole('region', { name: 'History' })).toBeInTheDocument()

    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: 'Clear history…' }))
    fireEvent.click(screen.getByRole('button', { name: 'Clear history' }))
    expect(send).toHaveBeenCalledTimes(1)
    expect(send.mock.calls[0][0]).toEqual({ cmd: 'historyClear' })
  })

  const openHistory = () => fireEvent.click(screen.getByRole('button', { name: 'History' }))

  it('owns no scan: Escape and Cmd+R send nothing and the Clean up scan keeps running', async () => {
    render(<App />)
    await act(async () => {}) // the mount scan of Clean up is in flight
    openHistory()
    expect(screen.queryByRole('button', { name: /Stop/ })).not.toBeInTheDocument() // button and scan line
    expect(screen.queryByRole('button', { name: /Reload/ })).not.toBeInTheDocument()
    expect(screen.queryByText(/Scanning/)).not.toBeInTheDocument()

    send.mockClear()
    fireEvent.keyDown(window, { key: 'Escape' })
    fireEvent.keyDown(window, { key: 'r', metaKey: true })
    expect(send).not.toHaveBeenCalled()

    fireEvent.keyDown(window, { key: '1', metaKey: true })
    expect(screen.queryByRole('region', { name: 'History' })).not.toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: /Stop/ })).not.toHaveLength(0)
  })

  it('keeps the Clean up selection across a visit', async () => {
    render(<App />)
    await act(async () => {})
    const row = (path: string): ItemDTO => ({
      ...art(path, 1000),
      id: path,
      path,
      label: path,
      category: 'Caches',
      source: 'catalog',
      kind: undefined,
      project: undefined,
    })
    act(() => {
      emit({ event: 'item', tab: 'cleanup', item: row('/h/.npm') })
      emit({ event: 'item', tab: 'cleanup', item: row('/h/.pip') })
    })
    fireEvent.click(screen.getByText('/h/.npm'))
    openHistory()
    fireEvent.click(screen.getByRole('button', { name: 'Clean up' }))
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    expect(send.mock.calls[0][0].ids).toEqual(['/h/.pip'])
  })

  it('cancelling Clear history sends nothing, and excluded regrowth stays hidden', async () => {
    window.dscan.getSettings = () =>
      Promise.resolve({ staleDays: 30, excludes: ['/skip'] }) as ReturnType<typeof window.dscan.getSettings>
    render(<App />)
    await act(async () => {})
    act(() =>
      emit({
        event: 'history',
        history: {
          freed: 1,
          trashed: 0,
          cleans: 1,
          months: [],
          regrowth: {
            bytes: 2,
            items: [
              { path: '/h/.npm', label: 'npm cache', kind: 'cleanup', cleanedAt: NOW, cleanedBytes: 1, bytes: 1 },
              { path: '/skip/a', label: 'skipped row', kind: 'cleanup', cleanedAt: NOW, cleanedBytes: 1, bytes: 1 },
            ],
          },
        },
      }),
    )
    fireEvent.click(screen.getByRole('button', { name: /freed all time/ }))
    expect(screen.getByText('npm cache')).toBeInTheDocument()
    expect(screen.queryByText('skipped row')).not.toBeInTheDocument()

    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: 'Clear history…' }))
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(send).not.toHaveBeenCalled()
  })

  it('shows the regrowth banner on Clean up only, and Details opens History', async () => {
    render(<App />)
    await act(async () => {})
    const regrown = (kind: 'cleanup' | 'projects') => ({
      freed: 1,
      trashed: 0,
      cleans: 1,
      months: [],
      regrowth: {
        bytes: 2 * 1024 ** 3,
        asOf: NOW,
        items: [{ path: '/h/.npm', label: 'npm cache', kind, cleanedAt: NOW - 86400, cleanedBytes: 3 * 1024 ** 3, bytes: 2 * 1024 ** 3 }],
      },
    })
    act(() => emit({ event: 'history', history: regrown('projects') }))
    expect(screen.queryByText(/has grown back/)).not.toBeInTheDocument() // projects regrowth is not a Clean up matter

    act(() => emit({ event: 'history', history: regrown('cleanup') }))
    expect(screen.getByText('2.0 GB has grown back since you cleaned — npm cache')).toBeInTheDocument()

    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: 'Details' }))
    expect(screen.getByRole('region', { name: 'History' })).toBeInTheDocument()
    expect(screen.queryByText(/has grown back/)).not.toBeInTheDocument()
    expect(send).not.toHaveBeenCalled()
  })

  const grown = (path: string, label: string) => ({
    path, label, kind: 'cleanup' as const, cleanedAt: NOW - 86400, cleanedBytes: 1024 ** 3, bytes: 1024 ** 3,
  })
  const twoGrown = {
    freed: 1,
    trashed: 0,
    cleans: 1,
    months: [],
    regrowth: { bytes: 2 * 1024 ** 3, asOf: NOW, items: [grown('/skip/a', 'skipped row'), grown('/h/.npm', 'npm cache')] },
  }

  it('leaves excluded folders out of the banner', async () => {
    window.dscan.getSettings = () =>
      Promise.resolve({ staleDays: 30, excludes: ['/skip'] }) as ReturnType<typeof window.dscan.getSettings>
    render(<App />)
    await act(async () => {})
    act(() => emit({ event: 'history', history: twoGrown }))
    expect(screen.getByText('1.0 GB has grown back since you cleaned — npm cache')).toBeInTheDocument()
  })

  it('shows no regrowth while the excludes are unknown', async () => {
    window.dscan.getSettings = () => Promise.reject(new Error('boom'))
    render(<App />)
    await act(async () => {})
    act(() => emit({ event: 'history', history: twoGrown }))
    expect(screen.queryByText(/has grown back/)).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /freed all time/ }))
    expect(screen.getByRole('region', { name: 'History' })).toBeInTheDocument()
    expect(screen.queryByText('skipped row')).not.toBeInTheDocument()
  })
})

describe('App without settings', () => {
  it.each(['Projects', 'Map'])('%s: Change offers no picker and scans nothing, the excludes are unknown', async (tab) => {
    window.dscan.getSettings = () => Promise.reject(new Error('boom'))
    window.dscan.pickFolder = vi.fn(() => Promise.resolve('/picked'))
    render(<App />)
    await act(async () => {})
    fireEvent.click(screen.getByRole('button', { name: tab }))
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /change/i }))
    await act(async () => {})
    expect(window.dscan.pickFolder).not.toHaveBeenCalled()
    expect(send).not.toHaveBeenCalled()
  })
})

describe('App map trash', () => {
  it('trashes on the Map tab even if another view is showing when confirmed', async () => {
    render(<App />)
    await act(async () => {})
    fireEvent.click(screen.getByRole('button', { name: 'Map' }))
    act(() =>
      emit({
        event: 'tree',
        tab: 'map',
        node: {
          name: 'home',
          path: '/h',
          bytes: 100,
          dir: true,
          children: [{ name: 'cache', path: '/h/cache', bytes: 100, dir: false }],
        },
      }),
    )
    fireEvent.click(screen.getByTitle(/^\/h\/cache/))
    fireEvent.click(screen.getByRole('button', { name: /Move to Trash/ }))
    fireEvent.click(screen.getByRole('button', { name: 'History' })) // jsdom ignores the overlay
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: 'Move to Trash' }))
    expect(send.mock.calls.map((c) => c[0])).toEqual([{ cmd: 'trash', path: '/h/cache', tab: 'map', excludes: [] }])
  })
})

describe('App when the settings cannot be loaded', () => {
  const failure = new Error(
    "Error invoking remote method 'dscan:getSettings': Error: Could not read the settings file /u/dscan/settings.json: bad JSON",
  )
  const pickFolder = vi.fn(() => Promise.resolve('/picked'))
  const click = async (name: string | RegExp) => {
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name }))
    })
  }
  const sent = () => send.mock.calls.map((c) => c[0])
  const press = async (key: string) => {
    await act(async () => {
      fireEvent.keyDown(window, { key, metaKey: true })
    })
  }
  const renderFailed = async () => {
    pickFolder.mockClear()
    Object.assign(window.dscan, {
      pickFolder,
      getSettings: () => Promise.reject(failure),
      // darwin also covers the apps scan that runs on mount
      appInfo: () => Promise.resolve({ version: '0', platform: 'darwin', isPackaged: false }),
    })
    render(<App />)
    await act(async () => {})
  }

  it('says which file to fix or remove', async () => {
    await renderFailed()
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Could not load your settings, so nothing was scanned. Could not read the settings file /u/dscan/settings.json: bad JSON. Fix or remove that file, then reopen dscan. Removing it resets your settings, including excluded folders.',
    )
  })

  it('starts no apps scan from Reload on the Apps tab', async () => {
    await renderFailed()
    act(() => emit({ event: 'host', host: { arch: 'appleSilicon' } } as DscanEvent))
    await click('Apps')
    await click(/Reload/)
    await press('r')
    expect(sent()).toEqual([{ cmd: 'history' }])
  })

  it('asks only for history on mount and tab switches', async () => {
    await renderFailed()
    for (const tab of ['Projects', 'Toolchains', 'Map', 'Clean up']) await click(tab)
    expect(sent()).toEqual([{ cmd: 'history' }])
  })

  it.each(['Clean up', 'Projects', 'Toolchains', 'Map'])('starts no scan from Reload or Cmd+R on %s', async (tab) => {
    await renderFailed()
    await click(tab)
    send.mockClear()
    await click(/Reload/)
    await press('r')
    expect(send).not.toHaveBeenCalled()
  })

  it.each(['Projects', 'Map'])('opens no picker from Change on %s', async (tab) => {
    await renderFailed()
    await click(tab)
    send.mockClear()
    await click('Change…')
    expect(pickFolder).not.toHaveBeenCalled()
    expect(send).not.toHaveBeenCalled()
    expect(window.dscan.setSettings).not.toHaveBeenCalled()
  })

  it('saves no view or sort preference', async () => {
    await renderFailed()
    await click('Projects')
    await click(/oldest/i)
    expect(window.dscan.setSettings).not.toHaveBeenCalled()
  })

  it('cannot Free up, even if rows arrive', async () => {
    await renderFailed()
    act(() =>
      emit({
        event: 'item',
        tab: 'cleanup',
        item: { ...art('/r/a', 500), project: undefined, kind: undefined },
      }),
    )
    send.mockClear()
    const free = screen.getByRole('button', { name: /Free up/ })
    expect(free).toBeDisabled()
    fireEvent.click(free)
    expect(send).not.toHaveBeenCalled()
  })

  it.each(['Cmd+,', 'the menu'])('does not open Settings from %s, so nothing can be saved over the file', async (from) => {
    await renderFailed()
    if (from === 'Cmd+,') await press(',')
    else {
      await click(/menu/i)
      await click(/Settings/)
    }
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add folder…' })).not.toBeInTheDocument()
    expect(window.dscan.setSettings).not.toHaveBeenCalled()
  })

  const saveRefused = async (reason: Error) => {
    Object.assign(window.dscan, { setSettings: () => Promise.reject(reason) })
    render(<App />)
    await act(async () => {})
    await press(',')
    await click('dark')
    return screen.getByRole('alert').textContent
  }

  it('says which file to fix when a save is refused because it cannot be read', async () => {
    expect(await saveRefused(failure)).toBe(
      'Could not save your settings. Could not read the settings file /u/dscan/settings.json: bad JSON. Fix or remove that file, then reopen dscan. Removing it resets your settings, including excluded folders.',
    )
  })

  it('does not tell the user to remove the file when writing it fails', async () => {
    const full = new Error(
      "Error invoking remote method 'dscan:setSettings': Error: ENOSPC: no space left on device, write",
    )
    expect(await saveRefused(full)).toBe('Could not save your settings. ENOSPC: no space left on device, write.')
  })
})

describe('App excluded folder shapes', () => {
  const row = (path: string, over: Partial<ItemDTO> = {}): ItemDTO => ({
    id: path,
    path,
    label: path,
    bytes: 1000,
    category: 'Caches',
    tier: 'SAFE',
    method: 'remove',
    source: 'catalog',
    selectable: true,
    ...over,
  })

  it('protects a row under an exclude stored with a trailing slash', async () => {
    const dir = mkdtempSync(join(tmpdir(), 'dscan-app-'))
    writeFileSync(join(dir, 'settings.json'), '{"excludes":["/a/"]}')
    Object.assign(window.dscan, { getSettings: async () => new Store(dir).getSettings() })
    render(<App />)
    await act(async () => {})
    expect(send).toHaveBeenCalledWith({ cmd: 'scan', kind: 'caches', excludes: ['/a'] })
    act(() => {
      emit({ event: 'item', tab: 'cleanup', item: row('/a/cache') })
      emit({ event: 'item', tab: 'cleanup', item: row('/b/cache') })
    })
    expect(screen.queryByText('/a/cache')).not.toBeInTheDocument()
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    expect(send.mock.calls.find((c) => c[0].cmd === 'clean')![0].ids).toEqual(['/b/cache'])
  })

  const addFolder = async (picked: string) => {
    Object.assign(window.dscan, { pickFolder: () => Promise.resolve(picked) })
    render(<App />)
    await act(async () => {})
    await act(async () => {
      fireEvent.keyDown(window, { key: ',', metaKey: true })
    })
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Add folder…' }))
    })
  }

  it('refuses the disk root from Add folder', async () => {
    await addFolder('/')
    expect(screen.getByRole('dialog')).toHaveTextContent('The whole disk cannot be excluded.')
    expect(window.dscan.setSettings).not.toHaveBeenCalled()
  })

  it('saves a normal folder from Add folder', async () => {
    await addFolder('/h/keep')
    expect(screen.getByRole('dialog')).not.toHaveTextContent('cannot be excluded')
    expect(window.dscan.setSettings).toHaveBeenCalledWith(
      expect.objectContaining({ excludes: ['/h/keep'] }),
    )
  })

  it('refuses the disk root from the Map tab', async () => {
    render(<App />)
    await act(async () => {})
    fireEvent.click(screen.getByRole('button', { name: 'Map' }))
    act(() =>
      emit({
        event: 'tree',
        tab: 'map',
        node: {
          name: 'top',
          path: '',
          bytes: 100,
          dir: true,
          children: [{ name: 'disk', path: '/', bytes: 100, dir: false }],
        },
      }),
    )
    fireEvent.click(screen.getByTitle(/^\/ /))
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: 'Exclude' }))
    expect(screen.getByRole('alert')).toHaveTextContent('The whole disk cannot be excluded.')
    expect(window.dscan.setSettings).not.toHaveBeenCalled()
    expect(send).not.toHaveBeenCalled()
  })

  it('refuses the disk root from a row whose parent is the root', async () => {
    render(<App />)
    await act(async () => {})
    act(() =>
      emit({ event: 'item', tab: 'cleanup', item: row('/node_modules', { kind: 'node_modules' }) }),
    )
    fireEvent.click(screen.getByRole('button', { name: 'Exclude from scans' }))
    expect(screen.getByRole('alert')).toHaveTextContent('The whole disk cannot be excluded.')
    expect(window.dscan.setSettings).not.toHaveBeenCalled()
  })

  const excludeRow = (label: string) => {
    const buttons = screen.getAllByRole('button', { name: 'Exclude from scans' })
    fireEvent.click(buttons[screen.getAllByText(/^\/(node_modules|b\/cache|c\/cache)$/).findIndex((n) => n.textContent === label)])
  }
  const twoRows = async () => {
    render(<App />)
    await act(async () => {})
    act(() => {
      emit({ event: 'item', tab: 'cleanup', item: row('/node_modules', { kind: 'node_modules' }) })
      emit({ event: 'item', tab: 'cleanup', item: row('/b/cache') })
      emit({ event: 'item', tab: 'cleanup', item: row('/c/cache') })
    })
  }

  it('clears the refusal once a folder is excluded', async () => {
    await twoRows()
    excludeRow('/node_modules')
    expect(screen.getByRole('alert')).toHaveTextContent('The whole disk cannot be excluded.')
    await act(async () => excludeRow('/b/cache'))
    expect(window.dscan.setSettings).toHaveBeenCalledWith({ excludes: ['/b/cache'] })
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('keeps a save failure on screen when an exclude is refused', async () => {
    Object.assign(window.dscan, { setSettings: () => Promise.reject(new Error('ENOSPC')) })
    await twoRows()
    await act(async () => excludeRow('/b/cache'))
    expect(screen.getByRole('alert')).toHaveTextContent('Could not save your settings. ENOSPC.')
    excludeRow('/node_modules')
    const shown = () => screen.getAllByRole('alert').map((a) => a.textContent)
    expect(shown()).toEqual(['Could not save your settings. ENOSPC.', 'The whole disk cannot be excluded.'])
    await act(async () => excludeRow('/c/cache'))
    expect(shown()).toEqual(['Could not save your settings. ENOSPC.'])
  })
})
