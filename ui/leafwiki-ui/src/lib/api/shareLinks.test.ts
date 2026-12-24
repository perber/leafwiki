import { beforeEach, describe, expect, it, vi } from 'vitest'

const mockFetchWithAuth = vi.fn()
vi.mock('./auth', () => ({
  fetchWithAuth: (...args: unknown[]) => mockFetchWithAuth(...args),
}))

import { createShareLink, fetchShareLinksSettings } from './shareLinks'

describe('shareLinks API', () => {
  beforeEach(() => {
    mockFetchWithAuth.mockReset()
  })

  it('reads the settings from the share link slice', async () => {
    const reply = { enabled: true, envManaged: false }
    mockFetchWithAuth.mockResolvedValueOnce(reply)
    const signal = new AbortController().signal

    await expect(fetchShareLinksSettings(signal)).resolves.toEqual(reply)
    expect(mockFetchWithAuth).toHaveBeenCalledWith(
      '/api/share-links/settings',
      { signal },
    )
  })

  it.each([
    { name: 'a single page that never expires', input: {} },
    {
      name: 'a confirmed subtree with an expiry',
      input: {
        includeChildren: true,
        confirmSubtree: true,
        expiresAt: '2026-12-31T23:59:59.000Z',
      },
    },
  ])('POSTs $name for the page', async ({ input }) => {
    const reply = { link: { id: 'l1' }, token: 'tok' }
    mockFetchWithAuth.mockResolvedValueOnce(reply)

    await expect(createShareLink('page-1', input)).resolves.toEqual(reply)
    expect(mockFetchWithAuth).toHaveBeenCalledWith(
      '/api/pages/page-1/share-links',
      { method: 'POST', body: JSON.stringify(input) },
    )
  })
})
