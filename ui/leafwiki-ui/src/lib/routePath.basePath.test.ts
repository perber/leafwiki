import { describe, expect, it, vi } from 'vitest'
import { toAbsoluteUrl } from './routePath'

vi.mock('@/lib/config', () => ({ BASE_PATH: '/wiki' }))

describe('toAbsoluteUrl under a base path', () => {
  it.each([
    {
      name: 'a route path',
      path: '/p/abc/my-page',
      want: '/wiki/p/abc/my-page',
    },
    { name: 'a share link', path: '/s/tok', want: '/wiki/s/tok' },
  ])('puts the origin and the base path before $name', ({ path, want }) => {
    expect(toAbsoluteUrl(path)).toBe(`${window.location.origin}${want}`)
  })
})
