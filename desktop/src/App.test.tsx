import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, act, waitFor } from '@testing-library/react'
import App from './App'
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
    getHistory: () => Promise.resolve([]),
    addHistory: vi.fn(),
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
    expect(send.mock.calls[0][0]).toMatchObject({
      cmd: 'clean',
      tab: 'projects',
      ids: [b.id],
      killLockers: false,
    })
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

  it('confirms the plan ids even if the scan streams in more items afterwards', async () => {
    await openProjects()
    const a = art('/r/a', 500)
    act(() => emit({ event: 'item', tab: 'projects', item: a }))
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    fireEvent.click(screen.getByRole('button', { name: /Free up/ }))
    answerPlan([a])
    // a new project streams in while the dialog is open
    act(() => emit({ event: 'item', tab: 'projects', item: art('/r/late', 900) }))
    send.mockClear()
    fireEvent.click(screen.getByRole('button', { name: /Delete permanently/ }))
    expect(send.mock.calls[0][0]).toMatchObject({ cmd: 'clean', ids: [a.id] })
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
})
