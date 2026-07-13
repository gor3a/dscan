import type { ItemDTO } from '../lib/protocol'
import { humanBytes } from '../lib/format'
import { Check } from './Check'

export function ToolchainRow({
  item,
  checked,
  onToggle,
}: {
  item: ItemDTO
  checked: boolean
  onToggle: (id: string) => void
}) {
  const kept = item.tier === 'KEEP'
  return (
    <div
      onClick={() => !kept && onToggle(item.id)}
      className={`group flex items-center gap-3 rounded-xl px-3 py-2.5 ${
        kept ? 'opacity-70' : 'cursor-pointer hover:bg-paper'
      }`}
    >
      {kept ? (
        <span className="w-[18px] text-center text-[10px] font-bold text-ink-soft">—</span>
      ) : (
        <Check state={checked ? 'on' : 'off'} onClick={() => onToggle(item.id)} />
      )}
      <span className="min-w-0 text-[13.5px] font-semibold text-ink">{item.label}</span>
      <span
        className={`ml-auto shrink-0 rounded-md px-2 py-0.5 text-[11px] ${
          kept ? 'bg-safe-bg text-safe' : 'bg-review-bg text-review'
        }`}
      >
        {kept ? 'KEEP' : 'reclaimable'}
      </span>
      <span className="w-16 shrink-0 text-right font-mono text-[12.5px] tnum text-ink-soft">
        {humanBytes(item.bytes)}
      </span>
    </div>
  )
}
