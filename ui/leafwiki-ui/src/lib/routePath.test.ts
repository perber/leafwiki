import { describe, expect, it } from 'vitest'
import { toAbsoluteUrl } from './routePath'

describe('toAbsoluteUrl without a base path', () => {
  it.each([
    { name: 'a route path', path: '/p/abc/my-page', want: '/p/abc/my-page' },
    { name: 'a path without a leading slash', path: 's/tok', want: '/s/tok' },
  ])('puts the origin before $name', ({ path, want }) => {
    expect(toAbsoluteUrl(path)).toBe(`${window.location.origin}${want}`)
  })
})
