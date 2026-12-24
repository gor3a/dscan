import { useState } from 'react'
import { ChevronRight, FolderOpen } from 'lucide-react'
import type { HistoryClean, HistoryDiskPoint, HistorySummary } from '../lib/protocol'
import { humanBytes } from '../lib/format'
import { cleanAmount, day, monthName, outcome, sourceLabel, tabLabel, visibleRegrowth } from '../lib/history'
import { Modal } from './Modal'

const HEAD = 'mb-1.5 mt-6 flex items-baseline gap-2 text-[11px] font-bold tracking-wider text-ink-soft'
const BAR_MAX_PX = 56

// Sparkline of free space over the snapshots, oldest to newest.
function FreeSpace({ points }: { points: HistoryDiskPoint[] }) {
  if (points.length < 2) return null
  const frees = points.map((p) => p.free)
  const min = Math.min(...frees)
  const span = Math.max(...frees) - min || 1
  const path = points
    .map((p, i) => `${((i / (points.length - 1)) * 120).toFixed(1)},${(26 - ((p.free - min) / span) * 24).toFixed(1)}`)
    .join(' ')
  const last = points[points.length - 1]
  return (
    <>
      <div className={HEAD}>FREE SPACE</div>
      <div className="flex items-center gap-4 rounded-xl border border-line bg-surface px-3 py-2">
        <svg width="120" height="28" viewBox="0 0 120 28" className="shrink-0" aria-hidden="true">
          <polyline points={path} fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinejoin="round" />
        </svg>
        <span className="text-[12.5px] text-ink-soft tnum">
          {humanBytes(last.free)} free of {humanBytes(last.total)} as of the scan on {day(last.at)}
        </span>
      </div>
    </>
  )
}

function CleanDetail({ clean }: { clean: HistoryClean }) {
  const items = clean.items ?? []
  if (items.length === 0) {
    return <p className="px-9 pb-2.5 text-[12px] text-ink-soft">Details are not kept for this clean.</p>
  }
  const more = clean.count - items.length
  return (
    <div className="px-9 pb-2.5">
      {items.map((i, k) => (
        <div key={`${i.path ?? i.label}-${k}`} className="flex items-center gap-3 py-0.5 text-[12px]">
          <span className="min-w-0 flex-1 truncate" title={i.path}>
            <span className="text-ink">{i.label}</span>
            {i.path && <span className="ml-2 font-mono text-[11.5px] text-ink-soft">{i.path}</span>}
          </span>
          <span className="shrink-0 font-mono text-ink tnum">{humanBytes(i.bytes)}</span>
          {i.err && (
            <span className="max-w-[40%] truncate text-review" title={i.err}>
              {i.err}
            </span>
          )}
          <span className={`w-20 shrink-0 text-right ${i.err ? 'text-review' : 'text-ink-soft'}`} title={i.err}>
            {outcome(i)}
          </span>
        </div>
      ))}
      {more > 0 && <p className="pt-1 text-[12px] text-ink-soft">and {more} more</p>}
    </div>
  )
}

// One key per clean. Two cleans of the same second can look identical, so
// repeats are numbered, from the oldest up: a new clean is prepended while the
// view is open and must not shift the others.
function cleanKeys(recent: HistoryClean[]): string[] {
  const seen = new Map<string, number>()
  return recent
    .map((c) => `${c.at}-${c.source}-${c.tab}-${c.count}`)
    .reverse()
    .map((base) => {
      const n = seen.get(base) ?? 0
      seen.set(base, n + 1)
      return `${base}-${n}`
    })
    .reverse()
}

