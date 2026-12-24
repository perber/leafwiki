import { beforeEach, describe, expect, it, vi } from 'vitest'

const mockFetchWithAuth = vi.fn()
vi.mock('./auth', () => ({
  fetchWithAuth: (...args: unknown[]) => mockFetchWithAuth(...args),
}))

import {
  createShareLink,
  fetchPageShareLinks,
  fetchShareLinksSettings,
  revokeShareLink,
  updateShareLinksSettings,
} from './shareLinks'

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

  it.each([true, false])(
    'PUTs the admin switch (enabled: %s)',
    async (enabled) => {
      mockFetchWithAuth.mockResolvedValueOnce({ enabled })

      await expect(updateShareLinksSettings(enabled)).resolves.toEqual({
        enabled,
      })
      expect(mockFetchWithAuth).toHaveBeenCalledWith(
        '/api/admin/settings/share-links',
        { method: 'PUT', body: JSON.stringify({ enabled }) },
      )
    },
  )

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

  it("lists the page's links", async () => {
    const reply = [{ id: 'l1', pageId: 'page-1', status: 'active' }]
    mockFetchWithAuth.mockResolvedValueOnce(reply)
    const signal = new AbortController().signal

    await expect(fetchPageShareLinks('page-1', signal)).resolves.toEqual(reply)
    expect(mockFetchWithAuth).toHaveBeenCalledWith(
      '/api/pages/page-1/share-links',
      { signal },
    )
  })

  it('revokes a link by its ID', async () => {
    mockFetchWithAuth.mockResolvedValueOnce(null)

    await expect(revokeShareLink('l1')).resolves.toBeUndefined()
    expect(mockFetchWithAuth).toHaveBeenCalledWith('/api/share-links/l1', {
      method: 'DELETE',
    })
  })

  it.each([
    {
      name: 'creating',
      call: () => createShareLink('a/b?c', {}),
      url: '/api/pages/a%2Fb%3Fc/share-links',
    },
    {
      name: 'listing',
      call: () => fetchPageShareLinks('a/b?c'),
      url: '/api/pages/a%2Fb%3Fc/share-links',
    },
    {
      name: 'revoking',
      call: () => revokeShareLink('l/1?x'),
      url: '/api/share-links/l%2F1%3Fx',
    },
  ])('encodes the ID in the path when $name', async ({ call, url }) => {
    mockFetchWithAuth.mockResolvedValueOnce(null)

    await call()

    expect(mockFetchWithAuth).toHaveBeenCalledWith(url, expect.anything())
  })
})
