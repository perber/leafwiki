import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from './auth'
import { ApiLocalizedError } from './errors'
import { fetchSharedPage, type SharedPage } from './shared'

const sharedPage: SharedPage = {
  id: 'page-1',
  title: 'Shared',
  kind: 'page',
  content: '# Shared',
  updatedAt: '2026-12-01T10:00:00Z',
  links: [{ kind: 'href', target: 'child', pageId: 'page-2' }],
}

function jsonResponse(status: number, body: unknown) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('fetchSharedPage', () => {
  const fetchMock = vi.fn()

  beforeEach(() => {
    fetchMock.mockReset()
    vi.stubGlobal('fetch', fetchMock)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it.each([
    {
      name: 'the shared page itself without a page id',
      pageId: undefined,
      want: '/api/shared/tok_1-A/page',
    },
    {
      name: 'a page inside the link by id',
      pageId: 'page-2',
      want: '/api/shared/tok_1-A/pages/page-2',
    },
    {
      name: 'an encoded page id',
      pageId: 'a/b?c',
      want: '/api/shared/tok_1-A/pages/a%2Fb%3Fc',
    },
    {
      // Tokens are base64url; anything else must still stay one segment.
      name: 'the shared page of a token that needs encoding',
      token: 'a/b?c#d',
      pageId: undefined,
      want: '/api/shared/a%2Fb%3Fc%23d/page',
    },
  ])('reads $name', async ({ token = 'tok_1-A', pageId, want }) => {
    fetchMock.mockResolvedValueOnce(jsonResponse(200, sharedPage))

    await expect(fetchSharedPage(token, pageId)).resolves.toEqual(sharedPage)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(fetchMock.mock.calls[0][0]).toBe(want)
  })

  // The token is the only authorization: no cookies, no Referer carrying
  // it, never a cached copy (#1252).
  it('sends no credentials, no referrer and bypasses the cache', async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse(200, sharedPage))
    const controller = new AbortController()

    await fetchSharedPage('tok', 'page-1', controller.signal)

    expect(fetchMock.mock.calls[0][1]).toEqual({
      credentials: 'omit',
      referrerPolicy: 'no-referrer',
      cache: 'no-store',
      signal: controller.signal,
    })
  })

  it('defaults links to an empty list', async () => {
    const { links, ...withoutLinks } = sharedPage
    void links
    fetchMock.mockResolvedValueOnce(jsonResponse(200, withoutLinks))

    await expect(fetchSharedPage('tok')).resolves.toMatchObject({ links: [] })
  })

  it('throws the localized error of an error body', async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse(429, {
        error: {
          code: 'share_link_too_many_attempts',
          message: 'Too many',
          template: 'too many',
        },
      }),
    )

    const err = await fetchSharedPage('tok').catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiLocalizedError)
    expect((err as ApiLocalizedError).code).toBe('share_link_too_many_attempts')
  })

  it('throws an ApiError with the status for a body without error code, never the URL', async () => {
    fetchMock.mockResolvedValueOnce(
      new Response('404 page not found', {
        status: 404,
      }),
    )

    const err = await fetchSharedPage('secret-token').catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).status).toBe(404)
    expect((err as ApiError).message).not.toContain('secret-token')
  })
})