export function HistoryView({
  history,
  excludes,
  onReveal,
  onClear,
}: {
  history: HistorySummary
  excludes: string[]
  onReveal: (path: string) => void
  onClear: () => void
}) {
  const [open, setOpen] = useState<string | null>(null)
  const [confirming, setConfirming] = useState(false)
  const months = history.months ?? []
  const disk = history.disk ?? []
  const recent = history.recent ?? []
  const keys = cleanKeys(recent)
  const regrown = visibleRegrowth(history, excludes)
  // The engine lists only the largest rows but totals them all.
  const listed = (history.regrowth.items ?? []).reduce((n, i) => n + i.bytes, 0)
  const cut = history.regrowth.bytes > listed

  if (history.cleans === 0 && disk.length === 0 && regrown.items.length === 0) {
    return (
      <section aria-label="History" className="flex flex-1 items-center justify-center text-[13px] text-ink-soft">
        Nothing yet. Cleans and scans will show up here.
      </section>
    )
  }

  const peak = Math.max(1, ...months.map((m) => m.freed + m.trashed))

  return (
    <section aria-label="History" className="flex-1 overflow-y-auto px-7 pb-6">
      <header className="rise pt-6">
        <h1 className="font-display text-[34px] leading-none tracking-tight text-ink">
          <span className="tnum">{humanBytes(history.freed + history.trashed)}</span> freed
        </h1>
        <p className="mt-1 text-sm text-ink-soft">
          {history.cleans} clean{history.cleans === 1 ? '' : 's'}
          {history.since ? ` since ${day(history.since)}` : ''}
          {history.trashed > 0 && ` · ${humanBytes(history.trashed)} of it went to the Trash`}
        </p>
      </header>

      {months.length > 0 && (
        <div role="list" aria-label="Freed per month" className="mt-4 flex h-20 items-end gap-1.5">
          {months.map((m) => {
            const v = m.freed + m.trashed
            return (
              <div
                key={m.start}
                role="listitem"
                aria-label={`${monthName(m.start, 'long')}: ${humanBytes(v)}`}
                className="flex flex-1 flex-col items-center gap-1"
                title={`${monthName(m.start)}: ${humanBytes(v)}`}
              >
                <div
                  aria-hidden="true"
                  className="w-full rounded-t bg-accent"
                  style={{ height: Math.max(2, Math.round((v / peak) * BAR_MAX_PX)), opacity: v > 0 ? 1 : 0.15 }}
                />
                <span aria-hidden="true" className="text-[10px] leading-none text-ink-soft">{monthName(m.start)[0]}</span>
              </div>
            )
          })}
        </div>
      )}

      {regrown.items.length > 0 && (
        <div role="group" aria-label="Grown back">
          <div className={HEAD}>
            <span>GROWN BACK</span>
            <span className="font-normal normal-case tracking-normal text-ink-soft/80">
              {humanBytes(regrown.bytes)} since you cleaned
              {cut && ` · largest ${regrown.items.length} shown`}
            </span>
          </div>
          <div className="rounded-xl border border-line bg-surface px-3 py-1.5">
            {regrown.items.map((i) => (
              <div key={i.path} className="flex items-center gap-3 py-1 text-[12.5px]">
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-semibold text-ink">{i.label}</span>
                  <span className="block truncate font-mono text-[11px] text-ink-soft" title={i.path}>
                    {i.path}
                  </span>
                  <span className="block truncate text-[11.5px] text-ink-soft">
                    cleaned {day(i.cleanedAt)} · was {humanBytes(i.cleanedBytes)}
                  </span>
                </span>
                <span className="shrink-0 font-mono text-ink tnum">{humanBytes(i.bytes)}</span>
                <button
                  onClick={() => onReveal(i.path)}
                  aria-label={`Show ${i.label}`}
                  title="Show in file manager"
                  className="shrink-0 text-ink-soft hover:text-ink"
                >
                  <FolderOpen size={14} strokeWidth={1.75} />
                </button>
              </div>
            ))}
          </div>
          {history.regrowth.asOf ? (
            <p className="mt-1 text-[11.5px] text-ink-soft">As of the scan on {day(history.regrowth.asOf)}.</p>
          ) : null}
        </div>
      )}

      <FreeSpace points={disk} />

      {recent.length > 0 && (
        <>
          <div className={HEAD}>CLEANS</div>
          {recent.map((c, i) => {
            const key = keys[i]
            return (
              <div key={key} className="mb-1.5 rounded-xl border border-line bg-surface">
                <button
                  onClick={() => setOpen(open === key ? null : key)}
                  aria-expanded={open === key}
                  className="flex w-full items-center gap-3 px-3 py-2 text-left text-[12.5px]"
                >
                  <ChevronRight
                    size={14}
                    strokeWidth={1.75}
                    className={`shrink-0 text-ink-soft transition-transform ${open === key ? 'rotate-90' : ''}`}
                  />
                  <span className="w-24 shrink-0 text-ink-soft">{day(c.at)}</span>
                  <span className="w-20 shrink-0 text-ink-soft">{sourceLabel(c.source)}</span>
                  <span className="w-24 shrink-0 text-ink">{tabLabel(c.tab)}</span>
                  <span className="min-w-0 flex-1 truncate font-semibold text-ink">{cleanAmount(c)}</span>
                  <span className="shrink-0 text-ink-soft tnum">
                    {c.count} item{c.count === 1 ? '' : 's'}
                  </span>
                </button>
                {open === key && <CleanDetail clean={c} />}
              </div>
            )
          })}
        </>
      )}

      <div className="mt-5 flex justify-end">
        <button
          onClick={() => setConfirming(true)}
          className="rounded-lg border border-line px-3 py-1.5 text-[12.5px] font-semibold text-ink-soft hover:text-ink"
        >
          Clear history…
        </button>
      </div>

      {confirming && (
        <Modal onClose={() => setConfirming(false)} labelledBy="clear-history-title">
          <h2 id="clear-history-title" className="font-display text-xl text-ink">Clear history?</h2>
          <p className="mt-2 text-[13px] text-ink-soft">
            This forgets the log of past cleans and scans. No files are touched.
          </p>
          <div className="mt-5 flex gap-2">
            <button
              onClick={() => setConfirming(false)}
              className="flex-1 rounded-xl border border-line px-4 py-2.5 font-semibold text-ink"
            >
              Cancel
            </button>
            <button
              onClick={() => {
                setConfirming(false)
                onClear()
              }}
              className="flex-1 rounded-xl bg-accent px-4 py-2.5 font-semibold text-white"
            >
              Clear history
            </button>
          </div>
        </Modal>
      )}
    </section>
  )
}
