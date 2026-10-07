import { Ban, ChevronDown, ChevronRight, ExternalLink } from 'lucide-react'
import type { ItemDTO } from '../lib/protocol'
import { humanBytes } from '../lib/format'
import { agoLabel, checkState, relativeTo, type Project } from '../lib/projects'
import { toggleMany } from '../lib/projectSelection'
import { Check } from './Check'
import { ProjectRow } from './ProjectRow'

export function ProjectCard({
  project,
  expanded,
  selection,
  nowSecs,
  staleDays,
  excludeTitle,
  onToggleOpen,
  onSelect,
  onToggleItem,
  onExclude,
}: {
  project: Project
  expanded: boolean
  selection: Set<string>
  nowSecs: number
  staleDays: number
  excludeTitle: string
  onToggleOpen: (dir: string) => void
  onSelect: (sel: Set<string>) => void
  onToggleItem: (id: string) => void
  onExclude: (item: ItemDTO) => void
}) {
  const age = agoLabel(project.modified, nowSecs, staleDays)
  const kinds = [...new Set(project.items.map((i) => i.kind ?? 'node_modules'))]
  return (
    <div className="rounded-xl">
      <div
        onClick={() => onToggleOpen(project.dir)}
        className="group flex cursor-pointer items-center gap-3 rounded-xl px-3 py-2.5 hover:bg-paper"
      >
        <button
          type="button"
          aria-expanded={expanded}
          aria-label={`Expand ${project.name}`}
          onClick={(e) => {
            e.stopPropagation()
            onToggleOpen(project.dir)
          }}
          className="text-ink-soft"
        >
          {expanded ? (
            <ChevronDown size={15} strokeWidth={1.75} />
          ) : (
            <ChevronRight size={15} strokeWidth={1.75} />
          )}
        </button>
        <span onClick={(e) => e.stopPropagation()}>
          <Check
            state={checkState(project.selected, project.items.length)}
            label={`Select ${project.name}`}
            onClick={() => onSelect(toggleMany(selection, project.items))}
          />
        </span>
        <span className="min-w-0">
          <span className="text-[13.5px] font-semibold text-ink">{project.name}</span>{' '}
          <span className="font-mono text-[11px] text-ink-soft">{project.parent}</span>
        </span>
        <span className="flex shrink-0 gap-1">
          {kinds.map((k) => (
            <span
              key={k}
              className="rounded-md bg-paper px-1.5 py-0.5 font-mono text-[10.5px] text-ink-soft"
            >
              {k}
            </span>
          ))}
        </span>
        <span className="ml-auto flex shrink-0 items-center gap-3">
          {age && (
            <span
              className={`rounded-md px-2 py-0.5 text-[11px] ${
                age.stale ? 'bg-review-bg text-review' : 'bg-safe-bg text-safe'
              }`}
            >
              {age.text}
            </span>
          )}
          <span className="flex items-center opacity-0 transition-opacity group-hover:opacity-100">
            <button
              onClick={(e) => {
                e.stopPropagation()
                onExclude(project.items[0])
              }}
              title={excludeTitle}
              aria-label={excludeTitle}
              className="rounded-md px-1 text-ink-soft hover:text-ink"
            >
              <Ban size={15} strokeWidth={1.75} />
            </button>
            <button
              onClick={(e) => {
                e.stopPropagation()
                window.dscan.reveal(project.dir)
              }}
              title="Reveal in Finder"
              aria-label="Reveal in Finder"
              className="rounded-md px-1 text-ink-soft hover:text-ink"
            >
              <ExternalLink size={15} strokeWidth={1.75} />
            </button>
          </span>
          <span className="w-16 text-right font-mono text-[12.5px] tnum text-ink-soft">
            {humanBytes(project.bytes)}
          </span>
        </span>
      </div>
      {expanded && (
        <div className="pb-1">
          {project.items.map((i) => (
            <ProjectRow
              key={i.id}
              item={i}
              indent
              checked={selection.has(i.id)}
              title={relativeTo(project.dir, i.path)}
              onToggle={onToggleItem}
            />
          ))}
        </div>
      )}
    </div>
  )
}
