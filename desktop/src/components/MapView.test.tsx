import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { MapView } from './MapView'
import type { TreeNode } from '../lib/protocol'

const tree: TreeNode = {
  name: 'home',
  path: '/h',
  bytes: 100,
  dir: true,
  children: [{ name: 'cache', path: '/h/cache', bytes: 100, dir: false }],
}

function renderMap(excludes: string[]) {
  const onTrash = vi.fn()
  render(
    <MapView
      tree={tree}
      scanning={false}
      scanned={0}
      bytes={0}
      root="/h"
      onChangeFolder={() => {}}
      onReveal={() => {}}
      onExclude={() => {}}
      onTrash={onTrash}
      excludes={excludes}
    />,
  )
  fireEvent.click(screen.getByTitle(/^\/h\/cache/))
  return onTrash
}

describe('MapView trash', () => {
  it('is enabled when no exclude touches the tile', () => {
    renderMap(['/other'])
    expect(screen.getByRole('button', { name: /Move to Trash/ })).toBeEnabled()
  })

  it.each([['inside', '/h/cache/keep'], ['under', '/h']])(
    'is disabled with a reason when an exclude is %s the tile',
    (_n, ex) => {
      const onTrash = renderMap([ex])
      const btn = screen.getByRole('button', { name: /Move to Trash/ })
      expect(btn).toBeDisabled()
      expect(btn).toHaveAttribute('title', expect.stringMatching(/excluded/))
      fireEvent.click(btn)
      expect(onTrash).not.toHaveBeenCalled()
    },
  )
})
