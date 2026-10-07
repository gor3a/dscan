import { useMemo, useState } from 'react'
import { Folder } from 'lucide-react'
import type { ItemDTO } from '../lib/protocol'
import { humanBytes } from '../lib/format'
import type { SortBy } from '../lib/sortItems'
import {
  agoLabel,
  buildKindGroups,
  buildProjects,
  checkState,
  excludeTitle,
  hiddenSelected,
  nestedCounts,
  projectDirOf,
  splitDir,
  type ProjectsLayout,
} from '../lib/projects'
import {
  clearVisible,
  selectStaleVisible,
  selectVisible,
  toggleMany,
} from '../lib/projectSelection'
import { Check } from './Check'
import { ProjectCard } from './ProjectCard'
import { ProjectRow } from './ProjectRow'

const SORTS: { by: SortBy; label: string }[] = [
  { by: 'size', label: 'Size' },
  { by: 'oldest', label: 'Oldest' },
  { by: 'name', label: 'Name' },
]
const VIEWS: { by: ProjectsLayout; label: string }[] = [
  { by: 'project', label: 'By project' },
  { by: 'kind', label: 'By kind' },
]

const pill = (on: boolean) => `rounded-md px-2 py-0.5 ${on ? 'bg-accent text-white' : 'hover:bg-paper'}`

export function ProjectsView({
  items,
  selection,
  root,
  nowSecs,
  staleDays,
  view,
  sort,
  filter,
  onToggle,
  onSelect,
  onViewChange,
  onSortChange,
  onChangeFolder,
  onFilterChange,
  onExclude,
}: {
  items: ItemDTO[]
  selection: Set<string>
  root: string
  nowSecs: number
  staleDays: number
  view: ProjectsLayout
  sort: SortBy
  filter: string
  onToggle: (id: string) => void
  onSelect: (sel: Set<string>) => void
  onViewChange: (v: ProjectsLayout) => void
  onSortChange: (s: SortBy) => void
  onChangeFolder: () => void
  onFilterChange: (f: string) => void
  onExclude: (item: ItemDTO) => void
}) {
  const [open, setOpen] = useState<Set<string>>(new Set())

  const projects = useMemo(
    () => buildProjects(items, selection, { filter, sort, root }),
    [items, selection, filter, sort, root],
  )
  const groups = useMemo(
    () => (view === 'kind' ? buildKindGroups(items, selection, { filter, sort, root }) : []),
    [view, items, selection, filter, sort, root],
  )
  const nested = useMemo(() => nestedCounts(items), [items])
  const visible = useMemo(() => projects.flatMap((p) => p.items), [projects])
  const hidden = hiddenSelected(items, visible, selection)
  const selectedCount = items.filter((i) => selection.has(i.id)).length

  const toggleOpen = (dir: string) =>
    setOpen((prev) => {
      const next = new Set(prev)
      if (next.has(dir)) next.delete(dir)
      else next.add(dir)
      return next
    })

  return (
    <div className="flex-1 overflow-y-auto px-5 pb-6">
      <div className="my-3 flex items-center gap-2 rounded-xl border border-line bg-surface px-3 py-2 text-[12.5px]">
        <Folder size={15} strokeWidth={1.75} className="text-ink-soft" />
        <span className="font-mono text-ink-soft">{root}</span>
        <span className="text-ink-soft/70">— folder searched for project artifacts</span>
        <button onClick={onChangeFolder} className="ml-auto font-semibold text-accent">
          Change…
        </button>
      </div>

      <div className="mb-2 flex flex-wrap items-center gap-x-3 gap-y-2 text-[11.5px] text-ink-soft">
        <input
          type="search"
          aria-label="Search projects"
          placeholder="Search projects…"
          value={filter}
          onChange={(e) => onFilterChange(e.target.value)}
          className="w-48 rounded-md border border-line bg-surface px-2 py-1 text-[12px] text-ink"
        />
        <span className="flex items-center gap-1">
          {VIEWS.map((v) => (
            <button
              key={v.by}
              aria-pressed={view === v.by}
              onClick={() => onViewChange(v.by)}
              className={pill(view === v.by)}
            >
              {v.label}
            </button>
          ))}
        </span>
        <span className="flex items-center gap-1">
          <span>Sort:</span>
          {SORTS.map((o) => (
            <button
              key={o.by}
              aria-pressed={sort === o.by}
              onClick={() => onSortChange(o.by)}
              className={pill(sort === o.by)}
            >
              {o.label}
            </button>
          ))}
        </span>
        <span className="flex items-center gap-1">
          <button className={pill(false)} onClick={() => onSelect(selectVisible(selection, visible))}>
            Select all
          </button>
          <button className={pill(false)} onClick={() => onSelect(clearVisible(selection, visible))}>
            Select none
          </button>
          <button
            className={pill(false)}
            onClick={() => onSelect(selectStaleVisible(selection, visible, nowSecs, staleDays))}
          >
            Select stale
          </button>
        </span>
        <span className="ml-auto">
          {hidden > 0
            ? `${selectedCount} selected (${hidden} hidden by filter)`
            : `${selectedCount} selected`}
        </span>
      </div>

      {view === 'project'
        ? projects.map((p) => (
            <ProjectCard
              key={p.dir}
              project={p}
              expanded={open.has(p.dir)}
              selection={selection}
              nowSecs={nowSecs}
              staleDays={staleDays}
              excludeTitle={excludeTitle(nested.get(p.dir) ?? 0)}
              onToggleOpen={toggleOpen}
              onSelect={onSelect}
              onToggleItem={onToggle}
              onExclude={onExclude}
            />
          ))
        : groups.map((g) => (
            <section key={g.kind}>
              <div className="mb-1 mt-3 flex items-center gap-2 text-[11px] font-bold tracking-wider text-ink-soft">
                <Check
                  state={checkState(g.selected, g.items.length)}
                  label={`Select all ${g.kind}`}
                  onClick={() => onSelect(toggleMany(selection, g.items))}
                />
                <span>
                  {`${g.kind} · ${g.items.length} · ${humanBytes(g.bytes)}`}
                </span>
              </div>
              {g.items.map((i) => {
                const dir = projectDirOf(i)
                const { name, parent } = splitDir(dir)
                return (
                  <ProjectRow
                    key={i.id}
                    item={i}
                    checked={selection.has(i.id)}
                    title={name}
                    subtitle={parent}
                    age={agoLabel(i.modified ?? 0, nowSecs, staleDays)}
                    excludeTitle={excludeTitle(nested.get(dir) ?? 0)}
                    onToggle={onToggle}
                    onExclude={onExclude}
                  />
                )
              })}
            </section>
          ))}
    </div>
  )
}
