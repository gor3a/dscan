import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { ToolchainsView } from './ToolchainsView'
import type { ItemDTO } from '../lib/protocol'

const v = (id: string, kind: string, label: string, tier: 'KEEP' | 'REVIEW', bytes: number): ItemDTO => ({
  id,
  path: id,
  label,
  bytes,
  category: 'Toolchains',
  tier,
  method: 'trash',
  source: 'heuristic',
  selectable: tier !== 'KEEP',
  kind,
})

describe('ToolchainsView', () => {
  it('groups versions by toolchain and shows a reclaimable summary', () => {
    const items = [
      v('ndk-28', 'Android NDK', '28.2.13676358', 'KEEP', 3_000_000_000),
      v('ndk-25', 'Android NDK', '25.1.8937393', 'REVIEW', 2_000_000_000),
      v('nvm-20', 'nvm (Node)', 'v20.19.4', 'KEEP', 1_600_000_000),
    ]
    render(<ToolchainsView items={items} selection={new Set()} onToggle={() => {}} />)

    expect(screen.getByText('Android NDK')).toBeInTheDocument()
    expect(screen.getByText('nvm (Node)')).toBeInTheDocument()
    expect(screen.getByText('28.2.13676358')).toBeInTheDocument()
    expect(screen.getByText('25.1.8937393')).toBeInTheDocument()
    expect(screen.getAllByText('KEEP').length).toBeGreaterThanOrEqual(2)
  })
})
