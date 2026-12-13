import App from '@/App'
import RequireAuth from '@/features/auth/RequireAuth'
import { ApiError, fetchMe } from '@/lib/api/auth'
import { redirectToExternal } from '@/lib/redirectToExternal'
import { useBrandingStore } from '@/stores/branding'
import { useConfigStore } from '@/stores/config'
import { useFavoritesStore } from '@/stores/favorites'
import { useSessionStore } from '@/stores/session'
import { useUserSettingsStore } from '@/stores/userSettings'
import { act, render, screen, waitFor } from '@testing-library/react'
import { createMemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/lib/api/auth', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/api/auth')>()),
  fetchMe: vi.fn(),
}))
vi.mock('@/lib/redirectToExternal', () => ({ redirectToExternal: vi.fn() }))
vi.mock('@/useApplyDesignMode', () => ({ default: vi.fn() }))
// One guarded route is enough here; RequireAuth itself stays the real one.
vi.mock('@/features/router/router', () => ({
  createLeafWikiRouter: () =>
    createMemoryRouter([
      {
        path: '/',
        element: (
          <RequireAuth>
            <div data-testid="wiki" />
          </RequireAuth>
        ),
      },
    ]),
}))

type Me = Awaited<ReturnType<typeof fetchMe>>

const loginUrl = 'https://proxy.example.com/login'
const testUser: NonNullable<Me> = {
  id: 'user-1',
  username: 'alice',
  email: 'alice@example.com',
  role: 'editor',
  totpEnabled: false,
}

const initialConfig = useConfigStore.getState()
const initialSession = useSessionStore.getState()

// Renders the app while the config is still loading, then lets the config
// arrive, like a first visit to a remote-user deployment does. /api/auth/me
// stays unanswered until the test settles it.
async function renderUntilMeIsRequested() {
  let resolve: (me: Me) => void = () => {}
  let reject: (err: Error) => void = () => {}
  vi.mocked(fetchMe).mockReturnValue(
    new Promise<Me>((res, rej) => {
      resolve = res
      reject = rej
    }),
  )

  render(<App />)
  act(() => {
    useConfigStore.setState({
      hasLoaded: true,
      configLoadSucceeded: true,
      httpRemoteUserEnabled: true,
      loginUrl,
    })
  })
  await waitFor(() => expect(fetchMe).toHaveBeenCalled())

  return { resolve, reject }
}

describe('App', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useConfigStore.setState(
      { ...initialConfig, loadConfig: vi.fn().mockResolvedValue(undefined) },
      true,
    )
    useSessionStore.setState(initialSession, true)
    // The per-user and branding loads are not under test; without a server
    // they would go through a token refresh and clear the session.
    useFavoritesStore.setState({ loadFavorites: vi.fn() })
    useUserSettingsStore.setState({ loadUserSettings: vi.fn() })
    useBrandingStore.setState({ loadBranding: vi.fn() })
  })

  it('does not redirect a signed-in remote user to the login URL while /api/auth/me is pending', async () => {
    const me = await renderUntilMeIsRequested()
    expect(redirectToExternal).not.toHaveBeenCalled()

    await act(async () => me.resolve(testUser))

    expect(await screen.findByTestId('wiki')).toBeInTheDocument()
    expect(redirectToExternal).not.toHaveBeenCalled()
  })

  it('redirects to the login URL once /api/auth/me returns no user', async () => {
    const me = await renderUntilMeIsRequested()
    expect(redirectToExternal).not.toHaveBeenCalled()

    await act(async () => me.resolve(null))

    await waitFor(() =>
      expect(redirectToExternal).toHaveBeenCalledWith(loginUrl, '/'),
    )
    expect(screen.queryByTestId('wiki')).not.toBeInTheDocument()
  })

  it('renders the wiki for a remembered user when /api/auth/me fails with a server error', async () => {
    useSessionStore.setState({ user: testUser })
    const me = await renderUntilMeIsRequested()

    await act(async () => me.reject(new ApiError('bad gateway', 502)))

    expect(await screen.findByTestId('wiki')).toBeInTheDocument()
    expect(redirectToExternal).not.toHaveBeenCalled()
  })

  it('renders the wiki without an auth bootstrap when auth is disabled', async () => {
    render(<App />)
    act(() => {
      useConfigStore.setState({
        hasLoaded: true,
        configLoadSucceeded: true,
        authDisabled: true,
      })
    })

    expect(await screen.findByTestId('wiki')).toBeInTheDocument()
    expect(fetchMe).not.toHaveBeenCalled()
  })
})
