import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent, within } from '@testing-library/react'
import { HistoryView } from './HistoryView'
import type { HistorySummary } from '../lib/protocol'

const GB = 1024 ** 3
const DAY = 86400
const NOW = Math.floor(Date.now() / 1000)

const summary = (over: Partial<HistorySummary> = {}): HistorySummary => ({
  freed: 10 * GB,
  trashed: 2 * GB,
  cleans: 3,
  since: NOW - 90 * DAY,
  months: [
    { start: NOW - 40 * DAY, freed: GB, trashed: 0, cleans: 1 },
    { start: NOW - 10 * DAY, freed: 9 * GB, trashed: 2 * GB, cleans: 2 },
  ],
  disk: [
    { at: NOW - DAY, free: 100 * GB, total: 500 * GB, reclaimable: GB },
    { at: NOW, free: 120 * GB, total: 500 * GB, reclaimable: 2 * GB },
  ],
  recent: [
    {
      at: NOW,
      source: 'scheduled',
      tab: 'cleanup',
      freed: 3 * GB,
      trashed: 0,
      count: 25,
      items: [
        { path: '/h/.gradle', label: 'Gradle caches', bytes: 2 * GB, tier: 'SAFE', method: 'remove' },
        { path: '/h/old', label: 'old', bytes: GB, tier: 'REVIEW', method: 'trash' },
        { path: '/h/x', label: 'x', bytes: 5, tier: 'SAFE', method: 'remove', err: 'busy' },
      ],
    },
    { at: NOW - 30 * DAY, source: 'cli', tab: 'weird', freed: 0, trashed: 2 * GB, count: 4 },
  ],
  regrowth: {
    bytes: 5 * GB,
    asOf: NOW,
    items: [
      { path: '/h/.npm', label: 'npm cache', kind: 'cleanup', cleanedAt: NOW - 5 * DAY, cleanedBytes: 4 * GB, bytes: 3 * GB },
      { path: '/skip/app/node_modules', label: 'app', kind: 'projects', cleanedAt: NOW - 9 * DAY, cleanedBytes: 3 * GB, bytes: 2 * GB },
    ],
  },
  ...over,
})

function setup(h: HistorySummary, excludes: string[] = []) {
  const onReveal = vi.fn()
  const onClear = vi.fn()
  render(<HistoryView history={h} excludes={excludes} onReveal={onReveal} onClear={onClear} />)
  return { onReveal, onClear }
}

