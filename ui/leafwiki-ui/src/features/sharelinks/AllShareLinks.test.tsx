import i18next from '@/lib/i18n'
import { ApiError } from '@/lib/api/auth'
import { ApiLocalizedError } from '@/lib/api/errors'
import type { AdminShareLink, ShareLink } from '@/lib/api/shareLinks'
import { formatDateOnly, formatDateTime } from '@/lib/formatDate'
import { useUserSettingsStore } from '@/stores/userSettings'
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { AllShareLinks } from './AllShareLinks'
import { useShareLinksStore } from './shareLinksStore'

// The real API client runs on a fake fetchWithAuth, so the request shapes
// and the revoke rule (already gone = revoked) are the real ones.
const fetchWithAuth = vi.fn()
vi.mock('@/lib/api/auth', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/auth')>()),
  fetchWithAuth: (...args: unknown[]) => fetchWithAuth(...args),
}))

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

import { toast } from 'sonner'

const CREATED = '2026-12-01T10:00:00Z'
const EXPIRES = '2027-01-01T10:00:00Z'
const OPENED = '2026-12-20T08:15:30Z'
// Fixed formats, so the expected dates don't depend on the test machine.
const PREFS = { dateFormat: 'iso', timeFormat: '24h' }

function link(overrides: Partial<AdminShareLink> = {}): AdminShareLink {
  return {
    id: 'l1',
    pageId: 'page-a',
    includeChildren: false,
    creatorKind: 'user',
    createdBy: { id: 'u1', username: 'alice' },
    createdAt: CREATED,
    expiresAt: EXPIRES,
    status: 'active',
    page: { title: 'Setup guide', path: 'docs/setup' },
    views: 42,
    lastAccessedAt: OPENED,
    ...overrides,
  }
}

const listCalls = () =>
  fetchWithAuth.mock.calls.filter(([url]) => url === '/api/share-links')
const deleteCalls = () =>
  fetchWithAuth.mock.calls.filter(([, init]) => init?.method === 'DELETE')

// Answers the list once with links, every DELETE with revoke(), and the
// page-links reload with pageLinks.
function serve(
  links: AdminShareLink[] | (() => Promise<unknown>),
  revoke: () => Promise<unknown> = async () => null,
  pageLinks: ShareLink[] = [],
) {
  fetchWithAuth.mockImplementation(
    async (url: string, init?: { method?: string }) => {
      if (init?.method === 'DELETE') return revoke()
      if (url === '/api/share-links') {
        return typeof links === 'function' ? links() : links
      }
      if (url.startsWith('/api/pages/')) return pageLinks
      throw new Error(`unexpected request ${url}`)
    },
  )
}

async function renderList() {
  const user = userEvent.setup()
  const view = render(
    <MemoryRouter>
      <AllShareLinks />
    </MemoryRouter>,
  )
  // Let the list request settle.
  await act(async () => {})
  return { user, ...view }
}

const rows = () => screen.queryAllByTestId('all-share-links-row')

beforeEach(() => {
  vi.clearAllMocks()
  useShareLinksStore.setState(useShareLinksStore.getInitialState())
  useUserSettingsStore.setState(PREFS)
})

