import { RotateCcw } from 'lucide-react'
import { humanBytes } from '../lib/format'
import { REGROWTH_BANNER_MIN } from '../lib/history'

// One line under the hero bar on Clean up: how much of what was cleaned is
// back. The regrown items are ordinary SAFE rows in the list below, already
// selected, so the banner explains the number and offers no action of its own.
export function RegrowthBanner({
  bytes,
  labels,
  onDetails,
}: {
  bytes: number
  labels: string[] // largest first
  onDetails: () => void
}) {
  if (bytes < REGROWTH_BANNER_MIN) return null
  const named = labels.slice(0, 2).join(', ')
  const more = labels.length - 2
  return (
    <div className="mx-5 mb-3 flex items-center gap-2 rounded-xl border border-line bg-review-bg px-3 py-2 text-[12.5px] text-review">
      <RotateCcw size={14} strokeWidth={1.75} className="shrink-0" />
      <span role="status" className="min-w-0 truncate">
        {humanBytes(bytes)} has grown back since you last cleaned
        {named && ` — ${named}`}
        {more > 0 && ` and ${more} more`}
      </span>
      <button onClick={onDetails} className="ml-auto shrink-0 font-semibold underline underline-offset-4">
        Details
      </button>
    </div>
  )
}
