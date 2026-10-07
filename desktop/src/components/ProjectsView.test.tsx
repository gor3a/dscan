import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { useState } from 'react'
import { ProjectsView } from './ProjectsView'
import { humanBytes } from '../lib/format'
import type { ItemDTO } from '../lib/protocol'

const NOW = 1_700_000_000
const art = (path: string, project: string, kind: string, bytes: number, modified = NOW): ItemDTO => ({
  id: path,
  path,
  label: project.slice(project.lastIndexOf('/') + 1),
  bytes,
  category: 'Projects',
  tier: 'SAFE',
  method: 'remove',
  source: 'heuristic',
  selectable: true,
  modified,
  kind,
  project,
})

const ALPHA_NM = art('/r/alpha/node_modules', '/r/alpha', 'node_modules', 300)
const ALPHA_DIST = art('/r/alpha/packages/x/dist', '/r/alpha', 'dist', 100)
const BETA = art('/r/beta/target', '/r/beta', 'target', 50)

type Props = React.ComponentProps<typeof ProjectsView>
type BaseProps = Omit<Props, 'filter' | 'onFilterChange'>

function Harness(props: BaseProps) {
  const [filter, setFilter] = useState('')
  return <ProjectsView {...props} filter={filter} onFilterChange={setFilter} />
}

function setup(over: Partial<BaseProps> = {}) {
  const props: BaseProps = {
    items: [ALPHA_NM, ALPHA_DIST, BETA],
    selection: new Set(),
    root: '/r',
    nowSecs: NOW,
    staleDays: 30,
    view: 'project',
    sort: 'size',
    onToggle: vi.fn(),
    onSelect: vi.fn(),
    onViewChange: vi.fn(),
    onSortChange: vi.fn(),
    onChangeFolder: vi.fn(),
    onExclude: vi.fn(),
    ...over,
  }
  render(<Harness {...props} />)
  return props
}

describe('ProjectsView (by project)', () => {
  it('shows one card per project with its total size', () => {
    setup()
    expect(screen.getByText('alpha')).toBeInTheDocument()
    expect(screen.getByText('beta')).toBeInTheDocument()
    expect(screen.getByText(humanBytes(400))).toBeInTheDocument()
  })

  it('collapses artifacts until the card is expanded', () => {
    setup()
    expect(screen.queryByText('packages/x/dist')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Expand alpha' }))
    expect(screen.getByText('packages/x/dist')).toBeInTheDocument()
  })

  it('project checkbox selects all of its visible artifacts', () => {
    const p = setup()
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select alpha' }))
    const sel = (p.onSelect as ReturnType<typeof vi.fn>).mock.calls[0][0] as Set<string>
    expect([...sel].sort()).toEqual([ALPHA_DIST.id, ALPHA_NM.id].sort())
  })

  it('search hides non-matching projects and reports hidden selections', () => {
    setup({ selection: new Set([ALPHA_NM.id, BETA.id]) })
    fireEvent.change(screen.getByLabelText('Search projects'), { target: { value: 'beta' } })
    expect(screen.queryByText('alpha')).not.toBeInTheDocument()
    expect(screen.getByText('beta')).toBeInTheDocument()
    expect(screen.getByText('2 selected (1 hidden by filter)')).toBeInTheDocument()
  })

  it('select all acts on visible items only and select none clears them', () => {
    const p = setup({ selection: new Set(['elsewhere']) })
    fireEvent.change(screen.getByLabelText('Search projects'), { target: { value: 'beta' } })
    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    const all = (p.onSelect as ReturnType<typeof vi.fn>).mock.calls[0][0] as Set<string>
    expect([...all].sort()).toEqual([BETA.id, 'elsewhere'].sort())
    fireEvent.click(screen.getByRole('button', { name: 'Select none' }))
    const none = (p.onSelect as ReturnType<typeof vi.fn>).mock.calls[1][0] as Set<string>
    expect([...none]).toEqual(['elsewhere'])
  })

  it('select stale picks only projects past staleDays', () => {
    const old = art('/r/old/node_modules', '/r/old', 'node_modules', 10, NOW - 200 * 86400)
    const p = setup({ items: [old, BETA] })
    fireEvent.click(screen.getByRole('button', { name: 'Select stale' }))
    const sel = (p.onSelect as ReturnType<typeof vi.fn>).mock.calls[0][0] as Set<string>
    expect([...sel]).toEqual([old.id])
  })

  it('view toggle and sort pills report changes', () => {
    const p = setup()
    fireEvent.click(screen.getByRole('button', { name: 'By kind' }))
    expect(p.onViewChange).toHaveBeenCalledWith('kind')
    fireEvent.click(screen.getByRole('button', { name: 'Oldest' }))
    expect(p.onSortChange).toHaveBeenCalledWith('oldest')
  })

  it('exclude tooltip names how many nested projects are also hidden', () => {
    const nested = art('/r/alpha/sub/node_modules', '/r/alpha/sub', 'node_modules', 5)
    setup({ items: [ALPHA_NM, nested, BETA] })
    expect(screen.getAllByTitle(/also hides 1 nested project/).length).toBeGreaterThanOrEqual(1)
  })

  it('exclude on a card reports the card items so the project dir is excluded', () => {
    const p = setup()
    fireEvent.click(screen.getAllByRole('button', { name: /Exclude from scans/ })[0])
    const arg = (p.onExclude as ReturnType<typeof vi.fn>).mock.calls[0][0] as ItemDTO
    expect(arg.project).toBe('/r/alpha')
  })
})

describe('ProjectsView (by kind)', () => {
  it('groups by artifact kind and labels rows with the project name', () => {
    setup({ view: 'kind' })
    expect(screen.getByText(/^node_modules · 1 ·/)).toBeInTheDocument()
    expect(screen.getByText('beta')).toBeInTheDocument()
  })

  it('group checkbox selects the group, visible items only', () => {
    const p = setup({ view: 'kind' })
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select all node_modules' }))
    const sel = (p.onSelect as ReturnType<typeof vi.fn>).mock.calls[0][0] as Set<string>
    expect([...sel]).toEqual([ALPHA_NM.id])
  })
})
