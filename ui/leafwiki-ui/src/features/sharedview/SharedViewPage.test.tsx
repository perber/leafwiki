import '@/lib/i18n'
import { useBrandingStore } from '@/stores/branding'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import SharedViewPage from './SharedViewPage'
import { useSharedViewStore } from './sharedViewStore'

// Every render of the Markdown preview with the route it rendered under, so
// a test can see the very first commit after a navigation, before any effect
// has run.
const previewRenders = vi.hoisted(() => ({
  pathname: (): string => '',
  log: [] as { content: string; pathname: string }[],
}))
vi.mock('@/features/preview/MarkdownPreview', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/features/preview/MarkdownPreview')>()
  const Preview = actual.default
  return {
    default: (props: Parameters<typeof Preview>[0]) => {
      previewRenders.log.push({
        content: props.content,
        pathname: previewRenders.pathname(),
      })
      return <Preview {...props} />
    },
  }
})

const TOKEN = 'secret_Token-123'

type Reply = { status: number; body: unknown }

const pages: Record<string, Reply> = {
  '/page': {
    status: 200,
    body: {
      id: 'root',
      title: 'Shared Root',
      kind: 'page',
      content: 'Root text with a [child](child).',
      updatedAt: '2026-12-01T10:00:00Z',
      links: [{ kind: 'href', target: 'child', pageId: 'child-id' }],
    },
  },
  '/pages/child-id': {
    status: 200,
    body: {
      id: 'child-id',
      title: 'Shared Child',
      kind: 'page',
      content: 'Child text.',
      updatedAt: '2026-12-01T10:00:00Z',
      links: [],
    },
  },
}

const fetchMock = vi.fn(
  async (input: RequestInfo | URL, init?: RequestInit) => {
    void init
    const url = String(input)
    const prefix = `/api/shared/${TOKEN}`
    const reply = url.startsWith(prefix)
      ? pages[url.slice(prefix.length)]
      : null
    const { status, body } = reply ?? { status: 404, body: notFoundBody }
    return new Response(JSON.stringify(body), {
      status,
      headers: { 'Content-Type': 'application/json' },
    })
  },
)

const notFoundBody = {
  error: {
    code: 'share_link_not_found',
    message: 'Share link not found',
    template: 'share link not found',
  },
}

function renderAt(path: string) {
  const router = createMemoryRouter(
    [{ path: '/s/:token/:pageId?', element: <SharedViewPage /> }],
    { initialEntries: [path] },
  )
  previewRenders.pathname = () => router.state.location.pathname
  render(<RouterProvider router={router} />)
  return router
}

