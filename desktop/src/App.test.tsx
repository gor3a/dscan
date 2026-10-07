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

describe('App projects clean path', () => {
  it('cleans only selected, non-excluded ids after a bulk select + exclude', async () => {
    render(<App />)
    await act(async () => {})
    fireEvent.click(screen.getByRole('button', { name: 'Projects' }))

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

    expect(send).toHaveBeenCalledTimes(1)
    expect(send.mock.calls[0][0]).toMatchObject({ cmd: 'clean', tab: 'projects', ids: [b.id] })
  })
})
