import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { RegrowthBanner } from './RegrowthBanner'

const MB = 1024 ** 2
const GB = 1024 ** 3

describe('RegrowthBanner', () => {
  it('renders nothing below the threshold', () => {
    const { container } = render(<RegrowthBanner bytes={99 * MB} labels={['npm cache']} onDetails={() => {}} />)
    expect(container).toBeEmptyDOMElement()
  })

  it('shows from exactly 100 MiB', () => {
    render(<RegrowthBanner bytes={100 * MB} labels={['npm cache']} onDetails={() => {}} />)
    expect(screen.getByText(/has grown back/)).toBeInTheDocument()
  })

  it('names two items, counts the rest and links to the details', () => {
    const onDetails = vi.fn()
    render(
      <RegrowthBanner
        bytes={6 * GB}
        labels={['Xcode DerivedData', 'npm cache', 'pip cache', 'uv cache']}
        onDetails={onDetails}
      />,
    )
    const text = '6.0 GB has grown back since you cleaned — Xcode DerivedData, npm cache and 2 more'
    expect(screen.getByText(text)).toHaveAttribute('title', text) // the line can be cut off
    expect(screen.queryByRole('status')).not.toBeInTheDocument() // nothing to announce
    fireEvent.click(screen.getByRole('button', { name: 'Details' }))
    expect(onDetails).toHaveBeenCalledOnce()
  })

  it('does not say "more" when every item is named', () => {
    render(<RegrowthBanner bytes={GB} labels={['npm cache']} onDetails={() => {}} />)
    expect(screen.getByText('1.0 GB has grown back since you cleaned — npm cache')).toBeInTheDocument()
  })
})
