import '@/lib/i18n'
import { useBrandingStore } from '@/stores/branding'
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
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

// Every render of the shared navigation with the link it rendered for.
const navRenders = vi.hoisted(() => ({
  log: [] as { token: string; rootTitle: string }[],
}))
vi.mock('./SharedTreeNav', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./SharedTreeNav')>()
  const Nav = actual.default
  return {
    default: (props: Parameters<typeof Nav>[0]) => {
      navRenders.log.push({ token: props.token, rootTitle: props.tree.title })
      return <Nav {...props} />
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

async function answer(input: RequestInfo | URL, init?: RequestInit) {
  void init
  const url = String(input)
  const prefix = `/api/shared/${TOKEN}`
  const reply = url.startsWith(prefix) ? pages[url.slice(prefix.length)] : null
  const { status, body } = reply ?? { status: 404, body: notFoundBody }
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

const fetchMock = vi.fn(answer)

const notFoundBody = {
  error: {
    code: 'share_link_not_found',
    message: 'Share link not found',
    template: 'share link not found',
  },
}

// The page reads, without the one tree read per link.
function pageCalls() {
  return fetchMock.mock.calls.filter(
    ([input]) => !String(input).endsWith('/tree'),
  )
}

function treeCalls() {
  return fetchMock.mock.calls.filter(([input]) =>
    String(input).endsWith('/tree'),
  )
}

// Desktop or mobile width as useIsMobile sees it; the returned function
// resizes the window across the breakpoint.
function stubViewport({ mobile }: { mobile: boolean }) {
  let isMobile = mobile
  const listeners = new Set<() => void>()
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    get matches() {
      return isMobile && query === '(max-width: 767px)'
    },
    media: query,
    onchange: null,
    addEventListener: (_: string, l: () => void) => listeners.add(l),
    removeEventListener: (_: string, l: () => void) => listeners.delete(l),
    addListener: vi.fn(),
    removeListener: vi.fn(),
    dispatchEvent: vi.fn(),
  }))
  return (next: boolean) => {
    isMobile = next
    act(() => listeners.forEach((l) => l()))
  }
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
    useSharedViewStore.getState().clearTree()
    useBrandingStore.setState({ siteName: 'Leaf Site' })
    document.title = ''
    stubViewport({ mobile: false })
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

    const [first, second] = pageCalls()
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
    expect(String(pageCalls().at(-1)?.[0])).toBe('/api/shared/other-token/page')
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

  describe('navigation', () => {
    const subtree = {
      status: 200,
      body: {
        id: 'root',
        title: 'Shared Root',
        kind: 'section',
        children: [
          { id: 'child-id', title: 'Shared Child', kind: 'page', children: [] },
        ],
      },
    }

    beforeEach(() => {
      pages['/tree'] = subtree
    })

    afterEach(() => {
      delete pages['/tree']
    })

    function navigation() {
      return screen.queryByRole('navigation', { name: 'Pages in this link' })
    }

    it('lists the pages of a subtree link next to the page', async () => {
      renderAt(`/s/${TOKEN}`)
      await screen.findByText(/Root text with a/)

      const nav = await screen.findByRole('navigation', {
        name: 'Pages in this link',
      })
      expect(
        within(nav).getByRole('link', { name: 'Shared Root' }),
      ).toHaveAttribute('aria-current', 'page')
      expect(
        within(nav).getByRole('link', { name: 'Shared Child' }),
      ).toHaveAttribute('href', `/s/${TOKEN}/child-id`)
    })

    it('reads the tree once per link, not per page', async () => {
      renderAt(`/s/${TOKEN}`)
      const nav = await screen.findByRole('navigation', {
        name: 'Pages in this link',
      })

      await userEvent.click(
        within(nav).getByRole('link', { name: 'Shared Child' }),
      )

      expect(await screen.findByText('Child text.')).toBeInTheDocument()
      expect(
        within(navigation()!).getByRole('link', { name: 'Shared Child' }),
      ).toHaveAttribute('aria-current', 'page')
      expect(treeCalls().map(([input]) => String(input))).toEqual([
        `/api/shared/${TOKEN}/tree`,
      ])
    })

    it.each([
      {
        name: 'a link without subpages',
        tree: {
          status: 200,
          body: {
            id: 'root',
            title: 'Shared Root',
            kind: 'page',
            children: [],
          },
        },
      },
      {
        name: 'a tree read that fails',
        tree: { status: 404, body: notFoundBody },
      },
      {
        name: 'a tree read the server answers with an error',
        tree: { status: 500, body: 'oops' },
      },
      {
        name: 'a tree read that is rate limited',
        tree: {
          status: 429,
          body: {
            error: {
              code: 'share_link_too_many_attempts',
              message: 'Too many',
              template: 'too many',
            },
          },
        },
      },
      {
        name: 'a tree read during a restore',
        tree: {
          status: 503,
          body: {
            error: {
              code: 'share_link_store_unavailable',
              message: 'Unavailable',
              template: 'unavailable',
            },
          },
        },
      },
      {
        name: 'a tree answer that is not JSON',
        tree: { status: 200, body: undefined },
      },
      {
        name: 'a root without a children list',
        tree: {
          status: 200,
          body: { id: 'root', title: 'Shared Root', kind: 'page' },
        },
      },
    ])('shows the page without navigation for $name', async ({ tree }) => {
      pages['/tree'] = tree
      renderAt(`/s/${TOKEN}`)

      expect(await screen.findByText(/Root text with a/)).toBeVisible()
      await waitFor(() => expect(treeCalls()).toHaveLength(1))
      expect(navigation()).toBeNull()
      expect(screen.queryByRole('button', { name: 'Show pages' })).toBeNull()
    })

    it('shows the page without navigation when the network fails for the tree', async () => {
      fetchMock.mockImplementation(async (input, init) => {
        if (String(input).endsWith('/tree'))
          throw new TypeError('Failed to fetch')
        return answer(String(input), init)
      })
      try {
        renderAt(`/s/${TOKEN}`)

        expect(await screen.findByText(/Root text with a/)).toBeVisible()
        expect(navigation()).toBeNull()
      } finally {
        fetchMock.mockImplementation(answer)
      }
    })

    it('shows no navigation next to an unavailable page', async () => {
      renderAt(`/s/${TOKEN}/sibling-id`)

      expect(await screen.findByText(/expired or been revoked/)).toBeVisible()
      await waitFor(() => expect(treeCalls()).toHaveLength(1))
      expect(navigation()).toBeNull()
    })

    // Not even for the first commit after the token changed, before any
    // effect has run.
    it('never shows the tree of the previous link', async () => {
      const router = renderAt(`/s/${TOKEN}`)
      await screen.findByRole('navigation', { name: 'Pages in this link' })
      fetchMock.mockImplementationOnce(() => new Promise<Response>(() => {}))
      fetchMock.mockImplementationOnce(() => new Promise<Response>(() => {}))
      navRenders.log = []

      await act(() => router.navigate('/s/other-token'))

      expect(navRenders.log).toEqual([])
      expect(navigation()).toBeNull()
    })

    it('aborts the tree read when the view closes', async () => {
      renderAt(`/s/${TOKEN}`)
      await waitFor(() => expect(treeCalls()).toHaveLength(1))

      cleanup()

      expect(treeCalls()[0][1]?.signal?.aborted).toBe(true)
      expect(useSharedViewStore.getState().tree).toBeNull()
    })

    it('keeps the token out of the store', async () => {
      renderAt(`/s/${TOKEN}`)
      await screen.findByRole('navigation', { name: 'Pages in this link' })

      expect(JSON.stringify(useSharedViewStore.getState())).not.toContain(TOKEN)
    })

    it('puts the navigation in a drawer at mobile width', async () => {
      stubViewport({ mobile: true })
      renderAt(`/s/${TOKEN}`)
      const open = await screen.findByRole('button', { name: 'Show pages' })
      expect(open).toHaveAttribute('aria-expanded', 'false')
      expect(navigation()).toBeNull()

      await userEvent.click(open)

      expect(open).toHaveAttribute('aria-expanded', 'true')
      await userEvent.click(
        within(navigation()!).getByRole('link', { name: 'Shared Child' }),
      )

      expect(await screen.findByText('Child text.')).toBeInTheDocument()
      expect(navigation()).toBeNull()
      expect(open).toHaveAttribute('aria-expanded', 'false')
    })

    it('closes the drawer from its backdrop', async () => {
      stubViewport({ mobile: true })
      renderAt(`/s/${TOKEN}`)
      await userEvent.click(
        await screen.findByRole('button', { name: 'Show pages' }),
      )

      await userEvent.click(screen.getByRole('button', { name: 'Hide pages' }))

      expect(navigation()).toBeNull()
    })

    // Holds back the answer to one kind of read until the test releases it.
    function holdBack(kind: 'tree' | 'page') {
      let release: () => void = () => {}
      const gate = new Promise<void>((resolve) => (release = resolve))
      fetchMock.mockImplementation(async (input, init) => {
        if (String(input).endsWith('/tree') === (kind === 'tree')) await gate
        return answer(input, init)
      })
      return async () => {
        await act(async () => release())
      }
    }

    it('shows the navigation while the page is still loading', async () => {
      const releasePage = holdBack('page')
      try {
        renderAt(`/s/${TOKEN}`)

        expect(
          await screen.findByRole('navigation', { name: 'Pages in this link' }),
        ).toBeVisible()
        expect(screen.getByText('Loading shared page…')).toBeInTheDocument()

        await releasePage()
        expect(await screen.findByText(/Root text with a/)).toBeVisible()
        expect(navigation()).not.toBeNull()
      } finally {
        fetchMock.mockImplementation(answer)
      }
    })

    it('adds the navigation when the tree answers after the page', async () => {
      const releaseTree = holdBack('tree')
      try {
        renderAt(`/s/${TOKEN}`)
        expect(await screen.findByText(/Root text with a/)).toBeVisible()
        expect(navigation()).toBeNull()

        await releaseTree()

        expect(
          await screen.findByRole('navigation', { name: 'Pages in this link' }),
        ).toBeVisible()
      } finally {
        fetchMock.mockImplementation(answer)
      }
    })

    it('keeps the navigation while the next page loads', async () => {
      const router = renderAt(`/s/${TOKEN}`)
      await screen.findByRole('navigation', { name: 'Pages in this link' })
      await screen.findByText(/Root text with a/)
      fetchMock.mockImplementationOnce(() => new Promise<Response>(() => {}))

      await act(() => router.navigate(`/s/${TOKEN}/child-id`))

      expect(screen.getByText('Loading shared page…')).toBeInTheDocument()
      expect(
        within(navigation()!).getByRole('link', { name: 'Shared Child' }),
      ).toHaveAttribute('aria-current', 'page')
    })

    // Two links, each with its own tree; the other link's page and tree
    // answer only once the test releases them.
    const OTHER = 'other_Token-456'
    function twoLinks() {
      let release: () => void = () => {}
      const gate = new Promise<void>((resolve) => (release = resolve))
      fetchMock.mockImplementation(async (input, init) => {
        const url = String(input)
        const prefix = `/api/shared/${OTHER}`
        if (!url.startsWith(prefix)) return answer(input, init)
        await gate
        const rest = url.slice(prefix.length)
        const body =
          rest === '/tree'
            ? {
                id: 'o-root',
                title: 'Other Root',
                kind: 'section',
                children: [
                  {
                    id: 'o-child',
                    title: 'Other Child',
                    kind: 'page',
                    children: [],
                  },
                ],
              }
            : {
                ...(pages['/pages/child-id'].body as object),
                content: 'Other text.',
              }
        return new Response(JSON.stringify(body), { status: 200 })
      })
      return async () => {
        await act(async () => release())
      }
    }

    it('shows the tree of the new link after a switch between two links', async () => {
      const releaseOther = twoLinks()
      try {
        const router = renderAt(`/s/${TOKEN}`)
        await screen.findByRole('navigation', { name: 'Pages in this link' })

        await act(() => router.navigate(`/s/${OTHER}`))
        expect(navigation()).toBeNull()
        await releaseOther()

        const nav = await screen.findByRole('navigation', {
          name: 'Pages in this link',
        })
        expect(
          within(nav).getByRole('link', { name: 'Other Child' }),
        ).toHaveAttribute('href', `/s/${OTHER}/o-child`)
        expect(
          within(nav).queryByRole('link', { name: 'Shared Child' }),
        ).toBeNull()
        expect(await screen.findByText('Other text.')).toBeVisible()
      } finally {
        fetchMock.mockImplementation(answer)
      }
    })

    it('never shows a tree that answers after the reader switched links', async () => {
      const releaseTree = holdBack('tree')
      try {
        const router = renderAt(`/s/${TOKEN}`)
        await screen.findByText(/Root text with a/)
        await act(() => router.navigate('/s/other-token'))
        await screen.findByText(/expired or been revoked/)
        navRenders.log = []

        await releaseTree()

        expect(treeCalls()[0][1]?.signal?.aborted).toBe(true)
        expect(navRenders.log).toEqual([])
        expect(navigation()).toBeNull()
      } finally {
        fetchMock.mockImplementation(answer)
      }
    })

    it('shows neither the token nor page ids as text', async () => {
      renderAt(`/s/${TOKEN}/child-id`)
      await screen.findByRole('navigation', { name: 'Pages in this link' })
      await screen.findByText('Child text.')

      const text = document.body.textContent ?? ''
      expect(text).not.toContain(TOKEN)
      expect(text).not.toContain('child-id')
    })

    it('opens, uses and closes the drawer with the keyboard', async () => {
      stubViewport({ mobile: true })
      const user = userEvent.setup()
      renderAt(`/s/${TOKEN}`)
      const open = await screen.findByRole('button', { name: 'Show pages' })
      await screen.findByText(/Root text with a/)

      await user.tab()
      expect(open).toHaveFocus()
      await user.keyboard('{Enter}')
      expect(open).toHaveAttribute('aria-expanded', 'true')
      await user.keyboard(' ')
      expect(open).toHaveAttribute('aria-expanded', 'false')
      expect(navigation()).toBeNull()

      await user.keyboard('{Enter}')
      const child = within(navigation()!).getByRole('link', {
        name: 'Shared Child',
      })
      for (let i = 0; i < 10 && document.activeElement !== child; i++) {
        await user.tab()
      }
      expect(child).toHaveFocus()
      await user.keyboard('{Enter}')

      expect(await screen.findByText('Child text.')).toBeInTheDocument()
      expect(navigation()).toBeNull()
      expect(open).toHaveAttribute('aria-expanded', 'false')
    })

    it('closes the drawer when the reader picks the page already shown', async () => {
      stubViewport({ mobile: true })
      renderAt(`/s/${TOKEN}`)
      await userEvent.click(
        await screen.findByRole('button', { name: 'Show pages' }),
      )

      await userEvent.click(
        within(navigation()!).getByRole('link', { name: 'Shared Root' }),
      )

      expect(navigation()).toBeNull()
      expect(
        screen.getByRole('button', { name: 'Show pages' }),
      ).toHaveAttribute('aria-expanded', 'false')
    })

    it('closes the drawer when the window grows past mobile width', async () => {
      const resize = stubViewport({ mobile: true })
      renderAt(`/s/${TOKEN}`)
      await userEvent.click(
        await screen.findByRole('button', { name: 'Show pages' }),
      )

      resize(false)
      expect(navigation()).not.toBeNull()
      expect(screen.queryByRole('button', { name: 'Show pages' })).toBeNull()
      resize(true)

      expect(navigation()).toBeNull()
      expect(
        screen.getByRole('button', { name: 'Show pages' }),
      ).toHaveAttribute('aria-expanded', 'false')
    })

    it('locks page scrolling while the drawer is open', async () => {
      stubViewport({ mobile: true })
      renderAt(`/s/${TOKEN}`)
      await userEvent.click(
        await screen.findByRole('button', { name: 'Show pages' }),
      )
      expect(document.body.style.overflow).toBe('hidden')

      await userEvent.click(screen.getByRole('button', { name: 'Hide pages' }))
      expect(document.body.style.overflow).toBe('')

      await userEvent.click(screen.getByRole('button', { name: 'Show pages' }))
      cleanup()
      expect(document.body.style.overflow).toBe('')
    })

    it('treats a page without a children list as one without subpages', async () => {
      pages['/tree'] = {
        status: 200,
        body: {
          id: 'root',
          title: 'Shared Root',
          kind: 'section',
          children: [{ id: 'child-id', title: 'Shared Child', kind: 'page' }],
        },
      }
      renderAt(`/s/${TOKEN}/child-id`)

      const nav = await screen.findByRole('navigation', {
        name: 'Pages in this link',
      })
      expect(
        within(nav).getByRole('link', { name: 'Shared Child' }),
      ).toHaveAttribute('aria-current', 'page')
      expect(
        within(nav).queryByRole('button', { name: /Shared Child/ }),
      ).toBeNull()
    })
  })
})