describe('HistoryView', () => {
  it('shows the all-time total, the number of cleans and the Trash share', () => {
    setup(summary())
    expect(screen.getByRole('heading', { name: '12.0 GB freed' })).toBeInTheDocument()
    expect(screen.getByText(/3 cleans since/)).toBeInTheDocument()
    expect(screen.getByText(/2\.0 GB of it went to the Trash/)).toBeInTheDocument()
    expect(screen.getByLabelText('Freed per month').children).toHaveLength(2)
    expect(screen.getByText(/120\.0 GB free of 500\.0 GB/)).toBeInTheDocument()
  })

  it('gives every month a text alternative', () => {
    const h = summary()
    setup(h)
    const chart = screen.getByRole('list', { name: 'Freed per month' })
    const month = new Date(h.months[1].start * 1000).toLocaleDateString('en-US', { month: 'long' })
    expect(within(chart).getByRole('listitem', { name: `${month}: 11.0 GB` })).toBeInTheDocument()
    expect(within(chart).getAllByRole('listitem')).toHaveLength(2)
  })

  it('shows the path of a grown-back row without hovering', () => {
    setup(summary())
    expect(screen.getByText('/h/.npm')).toHaveAttribute('title', '/h/.npm')
  })

  it('keeps the same clean expanded when a newer one arrives', () => {
    const h = summary()
    const view = (history: HistorySummary) => (
      <HistoryView history={history} excludes={[]} onReveal={() => {}} onClear={() => {}} />
    )
    const { rerender } = render(view(h))
    fireEvent.click(screen.getByRole('button', { name: /Scheduled.*25 items/ }))
    const newer = { at: NOW + 60, source: 'desktop' as const, tab: 'map', freed: GB, trashed: 0, count: 1 }
    rerender(view({ ...h, recent: [newer, ...(h.recent ?? [])] }))
    expect(screen.getByRole('button', { name: /Scheduled.*25 items/ })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('button', { name: /App.*Map.*1 item/ })).toHaveAttribute('aria-expanded', 'false')
    expect(screen.getByText('Gradle caches')).toBeInTheDocument()
  })

  it('lists what grew back and reveals a row', () => {
    const { onReveal } = setup(summary())
    const section = screen.getByRole('group', { name: 'Grown back' })
    expect(within(section).getByText('5.0 GB since you cleaned')).toBeInTheDocument()
    expect(within(section).getByText('npm cache')).toBeInTheDocument()
    expect(within(section).getByText(/was 4\.0 GB/)).toBeInTheDocument()
    expect(within(section).getByText('3.0 GB')).toBeInTheDocument()
    fireEvent.click(within(section).getByRole('button', { name: 'Show npm cache' }))
    expect(onReveal).toHaveBeenCalledWith('/h/.npm')
  })

  it('hides regrowth under excluded folders', () => {
    setup(summary(), ['/skip'])
    const section = screen.getByRole('group', { name: 'Grown back' })
    expect(within(section).queryByText('app')).not.toBeInTheDocument()
    expect(within(section).getByText('3.0 GB since you cleaned')).toBeInTheDocument()
  })

  it('says when only the largest grown-back rows are listed', () => {
    const h = summary()
    setup({ ...h, regrowth: { ...h.regrowth, bytes: 9 * GB } }) // the engine lists 5 of these 9 GB
    expect(screen.getByText('9.0 GB since you cleaned · largest 2 shown')).toBeInTheDocument()
  })

  it('dates the free space, which a later clean does not change', () => {
    const h = summary()
    setup({ ...h, disk: [h.disk![0], { ...h.disk![1], at: new Date(2020, 10, 3, 12).getTime() / 1000 }] })
    expect(screen.getByText('120.0 GB free of 500.0 GB as of the scan on Nov 3, 2020')).toBeInTheDocument()
  })

  it('tells apart cleans made in the same second', () => {
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
    const h = summary()
    const twin = (label: string) => ({
      at: NOW, source: 'desktop' as const, tab: 'map', freed: 0, trashed: GB, count: 1,
      items: [{ path: `/h/${label}`, label, bytes: GB, tier: 'REVIEW' as const, method: 'trash' as const }],
    })
    const view = (recent: HistorySummary['recent']) => (
      <HistoryView history={{ ...h, recent }} excludes={[]} onReveal={() => {}} onClear={() => {}} />
    )
    const { rerender } = render(view([twin('second'), twin('first')]))
    const rows = () => screen.getAllByRole('button', { name: /App.*Map.*1 item/ })
    fireEvent.click(rows()[1])
    expect(screen.getByText('first')).toBeInTheDocument()
    expect(screen.queryByText('second')).not.toBeInTheDocument()
    rerender(view([twin('third'), twin('second'), twin('first')]))
    expect(rows().map((r) => r.getAttribute('aria-expanded'))).toEqual(['false', 'false', 'true'])
    expect(errors).not.toHaveBeenCalled() // no duplicate keys
    errors.mockRestore()
  })

  it('omits the grown-back section when nothing grew back', () => {
    setup(summary({ regrowth: { bytes: 0 } }))
    expect(screen.queryByRole('group', { name: 'Grown back' })).not.toBeInTheDocument()
  })

  it('expands a clean to its items, outcomes and the remainder', () => {
    setup(summary())
    const row = screen.getByRole('button', { name: /Scheduled.*Clean up.*3\.0 GB freed.*25 items/ })
    expect(screen.queryByText('Gradle caches')).not.toBeInTheDocument()
    fireEvent.click(row)
    expect(screen.getByText('Gradle caches')).toBeInTheDocument()
    expect(screen.getByText('deleted')).toBeInTheDocument()
    expect(screen.getByText('to Trash')).toBeInTheDocument()
    expect(screen.getByText('failed')).toHaveAttribute('title', 'busy')
    expect(screen.getByText('busy')).toHaveAttribute('title', 'busy') // readable without hover
    expect(screen.getByText('and 22 more')).toBeInTheDocument()
    fireEvent.click(row)
    expect(screen.queryByText('Gradle caches')).not.toBeInTheDocument()
  })

  it('says so when a clean has no item detail', () => {
    setup(summary())
    fireEvent.click(screen.getByRole('button', { name: /Terminal.*Clean.*2\.0 GB to Trash.*4 items/ }))
    expect(screen.getByText('Details are not kept for this clean.')).toBeInTheDocument()
  })

  it('shows an empty state', () => {
    setup({ freed: 0, trashed: 0, cleans: 0, months: [], regrowth: { bytes: 0 } })
    expect(screen.getByText('Nothing yet. Cleans and scans will show up here.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Clear history…' })).not.toBeInTheDocument()
  })

  it('clears only after confirming', () => {
    const { onClear } = setup(summary())
    fireEvent.click(screen.getByRole('button', { name: 'Clear history…' }))
    const dialog = screen.getByRole('dialog', { name: 'Clear history?' })
    expect(within(dialog).getByText(/No files are touched/)).toBeInTheDocument()
    expect(onClear).not.toHaveBeenCalled()
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(onClear).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: 'Clear history…' }))
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Clear history' }))
    expect(onClear).toHaveBeenCalledTimes(1)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})
