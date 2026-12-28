import { useEffect, type ReactNode } from 'react'

export function Modal({
  onClose,
  children,
  wide,
  labelledBy,
}: {
  onClose: () => void
  children: ReactNode
  wide?: boolean
  labelledBy?: string
}) {
  // Capture phase + stopPropagation: while a modal is open, Esc closes only the
  // modal (App's own Esc handler, which cancels scans, must not also fire).
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      e.preventDefault()
      e.stopPropagation()
      onClose()
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [onClose])

  return (
    <div
      className="fixed inset-0 z-30 flex items-center justify-center bg-black/30 p-6"
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby={labelledBy}
        className={`w-full ${wide ? 'max-w-2xl' : 'max-w-sm'} rounded-2xl border border-line bg-surface p-6 shadow-card`}
        onClick={(e) => e.stopPropagation()}
      >
        {children}
      </div>
    </div>
  )
}
