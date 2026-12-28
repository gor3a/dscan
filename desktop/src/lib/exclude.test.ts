import { describe, it, expect } from 'vitest'
import { isExcluded, coversExcluded, excludeTargetFor } from './exclude'
import type { ItemDTO } from './protocol'

const base: ItemDTO = {
  id: '',
  path: '',
  label: 'x',
  bytes: 1,
  category: 'Caches',
  tier: 'SAFE',
  method: 'remove',
  source: 'catalog',
  selectable: true,
}

describe('isExcluded', () => {
  it('matches exact and descendants, not sibling prefixes', () => {
    const ex = ['/a/b']
    expect(isExcluded('/a/b', ex)).toBe(true)
    expect(isExcluded('/a/b/c', ex)).toBe(true)
    expect(isExcluded('/a/bc', ex)).toBe(false)
    expect(isExcluded('/a', [])).toBe(false)
  })
})

describe('coversExcluded', () => {
  it('is true when an exclude equals or sits inside the path', () => {
    expect(coversExcluded('/a/cache', ['/a/cache/keep'])).toBe(true)
    expect(coversExcluded('/a/cache', ['/a/cache'])).toBe(true)
  })

  it('ignores siblings with a shared prefix, parents, empty excludes and path-less items', () => {
    expect(coversExcluded('/a/cache', ['/a/cache-old/x'])).toBe(false)
    expect(coversExcluded('/a/cache', ['/a'])).toBe(false)
    expect(coversExcluded('/a/cache', [''])).toBe(false)
    expect(coversExcluded('/a/cache', [])).toBe(false)
    expect(coversExcluded('', ['/a'])).toBe(false)
  })
})

describe('excludeTargetFor', () => {
  it('uses the project dir for project items, the path otherwise', () => {
    expect(
      excludeTargetFor({ ...base, path: '/u/dev/app/node_modules', kind: 'node_modules' }),
    ).toBe('/u/dev/app')
    expect(excludeTargetFor({ ...base, path: '/u/.npm' })).toBe('/u/.npm')
  })

  it('prefers the engine-resolved project root over the artifact parent', () => {
    expect(
      excludeTargetFor({
        ...base,
        path: '/u/dev/mono/packages/x/dist',
        kind: 'dist',
        project: '/u/dev/mono',
      }),
    ).toBe('/u/dev/mono')
  })
})
