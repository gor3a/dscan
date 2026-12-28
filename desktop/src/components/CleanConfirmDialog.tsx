import { useEffect, useMemo, useState } from 'react'
import type { CleanPlanState } from '../state'
import { humanBytes } from '../lib/format'
import { splitDir } from '../lib/projects'
import { Modal } from './Modal'

// If the plan has not completed after this long the sidecar is presumed dead
// (the engine always finishes a plan within its own budget).
const FAIL_AFTER_MS = 15_000

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

const baseName = (path: string) => path.slice(path.lastIndexOf('/') + 1)

const btn = 'flex-1 rounded-xl px-4 py-2.5 font-semibold'

const noLongerInScope = (n: number) =>
  `${plural(n, 'selected item')} ${n === 1 ? 'is' : 'are'} no longer in the scan and will be skipped`

export function CleanConfirmDialog({
  plan,
  hiddenIds,
  onCancel,
  onConfirm,
}: {
  plan: CleanPlanState
  hiddenIds: Set<string>
  onCancel: () => void
  onConfirm: (ids: string[]) => void
}) {
  const [timedOut, setTimedOut] = useState(false)
  useEffect(() => {
    if (plan.done) return
    const t = setTimeout(() => setTimedOut(true), FAIL_AFTER_MS)
    return () => clearTimeout(t)
  }, [plan.done])

  const projects = useMemo(() => {
    const by = new Map<
      string,
      { dir: string; name: string; parent: string; kinds: string[]; count: number; bytes: number; hidden: number }
    >()
    for (const i of plan.items) {
      let p = by.get(i.project)
      if (!p) {
        p = { dir: i.project, ...splitDir(i.project), kinds: [], count: 0, bytes: 0, hidden: 0 }
        by.set(i.project, p)
      }
      const kind = baseName(i.path)
      if (!p.kinds.includes(kind)) p.kinds.push(kind)
      p.count++
      p.bytes += i.bytes
      if (hiddenIds.has(i.id)) p.hidden++
    }
    return [...by.values()].sort((a, b) => b.bytes - a.bytes)
  }, [plan.items, hiddenIds])

  const projectOf = useMemo(() => new Map(plan.items.map((i) => [i.id, i.project])), [plan.items])

  const total = plan.items.reduce((n, i) => n + i.bytes, 0)
  const failed = !plan.done && timedOut
  const empty = plan.itemsReceived && plan.done && plan.items.length === 0
  const canDelete = plan.itemsReceived && plan.done && plan.items.length > 0

  const dirtyCount = projects.filter((p) => plan.git[p.dir] === 'dirty').length
  const pidCount = new Set(plan.procs.map((p) => p.pid)).size
  const checking = plan.itemsReceived && !plan.done && (!plan.gitReceived || plan.procsStatus === 'pending')
  const procsNote =
    plan.procsStatus === 'unavailable' || (plan.procsStatus === 'timedOut' && plan.procs.length === 0)
      ? "Couldn't check which processes are using these files"
      : plan.procsStatus === 'timedOut'
        ? 'Process list may be incomplete'
        : null
  const unknownCount = projects.filter((p) => plan.git[p.dir] === 'unknown').length
  const gitNote =
    plan.done && !plan.gitReceived
      ? "Couldn't check git status"
      : unknownCount > 0
        ? `Couldn't check git status for ${plural(unknownCount, 'project')}`
        : null

  if (failed || empty) {
    return (
      <Modal onClose={onCancel} wide labelledBy="clean-confirm-title">
        <h2 id="clean-confirm-title" className="font-display text-xl text-ink">
          {failed ? "Couldn't prepare the preview" : 'Nothing to delete'}
        </h2>
        <p className="mt-2 text-[13px] text-ink-soft">
          {failed
            ? 'The scanner did not respond. Close this and try again.'
            : 'None of the selected items are in the scan any more. Rescan and select again.'}
        </p>
        {plan.missing > 0 && !failed && (
          <p className="mt-2 text-[13px] text-ink-soft">{noLongerInScope(plan.missing)}</p>
        )}
        <div className="mt-5 flex">
          <button autoFocus onClick={onCancel} className={`${btn} border border-line text-ink`}>
            Close
          </button>
        </div>
      </Modal>
    )
  }

  return (
    <Modal onClose={onCancel} wide labelledBy="clean-confirm-title">
      <h2 id="clean-confirm-title" className="font-display text-xl text-ink">
        {plan.itemsReceived
          ? `Permanently delete ${plural(plan.items.length, 'artifact')}?`
          : 'Checking what will be deleted…'}
      </h2>
      {plan.itemsReceived && (
        <p className="mt-2 text-[13px] text-ink-soft">
          {`Frees ~${humanBytes(total)} across ${plural(projects.length, 'project')}. Files are deleted, not moved to the Trash. This can't be undone.`}
        </p>
      )}
      {plan.missing > 0 && plan.itemsReceived && (
        <p className="mt-2 text-[13px] text-review">{noLongerInScope(plan.missing)}</p>
      )}

      {checking && (
        <p className="mt-2 text-[12.5px] text-ink-soft">Checking git status and running processes…</p>
      )}
      {(dirtyCount > 0 || pidCount > 0) && (
        <div className="mt-3 space-y-1 rounded-xl bg-review-bg px-3 py-2 text-[12.5px] text-review">
          {dirtyCount > 0 && (
            <p>{`${plural(dirtyCount, 'project')} ${dirtyCount === 1 ? 'has' : 'have'} uncommitted changes`}</p>
          )}
          {pidCount > 0 && (
            <>
              <p>{`${pidCount} ${pidCount === 1 ? 'process is' : 'processes are'} using these files`}</p>
              <p>Deleting files that running programs have open can crash them or make them recreate the files.</p>
            </>
          )}
        </div>
      )}
      {procsNote && <p className="mt-2 text-[12.5px] text-ink-soft">{procsNote}</p>}
      {gitNote && <p className="mt-2 text-[12.5px] text-ink-soft">{gitNote}</p>}

      {plan.itemsReceived && (
        <ul className="mt-4 max-h-72 overflow-y-auto rounded-xl border border-line">
          {projects.map((p) => (
            <li key={p.dir} className="flex items-center gap-3 border-b border-line px-3 py-2 last:border-b-0">
              <span className="min-w-0 flex-1">
                <span className="text-[13.5px] font-semibold text-ink">{p.name}</span>{' '}
                <span className="font-mono text-[11px] text-ink-soft">{p.parent}</span>
                <span className="ml-2 inline-flex gap-1 align-middle">
                  {p.kinds.map((k) => (
                    <span key={k} className="rounded-md bg-paper px-1.5 py-0.5 font-mono text-[10.5px] text-ink-soft">
                      {k}
                    </span>
                  ))}
                </span>
                {p.hidden > 0 && (
                  <span className="ml-2 rounded-md bg-review-bg px-1.5 py-0.5 text-[10.5px] text-review">
                    {`${p.hidden} hidden by filter`}
                  </span>
                )}
                {plan.git[p.dir] === 'dirty' && (
                  <span className="ml-2 rounded-md bg-review-bg px-1.5 py-0.5 text-[10.5px] text-review">
                    uncommitted changes
                  </span>
                )}
                {plan.git[p.dir] === 'unknown' && (
                  <span className="ml-2 rounded-md bg-paper px-1.5 py-0.5 text-[10.5px] text-ink-soft">
                    git not checked
                  </span>
                )}
              </span>
              <span className="shrink-0 text-[11px] text-ink-soft">{plural(p.count, 'artifact')}</span>
              <span className="w-16 shrink-0 text-right font-mono text-[12.5px] tnum text-ink-soft">
                {humanBytes(p.bytes)}
              </span>
            </li>
          ))}
        </ul>
      )}

      {plan.procs.length > 0 && (
        <ul className="mt-3 max-h-40 overflow-y-auto rounded-xl border border-line">
          {plan.procs.map((p) => (
            <li
              key={`${p.pid}-${p.itemId}`}
              className="border-b border-line px-3 py-1.5 font-mono text-[11.5px] text-ink-soft last:border-b-0"
            >
              {`${p.name} (${p.pid}) · ${p.fd === 'cwd' ? 'working directory' : 'open file'} · ${splitDir(projectOf.get(p.itemId) ?? '').name}`}
            </li>
          ))}
        </ul>
      )}

      <div className="mt-5 flex gap-2">
        <button autoFocus onClick={onCancel} className={`${btn} border border-line text-ink`}>
          Cancel
        </button>
        <button
          disabled={!canDelete}
          onClick={() => onConfirm(plan.items.map((i) => i.id))}
          className={`${btn} bg-[#b91c1c] text-white disabled:opacity-40`}
        >
          {canDelete ? `Delete permanently (${humanBytes(total)})` : 'Delete permanently'}
        </button>
      </div>
    </Modal>
  )
}
