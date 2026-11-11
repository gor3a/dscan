import { describe, it, expect, vi, afterEach } from 'vitest'
import { render, screen, fireEvent, act } from '@testing-library/react'
import { CleanConfirmDialog } from './CleanConfirmDialog'
import { humanBytes } from '../lib/format'
import type { CleanPlanState } from '../state'
import type { PlanItem } from '../lib/protocol'

const it_ = (project: string, bytes: number, dir = 'node_modules'): PlanItem => ({
  id: `${project}/${dir}`,
  path: `${project}/${dir}`,
  bytes,
  project,
})
const A_NM = it_('/r/alpha', 300)
const A_DIST = it_('/r/alpha', 100, 'dist')
const B_NM = it_('/r/beta', 50)

const plan = (over: Partial<CleanPlanState> = {}): CleanPlanState => ({
  planId: 'p',
  ids: [],
  items: [],
  missing: 0,
  itemsReceived: false,
  done: false,
  git: {},
  gitReceived: true,
  procs: [],
  procsStatus: 'ok',
  ...over,
})
const ready = (over: Partial<CleanPlanState> = {}) =>
  plan({ items: [A_NM, A_DIST, B_NM], itemsReceived: true, done: true, ...over })

function setup(p: CleanPlanState, hidden: string[] = []) {
  const onCancel = vi.fn()
  const onConfirm = vi.fn()
  const view = render(
    <CleanConfirmDialog plan={p} hiddenIds={new Set(hidden)} onCancel={onCancel} onConfirm={onConfirm} />,
  )
  return { onCancel, onConfirm, ...view }
}

afterEach(() => vi.useRealTimers())

describe('CleanConfirmDialog', () => {
  it('shows a loading state with Delete disabled until the plan arrives', () => {
    setup(plan())
    expect(screen.getByText(/Checking what will be deleted/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Delete permanently/ })).toBeDisabled()
  })

  it('summarises the plan and groups artifacts by project', () => {
    setup(ready())
    expect(screen.getByText('Permanently delete 3 artifacts?')).toBeInTheDocument()
    expect(screen.getByText(new RegExp(`Frees ~${humanBytes(450)} across 2 projects`))).toBeInTheDocument()
    expect(screen.getByText('alpha')).toBeInTheDocument()
    expect(screen.getByText('beta')).toBeInTheDocument()
    expect(screen.getByText(/not moved to the Trash/)).toBeInTheDocument()
  })

  it('keeps Delete disabled until cleanPlanDone, then confirms with the plan ids', () => {
    const { rerender, onConfirm } = setup(ready({ done: false }))
    expect(screen.getByRole('button', { name: /Delete permanently/ })).toBeDisabled()
    rerender(
      <CleanConfirmDialog plan={ready()} hiddenIds={new Set()} onCancel={() => {}} onConfirm={onConfirm} />,
    )
    const del = screen.getByRole('button', { name: new RegExp(`Delete permanently \\(${humanBytes(450)}\\)`) })
    expect(del).toBeEnabled()
    fireEvent.click(del)
    expect(onConfirm).toHaveBeenCalledWith([A_NM.id, A_DIST.id, B_NM.id])
  })

  it('marks items hidden by the search filter', () => {
    setup(ready(), [A_NM.id])
    expect(screen.getByText('1 hidden by filter')).toBeInTheDocument()
  })

  it('notes selected items that are no longer in the scan', () => {
    setup(ready({ missing: 2 }))
    expect(screen.getByText(/2 selected items are no longer in the scan and will be skipped/)).toBeInTheDocument()
  })

  it('offers only Close when nothing is left to delete', () => {
    setup(ready({ items: [], missing: 1 }))
    expect(screen.getByText('Nothing to delete')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Delete permanently/ })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument()
  })

  it('shows an error with only Close if the plan never completes', () => {
    vi.useFakeTimers()
    const { onCancel } = setup(plan())
    act(() => {
      vi.advanceTimersByTime(15_000)
    })
    expect(screen.getByText(/Couldn't prepare the preview/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Delete permanently/ })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Close' }))
    expect(onCancel).toHaveBeenCalled()
  })

  it('does not time out once the plan is done', () => {
    vi.useFakeTimers()
    setup(ready())
    act(() => {
      vi.advanceTimersByTime(60_000)
    })
    expect(screen.queryByText(/Couldn't prepare the preview/)).not.toBeInTheDocument()
  })

  it('focuses Cancel first and closes on Cancel and Esc', () => {
    const { onCancel } = setup(ready())
    expect(screen.getByRole('button', { name: 'Cancel' })).toHaveFocus()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(onCancel).toHaveBeenCalledTimes(1)
    fireEvent.keyDown(document.body, { key: 'Escape' })
    expect(onCancel).toHaveBeenCalledTimes(2)
  })
})
