import { Ban, ExternalLink } from 'lucide-react'
import type { ItemDTO } from '../lib/protocol'
import { humanBytes } from '../lib/format'
import type { Age } from '../lib/projects'
import { Check } from './Check'

// ProjectRow is one artifact row: a sub-row inside a ProjectCard (indent) or a
// row in the By-kind view (age + exclude shown).
export function ProjectRow({
  item,
  checked,
  title,
  subtitle,
  age,
  indent,
  excludeTitle,
  onToggle,
  onExclude,
}: {
  item: ItemDTO
  checked: boolean
  title: string
  subtitle?: string
  age?: Age | null
  indent?: boolean
  excludeTitle?: string
  onToggle: (id: string) => void
  onExclude?: (item: ItemDTO) => void
}) {
  return (
    <div
      onClick={() => onToggle(item.id)}
      className={`group flex cursor-pointer items-center gap-3 rounded-xl px-3 py-2.5 hover:bg-paper ${
        indent ? 'ml-8' : ''
      }`}
    >
      <span onClick={(e) => e.stopPropagation()}>
        <Check
          state={checked ? 'on' : 'off'}
          label={`Select ${title}`}
          onClick={() => onToggle(item.id)}
        />
      </span>
      <span className="min-w-0">
        <span className="text-[13.5px] font-semibold text-ink">{title}</span>{' '}
        {subtitle && <span className="font-mono text-[11px] text-ink-soft">{subtitle}</span>}
      </span>
      {age && (
        <span
          className={`ml-auto shrink-0 rounded-md px-2 py-0.5 text-[11px] ${
            age.stale ? 'bg-review-bg text-review' : 'bg-safe-bg text-safe'
          }`}
        >
          {age.text}
        </span>
      )}
      <span
        className={`${
          age ? '' : 'ml-auto '
        }flex shrink-0 items-center opacity-0 transition-opacity group-hover:opacity-100`}
      >
        {onExclude && (
          <button
            onClick={(e) => {
              e.stopPropagation()
              onExclude(item)
            }}
            title={excludeTitle ?? 'Exclude from scans'}
            aria-label={excludeTitle ?? 'Exclude from scans'}
            className="rounded-md px-1 text-ink-soft hover:text-ink"
          >
            <Ban size={15} strokeWidth={1.75} />
          </button>
        )}
        <button
          onClick={(e) => {
            e.stopPropagation()
            window.dscan.reveal(item.path)
          }}
          title="Reveal in Finder"
          aria-label="Reveal in Finder"
          className="rounded-md px-1 text-ink-soft hover:text-ink"
        >
          <ExternalLink size={15} strokeWidth={1.75} />
        </button>
      </span>
      <span className="w-16 shrink-0 text-right font-mono text-[12.5px] tnum text-ink-soft">
        {humanBytes(item.bytes)}
      </span>
    </div>
  )
}