describe('AllShareLinks', () => {
  it('loads every link once', async () => {
    serve([])

    await renderList()

    expect(listCalls()).toEqual([
      ['/api/share-links', { signal: expect.any(AbortSignal) }],
    ])
  })

  it.each([
    { name: 'an active link', link: link(), want: ['Active', 'Setup guide'] },
    {
      name: 'an expired subtree link',
      link: link({ status: 'expired', includeChildren: true }),
      want: [
        'Expired',
        'This page and its subpages',
        `Expired ${formatDateTime(EXPIRES, 'en', PREFS)}`,
      ],
    },
    {
      name: 'a dangling link',
      link: link({ status: 'dangling', page: undefined }),
      want: ['Page deleted', 'Deleted page'],
    },
    {
      name: 'a dangling subtree link without expiry, creator or views',
      link: link({
        status: 'dangling',
        page: undefined,
        includeChildren: true,
        expiresAt: undefined,
        createdBy: undefined,
        lastAccessedAt: null,
        views: 0,
      }),
      want: [
        'Page deleted',
        'Deleted page',
        'This page and its subpages',
        'Never expires',
        `Created ${formatDateOnly(CREATED, 'en', PREFS)}`,
        'Never',
      ],
    },
  ])('shows the status of $name', async ({ link, want }) => {
    serve([link])

    await renderList()

    const [row] = rows()
    for (const text of want) {
      expect(row).toHaveTextContent(text)
    }
    expect(row.textContent).not.toContain('{{')
  })

  const created = formatDateOnly(CREATED, 'en', PREFS)
  it.each([
    {
      kind: 'user',
      createdBy: { id: 'u1', username: 'alice' },
      want: `Created ${created} by alice`,
    },
    { kind: 'publicEditor', want: `Created ${created} by the public editor` },
    { kind: 'deletedUser', want: `Created ${created} by a deleted user` },
    { kind: 'unknown', want: `Created ${created}` },
  ] as const)(
    'names the creator of a $kind link',
    async ({ kind, createdBy, want }) => {
      serve([link({ creatorKind: kind, createdBy })])

      await renderList()

      expect(rows()[0]).toHaveTextContent(want)
    },
  )

  it.each([
    { name: 'a plain path', path: 'docs/setup', href: '/docs/setup' },
    {
      name: 'a nested path',
      path: 'docs/guides/setup',
      href: '/docs/guides/setup',
    },
    {
      name: 'a page without a title',
      title: '',
      linkName: 'docs/setup',
      path: 'docs/setup',
      href: '/docs/setup',
    },
  ])(
    'links the page title to the wiki page for $name',
    async ({ title = 'Odd', linkName = title, path, href }) => {
      serve([link({ page: { title, path } })])

      await renderList()

      expect(
        within(rows()[0]).getByRole('link', { name: linkName }),
      ).toHaveAttribute('href', href)
    },
  )

  it('shows a page title with markup as text', async () => {
    const title = '<img src=x onerror=alert(1)>'
    serve([link({ page: { title, path: 'docs/setup' } })])

    const { container } = await renderList()

    expect(within(rows()[0]).getByRole('link')).toHaveTextContent(title)
    expect(container.querySelector('img')).toBeNull()
  })

  it.each([
    { lng: 'en', views: 1234567, want: '1,234,567' },
    { lng: 'de', views: 1234567, want: '1.234.567' },
    { lng: 'es', views: 1234567, want: '1.234.567' },
    // Spanish groups from five digits on.
    { lng: 'es', views: 1234, want: '1234' },
    { lng: 'fr', views: 1234567, want: '1\u202f234\u202f567' },
    { lng: 'zh', views: 1234567, want: '1,234,567' },
    { lng: 'en', views: 0, want: '0' },
    {
      lng: 'en',
      views: Number.MAX_SAFE_INTEGER,
      want: '9,007,199,254,740,991',
    },
  ])(
    'formats $views views in the UI language $lng',
    async ({ lng, views, want }) => {
      serve([link({ views })])
      await i18next.changeLanguage(lng)
      try {
        await renderList()

        expect(
          within(rows()[0]).getByTestId('all-share-links-views').textContent,
        ).toBe(want)
      } finally {
        await i18next.changeLanguage('en')
      }
    },
  )

  it.each([
    {
      name: 'the last time it was opened',
      lastAccessedAt: OPENED,
      want: formatDateTime(OPENED, 'en', PREFS),
    },
    {
      name: 'never for a link never opened',
      lastAccessedAt: null,
      want: 'Never',
    },
    {
      name: 'never when the field is absent',
      lastAccessedAt: undefined,
      want: 'Never',
    },
  ])('shows $name', async ({ lastAccessedAt, want }) => {
    serve([link({ lastAccessedAt })])

    await renderList()

    expect(
      within(rows()[0]).getByTestId('all-share-links-last-opened'),
    ).toHaveTextContent(want)
  })

  it('says so while loading', async () => {
    serve(() => new Promise(() => {}))

    await renderList()

    expect(screen.getByTestId('all-share-links-loading')).toBeInTheDocument()
    expect(rows()).toHaveLength(0)
  })

  it('says so when there are no links', async () => {
    serve([])

    await renderList()

    expect(screen.getByTestId('all-share-links-empty')).toHaveTextContent(
      'There are no public links yet.',
    )
  })

  it.each([
    { name: 'a server error', err: new ApiError('boom', 500) },
    // --disable-auth: admin routes answer 403.
    { name: 'a refusal', err: new ApiError('forbidden', 403) },
  ])('shows a translated load error on $name', async ({ err }) => {
    serve(() => Promise.reject(err))

    await renderList()

    expect(screen.getByTestId('all-share-links-error')).toHaveTextContent(
      "The public links can't be loaded right now.",
    )
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('lists two hundred links', async () => {
    serve(Array.from({ length: 200 }, (_, i) => link({ id: `l${i}` })))

    await renderList()

    expect(rows()).toHaveLength(200)
  })

  it('never shows a token or a share URL', async () => {
    const leaked = { ...link(), token: 'secret-token-value' }
    serve([leaked, link({ id: 'l2', status: 'dangling', page: undefined })])

    const { container } = await renderList()

    expect(container.innerHTML).not.toContain('secret-token-value')
    expect(container.innerHTML).not.toContain('/s/')
    for (const anchor of container.querySelectorAll('a')) {
      expect(anchor.getAttribute('href')).toBe('/docs/setup')
    }
  })
})

describe('revoking from the list of all links', () => {
  async function openConfirmation(
    revoke?: () => Promise<unknown>,
    pageLinks?: ShareLink[],
  ) {
    serve([link(), link({ id: 'l2', pageId: 'page-b' })], revoke, pageLinks)
    const view = await renderList()
    await view.user.click(
      within(rows()[0]).getByTestId('public-link-revoke-button'),
    )
    return view
  }

  it('asks first, then revokes and drops the link', async () => {
    const { user } = await openConfirmation()
    expect(deleteCalls()).toHaveLength(0)

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    expect(deleteCalls()).toEqual([
      ['/api/share-links/l1', { method: 'DELETE' }],
    ])
    expect(toast.success).toHaveBeenCalledWith('Public link revoked')
    expect(rows()).toHaveLength(1)
  })

  it('sends nothing when cancelled', async () => {
    const { user } = await openConfirmation()

    await user.click(screen.getByTestId('public-link-revoke-cancel'))

    expect(deleteCalls()).toHaveLength(0)
    expect(rows()).toHaveLength(2)
  })

  it('treats a link revoked meanwhile (404) as revoked', async () => {
    const { user } = await openConfirmation(() =>
      Promise.reject(
        new ApiLocalizedError({
          code: 'share_link_not_found',
          message: 'share link not found',
          template: 'share link not found',
        }),
      ),
    )

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    expect(toast.success).toHaveBeenCalledWith('Public link revoked')
    expect(toast.error).not.toHaveBeenCalled()
    expect(rows()).toHaveLength(1)
  })

  it('shows the mapped error and keeps the link', async () => {
    const { user } = await openConfirmation(() =>
      Promise.reject(
        new ApiLocalizedError({
          code: 'share_link_store_unavailable',
          message: 'share link store is suspended for an in-progress restore',
          template: 'share link store is suspended for an in-progress restore',
        }),
      ),
    )

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    expect(toast.error).toHaveBeenCalledWith(
      'The server is restoring from a backup — please try again in a moment',
    )
    expect(toast.success).not.toHaveBeenCalled()
    expect(rows()).toHaveLength(2)
  })

  it("refreshes an open share dialog's list of that page", async () => {
    useShareLinksStore.setState({
      pageLinks: {
        pageId: 'page-a',
        status: 'ready',
        links: [{ ...link(), status: 'active' } as ShareLink],
      },
    })
    const { user } = await openConfirmation(undefined, [])

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    await vi.waitFor(() =>
      expect(useShareLinksStore.getState().pageLinks?.links).toEqual([]),
    )
    expect(fetchWithAuth).toHaveBeenCalledWith(
      '/api/pages/page-a/share-links',
      expect.anything(),
    )
  })

  const pageLinkCalls = () =>
    fetchWithAuth.mock.calls.filter(([url]) => url.startsWith('/api/pages/'))

  it.each([
    { name: 'no share dialog is open', shown: null },
    {
      name: 'the share dialog shows another page',
      shown: { pageId: 'page-b', status: 'ready' as const, links: [] },
    },
  ])('reloads no page links when $name', async ({ shown }) => {
    useShareLinksStore.setState({ pageLinks: shown })
    const { user } = await openConfirmation()

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    expect(rows()).toHaveLength(1)
    expect(pageLinkCalls()).toHaveLength(0)
    expect(useShareLinksStore.getState().pageLinks).toEqual(shown)
  })

  it('shows an error and keeps the link when the route is gone (404 without code)', async () => {
    const { user } = await openConfirmation(() =>
      Promise.reject(new ApiError('not found', 404)),
    )

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    expect(toast.error).toHaveBeenCalledTimes(1)
    expect(toast.success).not.toHaveBeenCalled()
    expect(rows()).toHaveLength(2)
  })

  it('revokes once when confirm is double-clicked', async () => {
    const { user } = await openConfirmation()

    await user.dblClick(screen.getByTestId('public-link-revoke-confirm'))

    expect(deleteCalls()).toHaveLength(1)
    expect(rows()).toHaveLength(1)
  })

  it('disables the button while its revoke is in flight', async () => {
    const { user } = await openConfirmation(() => new Promise(() => {}))

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    const [first, second] = rows()
    expect(
      within(first).getByTestId('public-link-revoke-button'),
    ).toBeDisabled()
    expect(
      within(second).getByTestId('public-link-revoke-button'),
    ).toBeEnabled()
  })

  it('drops both links when two revokes overlap', async () => {
    const pending: Array<() => void> = []
    const { user } = await openConfirmation(
      () => new Promise<null>((resolve) => pending.push(() => resolve(null))),
    )
    await user.click(screen.getByTestId('public-link-revoke-confirm'))
    await user.click(within(rows()[1]).getByTestId('public-link-revoke-button'))
    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    // The second revoke answers first.
    await act(async () => pending[1]())
    await act(async () => pending[0]())

    expect(deleteCalls().map(([url]) => url)).toEqual([
      '/api/share-links/l1',
      '/api/share-links/l2',
    ])
    expect(rows()).toHaveLength(0)
    expect(screen.getByTestId('all-share-links-empty')).toBeInTheDocument()
  })

  it('survives leaving the page while a revoke is in flight', async () => {
    const consoleError = vi.spyOn(console, 'error')
    let settle!: () => void
    const { user, unmount } = await openConfirmation(
      () => new Promise<null>((resolve) => (settle = () => resolve(null))),
    )
    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    unmount()
    await act(async () => settle())

    expect(toast.success).toHaveBeenCalledWith('Public link revoked')
    expect(consoleError).not.toHaveBeenCalled()
    consoleError.mockRestore()
  })

  it('aborts the list request when the page is left before it answers', async () => {
    serve(() => new Promise(() => {}))
    const { unmount } = await renderList()
    const [[, init]] = listCalls()

    unmount()

    expect((init as { signal: AbortSignal }).signal.aborted).toBe(true)
  })

  it('names the page and creation each revoke button revokes', async () => {
    serve([
      link(),
      link({ id: 'l2', pageId: 'page-b', page: undefined, status: 'dangling' }),
    ])
    await renderList()

    const created = `Created ${formatDateOnly(CREATED, 'en', PREFS)} by alice`
    expect(
      screen.getByRole('button', {
        name: 'Revoke',
        description: `Setup guide ${created}`,
      }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', {
        name: 'Revoke',
        description: `Deleted page ${created}`,
      }),
    ).toBeInTheDocument()
  })

  it('works by keyboard and returns focus to the button on cancel', async () => {
    const { user } = await openConfirmation()
    await user.keyboard('{Escape}')
    const button = within(rows()[0]).getByTestId('public-link-revoke-button')
    expect(document.activeElement).toBe(button)
    expect(deleteCalls()).toHaveLength(0)

    // The page link comes first, then its revoke button.
    button.blur()
    await user.tab()
    expect(document.activeElement).toBe(
      within(rows()[0]).getByRole('link', { name: 'Setup guide' }),
    )
    await user.tab()
    expect(document.activeElement).toBe(button)
    await user.keyboard('{Enter}')
    expect(
      screen.getByRole('alertdialog').contains(document.activeElement),
    ).toBe(true)
    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    expect(deleteCalls()).toHaveLength(1)
  })
})
