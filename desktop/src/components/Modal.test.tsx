import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { Modal } from './Modal'

describe('Modal', () => {
  it('is an accessible dialog', () => {
    render(
      <Modal onClose={() => {}} labelledBy="t">
        <h2 id="t">Title</h2>
      </Modal>,
    )
    const d = screen.getByRole('dialog', { name: 'Title' })
    expect(d).toHaveAttribute('aria-modal', 'true')
  })

  it('closes on Escape without letting other Esc handlers run', () => {
    const onClose = vi.fn()
    const other = vi.fn()
    window.addEventListener('keydown', other)
    render(
      <Modal onClose={onClose}>
        <p>x</p>
      </Modal>,
    )
    fireEvent.keyDown(document.body, { key: 'Escape' })
    expect(onClose).toHaveBeenCalledTimes(1)
    expect(other).not.toHaveBeenCalled()
    window.removeEventListener('keydown', other)
  })

  it('ignores other keys and stops listening after unmount', () => {
    const onClose = vi.fn()
    const { unmount } = render(
      <Modal onClose={onClose}>
        <p>x</p>
      </Modal>,
    )
    fireEvent.keyDown(document.body, { key: 'Enter' })
    expect(onClose).not.toHaveBeenCalled()
    unmount()
    fireEvent.keyDown(document.body, { key: 'Escape' })
    expect(onClose).not.toHaveBeenCalled()
  })

  it('closes on outside click but not on content click', () => {
    const onClose = vi.fn()
    render(
      <Modal onClose={onClose}>
        <p>inside</p>
      </Modal>,
    )
    fireEvent.click(screen.getByText('inside'))
    expect(onClose).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('dialog').parentElement as HTMLElement)
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('uses the wide width when asked', () => {
    render(
      <Modal onClose={() => {}} wide>
        <p>x</p>
      </Modal>,
    )
    expect(screen.getByRole('dialog').className).toContain('max-w-2xl')
  })
})