describe('SharedViewPage', () => {
  beforeEach(() => {
    fetchMock.mockClear()
    previewRenders.log = []
    vi.stubGlobal('fetch', fetchMock)
    useSharedViewStore.getState().clear()
    useBrandingStore.setState({ siteName: 'Leaf Site' })
    document.title = ''
    window.matchMedia = vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('shows the shared page and titles the document without the token', async () => {
    renderAt(`/s/${TOKEN}`)

    expect(await screen.findByText(/Root text with a/)).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Shared Root' })).toBeVisible()
    expect(document.title).toBe('Shared Root - Leaf Site')
    expect(document.title).not.toContain(TOKEN)
  })

  it('only reads through the share link, without credentials', async () => {
    renderAt(`/s/${TOKEN}`)
    await screen.findByText(/Root text with a/)

    expect(fetchMock).toHaveBeenCalled()
    for (const [input, init] of fetchMock.mock.calls) {
      expect(String(input)).toMatch(/^\/api\/shared\//)
      expect(init).toMatchObject({
        credentials: 'omit',
        referrerPolicy: 'no-referrer',
        cache: 'no-store',
      })
    }
  })

  it('opens a linked page inside the link', async () => {
    const router = renderAt(`/s/${TOKEN}`)
    const link = await screen.findByRole('link', { name: 'child' })

    await userEvent.click(link)

    expect(await screen.findByText('Child text.')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe(`/s/${TOKEN}/child-id`)
    expect(String(fetchMock.mock.calls.at(-1)?.[0])).toBe(
      `/api/shared/${TOKEN}/pages/child-id`,
    )
  })

  it('reads the page in the address bar', async () => {
    renderAt(`/s/${TOKEN}/child-id`)

    expect(await screen.findByText('Child text.')).toBeInTheDocument()
  })

  it.each([
    {
      name: 'an unknown or revoked link',
      reply: { status: 404, body: notFoundBody },
      text: /expired or been revoked/,
    },
    {
      name: 'a 404 without an error code',
      reply: { status: 404, body: 'not found' },
      text: /expired or been revoked/,
    },
    {
      name: 'too many failed attempts',
      reply: {
        status: 429,
        body: {
          error: {
            code: 'share_link_too_many_attempts',
            message: 'Too many',
            template: 'too many',
          },
        },
      },
      text: /Too many invalid links/,
    },
    {
      name: 'a restore in progress',
      reply: {
        status: 503,
        body: {
          error: {
            code: 'share_link_store_unavailable',
            message: 'Unavailable',
            template: 'unavailable',
          },
        },
      },
      text: /being restored/,
    },
    {
      name: 'a server error',
      reply: {
        status: 500,
        body: {
          error: {
            code: 'share_link_internal_error',
            message: 'Internal server error',
            template: 'internal server error',
          },
        },
      },
      text: /could not be loaded/,
    },
  ])('shows the unavailable state for $name', async ({ reply, text }) => {
    pages['/pages/broken'] = reply
    try {
      renderAt(`/s/${TOKEN}/broken`)

      expect(await screen.findByText(text)).toBeInTheDocument()
      expect(
        screen.getByRole('heading', { name: "This link isn't available" }),
      ).toBeInTheDocument()
      expect(document.body.innerHTML).not.toContain(TOKEN)
      expect(document.title).toBe('Leaf Site')
    } finally {
      delete pages['/pages/broken']
    }
  })

  it('sanitizes script and event handlers in shared content', async () => {
    pages['/pages/xss'] = {
      status: 200,
      body: {
        id: 'xss',
        title: 'XSS',
        kind: 'page',
        content:
          'Safe text. <script>window.__pwned = 1</script><img src="x" alt="bad" onerror="window.__pwned = 1"><a href="javascript:alert(1)">js</a>',
        updatedAt: '2026-12-01T10:00:00Z',
        links: [],
      },
    }
    try {
      renderAt(`/s/${TOKEN}/xss`)

      await screen.findByText(/Safe text\./)
      expect(document.querySelector('article script')).toBeNull()
      expect(screen.getByAltText('bad')).not.toHaveAttribute('onerror')
      expect(document.querySelector('article a[href^="javascript"]')).toBeNull()
    } finally {
      delete pages['/pages/xss']
    }
  })

  it('shows nothing of the previous page while the next one loads', async () => {
    const router = renderAt(`/s/${TOKEN}`)
    await screen.findByText(/Root text with a/)

    let release: (r: Response) => void = () => {}
    fetchMock.mockImplementationOnce(
      () => new Promise<Response>((resolve) => (release = resolve)),
    )
    await act(() => router.navigate(`/s/${TOKEN}/child-id`))

    expect(screen.queryByText(/Root text with a/)).toBeNull()
    expect(screen.getByText('Loading shared page…')).toBeInTheDocument()
    await act(async () =>
      release(new Response(JSON.stringify(pages['/pages/child-id'].body))),
    )
    expect(await screen.findByText('Child text.')).toBeInTheDocument()
  })

  it('keeps the token out of the store', async () => {
    renderAt(`/s/${TOKEN}`)
    await screen.findByText(/Root text with a/)

    expect(JSON.stringify(useSharedViewStore.getState())).not.toContain(TOKEN)
  })

  it('ignores a slower answer for a page the reader already left', async () => {
    let releaseRoot: (r: Response) => void = () => {}
    fetchMock.mockImplementationOnce(
      () => new Promise<Response>((resolve) => (releaseRoot = resolve)),
    )
    const router = renderAt(`/s/${TOKEN}`)
    await act(() => router.navigate(`/s/${TOKEN}/child-id`))
    await screen.findByText('Child text.')

    await act(async () =>
      releaseRoot(new Response(JSON.stringify(pages['/page'].body))),
    )

    await waitFor(() =>
      expect(screen.getByText('Child text.')).toBeInTheDocument(),
    )
    expect(screen.queryByText(/Root text with a/)).toBeNull()
  })

  // Regression: on a token change the first commit rendered the old page
  // with the new token's resolver, so its images and links pointed at
  // /api/shared/<new token>/assets/<old page id>/… before any effect ran.
  it('never renders a page under another link, not even for one commit', async () => {
    pages['/pages/with-image'] = {
      status: 200,
      body: {
        id: 'with-image',
        title: 'With Image',
        kind: 'page',
        content:
          'Image page. ![Pic](/assets/with-image/pic.png) [child](child)',
        updatedAt: '2026-12-01T10:00:00Z',
        links: [{ kind: 'href', target: 'child', pageId: 'child-id' }],
      },
    }
    try {
      const router = renderAt(`/s/${TOKEN}/with-image`)
      await screen.findByText(/Image page\./)
      const observer = new MutationObserver(() => {})
      observer.observe(document.body, {
        subtree: true,
        childList: true,
        attributes: true,
        attributeFilter: ['src', 'href'],
      })
      previewRenders.log = []

      await act(() => router.navigate('/s/other-token/with-image'))

      const records = observer.takeRecords()
      observer.disconnect()
      expect(previewRenders.log).toEqual([])
      const urls = records.flatMap((r) => {
        const nodes = [r.target, ...Array.from(r.addedNodes)]
        return nodes.flatMap((n) =>
          n instanceof Element
            ? [n, ...Array.from(n.querySelectorAll('[src],[href]'))].flatMap(
                (el) => [el.getAttribute('src'), el.getAttribute('href')],
              )
            : [],
        )
      })
      expect(urls.filter((u) => u?.includes('other-token'))).toEqual([])
      expect(await screen.findByText(/expired or been revoked/)).toBeVisible()
    } finally {
      delete pages['/pages/with-image']
    }
  })

  it('never renders the previous page under the next page id', async () => {
    const router = renderAt(`/s/${TOKEN}`)
    await screen.findByText(/Root text with a/)
    previewRenders.log = []

    await act(() => router.navigate(`/s/${TOKEN}/child-id`))
    await screen.findByText('Child text.')

    expect(previewRenders.log.length).toBeGreaterThan(0)
    expect(
      previewRenders.log.filter((r) => r.pathname === `/s/${TOKEN}/child-id`),
    ).toEqual(
      previewRenders.log.map(() => ({
        content: 'Child text.',
        pathname: `/s/${TOKEN}/child-id`,
      })),
    )
  })

  it('aborts the read of a page the reader left', async () => {
    fetchMock.mockImplementationOnce(() => new Promise<Response>(() => {}))
    const router = renderAt(`/s/${TOKEN}`)
    await act(() => router.navigate(`/s/${TOKEN}/child-id`))
    await screen.findByText('Child text.')

    const [first, second] = fetchMock.mock.calls
    expect(first[1]?.signal?.aborted).toBe(true)
    expect(second[1]?.signal?.aborted).toBe(false)
  })

  it('aborts the read and forgets the page when the view closes', async () => {
    fetchMock.mockImplementationOnce(() => new Promise<Response>(() => {}))
    renderAt(`/s/${TOKEN}`)
    expect(screen.getByText('Loading shared page…')).toBeInTheDocument()

    cleanup()

    expect(fetchMock.mock.calls[0][1]?.signal?.aborted).toBe(true)

    renderAt(`/s/${TOKEN}`)
    await screen.findByText(/Root text with a/)

    cleanup()

    expect(useSharedViewStore.getState()).toMatchObject({
      status: 'loading',
      page: null,
    })
  })

  it('reads with the new token when the link changes', async () => {
    const router = renderAt(`/s/${TOKEN}`)
    await screen.findByText(/Root text with a/)

    await act(() => router.navigate('/s/other-token'))

    expect(await screen.findByText(/expired or been revoked/)).toBeVisible()
    expect(screen.queryByText(/Root text with a/)).toBeNull()
    expect(String(fetchMock.mock.calls.at(-1)?.[0])).toBe(
      '/api/shared/other-token/page',
    )
  })

  it('shows the failed state when the network fails', async () => {
    fetchMock.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    renderAt(`/s/${TOKEN}`)

    expect(await screen.findByText(/could not be loaded/)).toBeVisible()
    expect(document.body.textContent).not.toContain(TOKEN)
  })

  // The token must not end up in the console, where error reporting or a
  // screen share could pick it up (#1252).
  it.each([
    { name: 'a shown page', path: `/s/${TOKEN}`, text: /Root text with a/ },
    {
      name: 'an unavailable link',
      path: `/s/${TOKEN}/missing`,
      text: /expired or been revoked/,
    },
  ])('logs nothing with the token for $name', async ({ path, text }) => {
    const spies = (['log', 'info', 'warn', 'error', 'debug'] as const).map(
      (level) => vi.spyOn(console, level),
    )
    try {
      renderAt(path)
      await screen.findByText(text)

      for (const spy of spies) {
        expect(JSON.stringify(spy.mock.calls)).not.toContain(TOKEN)
      }
      expect(document.body.textContent).not.toContain(TOKEN)
    } finally {
      for (const spy of spies) spy.mockRestore()
    }
  })
})
