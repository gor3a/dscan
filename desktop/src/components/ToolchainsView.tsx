import type { ItemDTO } from '../lib/protocol'
import { humanBytes } from '../lib/format'
import { ToolchainRow } from './ToolchainRow'

export function ToolchainsView({
  items,
  selection,
  onToggle,
}: {
  items: ItemDTO[]
  selection: Set<string>
  onToggle: (id: string) => void
}) {
  const groups = new Map<string, ItemDTO[]>()
  for (const i of items) {
    const k = i.kind ?? 'Toolchain'
    groups.set(k, [...(groups.get(k) ?? []), i])
  }
  const reclaimable = items.filter((i) => i.tier !== 'KEEP').reduce((n, i) => n + i.bytes, 0)

  return (
    <div className="flex-1 overflow-y-auto px-5 pb-6">
      <div className="my-3 rounded-xl border border-line bg-surface px-3 py-2 text-[12.5px] text-ink-soft">
        {humanBytes(reclaimable)} reclaimable across {groups.size} toolchain
        {groups.size === 1 ? '' : 's'} — newest and in-use versions are kept.
      </div>
      {[...groups.entries()].map(([kind, rows]) => {
        const sorted = [...rows].sort((a, b) => b.bytes - a.bytes)
        const keptCount = rows.filter((i) => i.tier === 'KEEP').length
        const groupReclaim = rows.filter((i) => i.tier !== 'KEEP').reduce((n, i) => n + i.bytes, 0)
        return (
          <section key={kind}>
            <div className="mb-1 mt-3 flex items-center gap-2 text-[11px] font-bold tracking-wider text-ink-soft">
              <span>{kind}</span>
              <span className="font-normal normal-case tracking-normal text-ink-soft/70">
                keeping {keptCount} / {rows.length} · {humanBytes(groupReclaim)} reclaimable
              </span>
            </div>
            {sorted.map((i) => (
              <ToolchainRow key={i.id} item={i} checked={selection.has(i.id)} onToggle={onToggle} />
            ))}
          </section>
        )
      })}
    </div>
  )
}
