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

  it('names two items, counts the rest and links to the details', () => {
    const onDetails = vi.fn()
    render(
      <RegrowthBanner
        bytes={6 * GB}
        labels={['Xcode DerivedData', 'npm cache', 'pip cache', 'uv cache']}
        onDetails={onDetails}
      />,
    )
    expect(screen.getByRole('status')).toHaveTextContent(
      '6.0 GB has grown back since you last cleaned — Xcode DerivedData, npm cache and 2 more',
    )
    fireEvent.click(screen.getByRole('button', { name: 'Details' }))
    expect(onDetails).toHaveBeenCalledOnce()
  })

  it('does not say "more" when every item is named', () => {
    render(<RegrowthBanner bytes={GB} labels={['npm cache']} onDetails={() => {}} />)
    expect(screen.getByRole('status')).toHaveTextContent('1.0 GB has grown back since you last cleaned — npm cache')
    expect(screen.getByRole('status')).not.toHaveTextContent('more')
  })
})
