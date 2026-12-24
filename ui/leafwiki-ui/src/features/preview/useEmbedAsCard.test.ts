import { renderHook } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useEmbedAsCard } from './useEmbedAsCard'

let mockIsMobile = false

vi.mock('@/lib/useIsMobile', () => ({
  useIsMobile: () => mockIsMobile,
}))

describe('useEmbedAsCard', () => {
  it.each([
    ['desktop, same origin', false, '/assets/a.pdf', false],
    ['desktop, other origin', false, 'https://example.com/a.pdf', true],
    ['mobile, same origin', true, '/assets/a.pdf', true],
    ['mobile, other origin', true, 'https://example.com/a.pdf', true],
  ])('%s', (_name, isMobile, src, expected) => {
    mockIsMobile = isMobile
    const { result } = renderHook(() => useEmbedAsCard(src))
    expect(result.current).toBe(expected)
  })
})
