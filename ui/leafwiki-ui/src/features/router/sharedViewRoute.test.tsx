import '@/lib/i18n'
import { useConfigStore } from '@/stores/config'
import { useSessionStore } from '@/stores/session'
import { render, screen, waitFor } from '@testing-library/react'
import { Suspense } from 'react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createLeafWikiRouter } from './router'

// Lazy pages become stubs, so the test exercises route matching and the
// wrappers around them without loading the pages and their stores. The
// unavailable page stays real: it must render without any request.
vi.mock('./lazy-routes', async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown>>()
  return Object.fromEntries(
    Object.keys(actual).map((name) => [
      name,
      name === 'SharedLinkUnavailablePage'
        ? actual[name]
        : () => <div data-testid={`page-${name}`} />,
    ]),
  )
})

const redirectToExternal = vi.fn()
vi.mock('@/lib/redirectToExternal', () => ({
  redirectToExternal: (...args: unknown[]) => redirectToExternal(...args),
}))

const LOGIN_URL = 'https://idp.example.com/login'
const fetchMock = vi.fn()

function renderAt(url: string, isReadOnlyViewer: boolean) {
  const appRouter = createLeafWikiRouter(
    isReadOnlyViewer,
    false,
    true,
    LOGIN_URL,
    true,
  )
  const router = createMemoryRouter(appRouter.routes, {
    initialEntries: [url],
  })
  render(
    <Suspense fallback={null}>
      <RouterProvider router={router} />
    </Suspense>,
  )
}

// Share-link recipients have no account: the viewer must open for an
// anonymous visitor, never send them to the login page or the IdP of
// --login-url (#1252).
describe('the /s share-link route', () => {
  beforeEach(() => {
    redirectToExternal.mockReset()
    fetchMock.mockReset()
    vi.stubGlobal('fetch', fetchMock)
    // The shared layout asks for the viewport width (useIsMobile).
    vi.stubGlobal(
      'matchMedia',
      vi.fn((query: string) => ({
        matches: false,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    )
    useConfigStore.setState({ authDisabled: false, loginUrl: LOGIN_URL })
    useSessionStore.setState({ user: null, isRefreshing: false })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it.each([
    { name: 'the shared page', url: '/s/tok', isReadOnlyViewer: false },
    {
      name: 'a page inside the link',
      url: '/s/tok/p-1',
      isReadOnlyViewer: false,
    },
    {
      name: 'the shared page on a public wiki',
      url: '/s/tok',
      isReadOnlyViewer: true,
    },
  ])(
    'shows $name to an anonymous visitor without a login redirect',
    async ({ url, isReadOnlyViewer }) => {
      renderAt(url, isReadOnlyViewer)

      expect(await screen.findByTestId('page-SharedViewPage')).toBeVisible()
      expect(redirectToExternal).not.toHaveBeenCalled()
    },
  )

  // A path under /s the viewer route doesn't match is never a wiki page:
  // it gets the unavailable state, no login redirect and no half-built read
  // through /api/shared.
  it.each([
    { url: '/s', isReadOnlyViewer: false },
    { url: '/s/', isReadOnlyViewer: false },
    { url: '/s/tok/p-1/extra', isReadOnlyViewer: false },
    { url: '/s/tok/p-1/extra/more', isReadOnlyViewer: false },
    { url: '/s/tok/p-1/extra', isReadOnlyViewer: true },
  ])(
    'shows the unavailable state for $url (read-only viewer: $isReadOnlyViewer)',
    async ({ url, isReadOnlyViewer }) => {
      renderAt(url, isReadOnlyViewer)

      expect(await screen.findByTestId('shared-link-unavailable')).toBeVisible()
      expect(screen.queryByTestId('page-SharedViewPage')).toBeNull()
      expect(screen.queryByTestId('page-PageViewer')).toBeNull()
      expect(redirectToExternal).not.toHaveBeenCalled()
      expect(fetchMock).not.toHaveBeenCalled()
    },
  )

  // Guards the tests above: the same visitor on a wiki page is redirected.
  it('redirects the same visitor on a wiki page', async () => {
    renderAt('/docs/page', false)

    await waitFor(() => expect(redirectToExternal).toHaveBeenCalled())
  })
})
