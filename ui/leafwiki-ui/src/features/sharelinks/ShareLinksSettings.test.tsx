import '@/lib/i18n'
import { ApiError } from '@/lib/api/auth'
import { ApiLocalizedError } from '@/lib/api/errors'
import { settingsSections } from '@/lib/registries/settingsSectionRegistry'
import { useConfigStore } from '@/stores/config'
import { useSessionStore } from '@/stores/session'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import SettingsSectionGuard from '../settings/SettingsSectionGuard'
import { PublicLinkSection } from './PublicLinkSection'
import ShareLinksSettings from './ShareLinksSettings'
import { useShareLinksStore } from './shareLinksStore'

vi.mock('sonner', () => ({
  toast: { error: vi.fn(), success: vi.fn() },
}))

import { toast } from 'sonner'

const fetchShareLinksSettings = vi.fn()
const updateShareLinksSettings = vi.fn()
const fetchPageShareLinks = vi.fn()
const fetchAllShareLinks = vi.fn()
vi.mock('@/lib/api/shareLinks', () => ({
  fetchAllShareLinks: (...args: unknown[]) => fetchAllShareLinks(...args),
  fetchShareLinksSettings: (...args: unknown[]) =>
    fetchShareLinksSettings(...args),
  updateShareLinksSettings: (...args: unknown[]) =>
    updateShareLinksSettings(...args),
  fetchPageShareLinks: (...args: unknown[]) => fetchPageShareLinks(...args),
}))

const settings =
  (enabled: boolean, envManaged = false) =>
  async () => ({
    enabled,
    envManaged,
  })
const notFound = async () => Promise.reject(new ApiError('not found', 404))
const envManagedError = new ApiLocalizedError({
  code: 'share_link_env_managed',
  message: 'share links are managed by the environment',
  template: 'share links are managed by the environment',
})

const STATUS_ON = 'Public links are on.'
const STATUS_OFF = 'Public links are off.'

async function renderSettings() {
  const view = render(
    <MemoryRouter>
      <ShareLinksSettings />
    </MemoryRouter>,
  )
  // Let the settings request settle.
  await act(async () => {})
  return view
}

const controls = () => ({
  enable: screen.queryByTestId('share-links-enable'),
  disable: screen.queryByTestId('share-links-disable'),
})

beforeEach(() => {
  vi.clearAllMocks()
  useShareLinksStore.setState(useShareLinksStore.getInitialState())
  fetchPageShareLinks.mockResolvedValue([])
  fetchAllShareLinks.mockResolvedValue([])
})

describe('ShareLinksSettings', () => {
  it('explains that --enable-share-links=false pins them off (404)', async () => {
    fetchShareLinksSettings.mockImplementation(notFound)

    await renderSettings()

    expect(screen.getByTestId('share-links-unavailable')).toHaveTextContent(
      '--enable-share-links=false',
    )
    expect(controls()).toEqual({ enable: null, disable: null })
  })

  it.each([
    { name: 'on', enabled: true, status: STATUS_ON },
    { name: 'off', enabled: false, status: STATUS_OFF },
  ])(
    'shows the pinned state ($name) read-only',
    async ({ enabled, status }) => {
      fetchShareLinksSettings.mockImplementation(settings(enabled, true))

      await renderSettings()

      expect(screen.getByTestId('share-links-status')).toHaveTextContent(status)
      expect(screen.getByTestId('share-links-env-managed')).toHaveTextContent(
        'LEAFWIKI_ENABLE_SHARE_LINKS',
      )
      expect(controls()).toEqual({ enable: null, disable: null })
    },
  )

  it('switches on only after the confirmation', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(false))
    updateShareLinksSettings.mockResolvedValue({ enabled: true })
    await renderSettings()
    expect(screen.getByTestId('share-links-status')).toHaveTextContent(
      STATUS_OFF,
    )

    await user.click(screen.getByTestId('share-links-enable'))
    expect(updateShareLinksSettings).not.toHaveBeenCalled()
    await user.click(await screen.findByTestId('share-links-confirm'))

    // Wait for the save to finish, not just the click.
    await vi.waitFor(() =>
      expect(screen.getByTestId('share-links-disable')).toBeEnabled(),
    )
    expect(updateShareLinksSettings).toHaveBeenCalledWith(true)
    expect(toast.success).toHaveBeenCalled()
    expect(screen.getByTestId('share-links-status')).toHaveTextContent(
      STATUS_ON,
    )
  })

  it('switches off without a confirmation', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(true))
    updateShareLinksSettings.mockResolvedValue({ enabled: false })
    await renderSettings()

    await user.click(screen.getByTestId('share-links-disable'))

    await vi.waitFor(() =>
      expect(screen.getByTestId('share-links-enable')).toBeEnabled(),
    )
    expect(updateShareLinksSettings).toHaveBeenCalledWith(false)
    expect(toast.success).toHaveBeenCalled()
    expect(screen.getByTestId('share-links-status')).toHaveTextContent(
      STATUS_OFF,
    )
  })

  it('shows the pinned state when the switch answers share_link_env_managed (409)', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings
      .mockImplementationOnce(settings(true))
      .mockImplementation(settings(true, true))
    updateShareLinksSettings.mockRejectedValue(envManagedError)
    await renderSettings()

    await user.click(screen.getByTestId('share-links-disable'))

    // The toast follows the reload of the pinned settings.
    await vi.waitFor(() => expect(toast.error).toHaveBeenCalled())
    expect(toast.success).not.toHaveBeenCalled()
    expect(screen.getByTestId('share-links-env-managed')).toBeInTheDocument()
    expect(controls()).toEqual({ enable: null, disable: null })
  })

  it('keeps the state and shows an error toast when switching fails', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(true))
    updateShareLinksSettings.mockRejectedValue(new ApiError('boom', 500))
    await renderSettings()

    await user.click(screen.getByTestId('share-links-disable'))

    await vi.waitFor(() =>
      expect(screen.getByTestId('share-links-disable')).toBeEnabled(),
    )
    expect(toast.error).toHaveBeenCalled()
    expect(screen.getByTestId('share-links-status')).toHaveTextContent(
      STATUS_ON,
    )
  })

  it("shows the translated toast, not gin's 404 text, when pinned off meanwhile", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(true))
    updateShareLinksSettings.mockRejectedValue(
      new ApiError('404 page not found', 404),
    )
    await renderSettings()

    await user.click(screen.getByTestId('share-links-disable'))

    await vi.waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith('Could not switch public links'),
    )
    expect(screen.getByTestId('share-links-unavailable')).toBeInTheDocument()
  })

  it('shows a quiet error when the settings cannot be read', async () => {
    fetchShareLinksSettings.mockRejectedValue(new ApiError('boom', 500))

    await renderSettings()

    expect(screen.getByTestId('share-links-load-error')).toBeInTheDocument()
    expect(controls()).toEqual({ enable: null, disable: null })
    expect(toast.error).not.toHaveBeenCalled()
  })

  it('switches an open share dialog section along with it', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(true))
    updateShareLinksSettings.mockResolvedValue({ enabled: false })
    render(<PublicLinkSection pageId="page-1" />)
    await renderSettings()
    expect(
      screen.queryByTestId('public-link-switched-off'),
    ).not.toBeInTheDocument()

    await user.click(screen.getByTestId('share-links-disable'))

    expect(
      await screen.findByTestId('public-link-switched-off'),
    ).toBeInTheDocument()
  })
})

describe('ShareLinksSettings list of all links', () => {
  // Switched off, links stay revocable, so the list stays; pinned off or
  // unreadable, the routes may not exist and nothing is requested.
  it.each([
    { name: 'switched on', answer: settings(true), listed: true },
    { name: 'switched off', answer: settings(false), listed: true },
    { name: 'pinned on', answer: settings(true, true), listed: true },
    { name: 'pinned off (404)', answer: notFound, listed: false },
    {
      name: 'unreadable',
      answer: async () => Promise.reject(new ApiError('boom', 500)),
      listed: false,
    },
  ])('lists all links when $name: $listed', async ({ answer, listed }) => {
    fetchShareLinksSettings.mockImplementation(answer)

    await renderSettings()

    expect(fetchAllShareLinks).toHaveBeenCalledTimes(listed ? 1 : 0)
    expect(!!screen.queryByTestId('all-share-links')).toBe(listed)
  })

  it('names the table after its section heading', async () => {
    fetchShareLinksSettings.mockImplementation(settings(true))

    await renderSettings()

    expect(
      await screen.findByRole('table', { name: 'All public links' }),
    ).toBeInTheDocument()
  })

  it('keeps the list when switched off', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(true))
    updateShareLinksSettings.mockResolvedValue({ enabled: false })
    await renderSettings()

    await user.click(screen.getByTestId('share-links-disable'))

    await vi.waitFor(() =>
      expect(screen.getByTestId('share-links-enable')).toBeEnabled(),
    )
    expect(screen.getByTestId('all-share-links')).toBeInTheDocument()
    expect(fetchAllShareLinks).toHaveBeenCalledTimes(1)
  })
})

describe('ShareLinksSettings edge cases', () => {
  const pending = () => {
    let settle!: (value: unknown) => void
    const request = new Promise((resolve) => (settle = resolve))
    return { request, settle }
  }

  it('sends one request when Switch off is double-clicked', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(true))
    const answer = pending()
    updateShareLinksSettings.mockReturnValue(answer.request)
    await renderSettings()

    await user.dblClick(screen.getByTestId('share-links-disable'))

    expect(updateShareLinksSettings).toHaveBeenCalledTimes(1)
    expect(screen.getByTestId('share-links-disable')).toBeDisabled()
    await act(async () => answer.settle({ enabled: false }))
    expect(screen.getByTestId('share-links-status')).toHaveTextContent(
      STATUS_OFF,
    )
  })

  it('sends one request when the confirmation is clicked twice', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(false))
    const answer = pending()
    updateShareLinksSettings.mockReturnValue(answer.request)
    await renderSettings()

    await user.click(screen.getByTestId('share-links-enable'))
    await user.dblClick(await screen.findByTestId('share-links-confirm'))

    expect(updateShareLinksSettings).toHaveBeenCalledTimes(1)
    expect(screen.getByTestId('share-links-enable')).toBeDisabled()
    await act(async () => answer.settle({ enabled: true }))
    expect(screen.getByTestId('share-links-status')).toHaveTextContent(
      STATUS_ON,
    )
  })

  it('offers no switch while the settings are still loading', async () => {
    fetchShareLinksSettings.mockReturnValue(new Promise(() => {}))

    await renderSettings()

    expect(controls()).toEqual({ enable: null, disable: null })
    expect(updateShareLinksSettings).not.toHaveBeenCalled()
  })

  it('switches off and straight back on', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(true))
    updateShareLinksSettings.mockImplementation(async (enabled: boolean) => ({
      enabled,
    }))
    await renderSettings()

    await user.click(screen.getByTestId('share-links-disable'))
    await user.click(await screen.findByTestId('share-links-enable'))
    await user.click(await screen.findByTestId('share-links-confirm'))

    expect(await screen.findByTestId('share-links-disable')).toBeEnabled()
    expect(updateShareLinksSettings.mock.calls).toEqual([[false], [true]])
    expect(screen.getByTestId('share-links-status')).toHaveTextContent(
      STATUS_ON,
    )
  })

  it('shows the translated toast on 409, not the server message', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings
      .mockImplementationOnce(settings(false))
      .mockImplementation(settings(false, true))
    updateShareLinksSettings.mockRejectedValue(envManagedError)
    await renderSettings()

    await user.click(screen.getByTestId('share-links-enable'))
    await user.click(await screen.findByTestId('share-links-confirm'))

    await vi.waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith('Could not switch public links'),
    )
    expect(
      await screen.findByTestId('share-links-env-managed'),
    ).toBeInTheDocument()
    expect(screen.getByTestId('share-links-status')).toHaveTextContent(
      STATUS_OFF,
    )
  })

  it('shows the load error and no switch when the reload after a 409 fails', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings
      .mockImplementationOnce(settings(true))
      .mockRejectedValue(new ApiError('boom', 500))
    updateShareLinksSettings.mockRejectedValue(envManagedError)
    await renderSettings()

    await user.click(screen.getByTestId('share-links-disable'))

    expect(
      await screen.findByTestId('share-links-load-error'),
    ).toBeInTheDocument()
    expect(controls()).toEqual({ enable: null, disable: null })
    expect(toast.error).toHaveBeenCalledTimes(1)
    expect(toast.error).toHaveBeenCalledWith('Could not switch public links')
  })

  it('explains the flag when the switch answers 404 (pinned off meanwhile)', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(true))
    updateShareLinksSettings.mockRejectedValue(new ApiError('not found', 404))
    await renderSettings()

    await user.click(screen.getByTestId('share-links-disable'))

    expect(
      await screen.findByTestId('share-links-unavailable'),
    ).toBeInTheDocument()
    expect(toast.error).toHaveBeenCalledTimes(1)
  })

  // With --disable-auth the section shows (role checks are skipped) but
  // RequireAdmin answers 403 with an untranslated English message.
  it('keeps the state and shows the server message on 403 (auth disabled)', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    const message =
      'Admin operations are not available when authentication is disabled'
    fetchShareLinksSettings.mockImplementation(settings(false))
    updateShareLinksSettings.mockRejectedValue(new ApiError(message, 403))
    await renderSettings()

    await user.click(screen.getByTestId('share-links-enable'))
    await user.click(await screen.findByTestId('share-links-confirm'))

    await vi.waitFor(() => expect(toast.error).toHaveBeenCalledWith(message))
    expect(screen.getByTestId('share-links-status')).toHaveTextContent(
      STATUS_OFF,
    )
    expect(await screen.findByTestId('share-links-enable')).toBeEnabled()
  })

  it('focuses inside the confirmation, and Escape cancels it without a request', async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
    fetchShareLinksSettings.mockImplementation(settings(false))
    await renderSettings()
    const trigger = screen.getByTestId('share-links-enable')

    trigger.focus()
    await user.keyboard('{Enter}')
    const dialog = await screen.findByRole('alertdialog')

    expect(dialog).toContainElement(document.activeElement as HTMLElement)
    // Radix puts the first focus on Cancel: Enter right away is harmless.
    expect(document.activeElement).toHaveTextContent('Cancel')
    await user.keyboard('{Escape}')

    await vi.waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument(),
    )
    expect(trigger).toHaveFocus()
    expect(updateShareLinksSettings).not.toHaveBeenCalled()
  })

  it.each([
    {
      name: 'switched on',
      from: false,
      to: true,
      shown: 'public-link-section',
      hidden: 'public-link-switched-off',
    },
    {
      name: 'pinned off (404)',
      from: true,
      to: null,
      shown: null,
      hidden: 'public-link-section',
    },
  ])(
    'an open share dialog section follows when $name',
    async ({ from, to, shown, hidden }) => {
      const user = userEvent.setup({ pointerEventsCheck: 0, delay: null })
      fetchShareLinksSettings.mockImplementation(settings(from))
      if (to === null) {
        updateShareLinksSettings.mockRejectedValue(
          new ApiError('not found', 404),
        )
      } else {
        updateShareLinksSettings.mockResolvedValue({ enabled: to })
      }
      render(<PublicLinkSection pageId="page-1" />)
      await renderSettings()

      if (from) {
        await user.click(screen.getByTestId('share-links-disable'))
      } else {
        await user.click(screen.getByTestId('share-links-enable'))
        await user.click(await screen.findByTestId('share-links-confirm'))
      }

      await vi.waitFor(() =>
        expect(screen.queryByTestId(hidden)).not.toBeInTheDocument(),
      )
      if (shown) {
        expect(screen.getByTestId(shown)).toBeInTheDocument()
      }
    },
  )
})

describe('ShareLinksSettings route by role', () => {
  const section = settingsSections.find((s) => s.id === 'share-links')!

  afterEach(() => {
    useConfigStore.setState(useConfigStore.getInitialState())
    useSessionStore.setState(useSessionStore.getInitialState())
  })

  function renderRoute() {
    return render(
      <MemoryRouter initialEntries={['/settings/share-links']}>
        <Routes>
          <Route
            path="/settings/share-links"
            element={
              <SettingsSectionGuard section={section}>
                <ShareLinksSettings />
              </SettingsSectionGuard>
            }
          />
          <Route
            path="/settings"
            element={<div data-testid="settings-index" />}
          />
        </Routes>
      </MemoryRouter>,
    )
  }

  // A typed-in URL: the guard redirects before the page sends anything.
  // With --disable-auth role checks are skipped, so the page shows and only
  // the PUT is refused (403, see the edge case above).
  it.each([
    { name: 'a viewer', role: 'viewer', authDisabled: false, shown: false },
    { name: 'an editor', role: 'editor', authDisabled: false, shown: false },
    { name: 'an admin', role: 'admin', authDisabled: false, shown: true },
    {
      name: 'nobody, auth disabled',
      role: null,
      authDisabled: true,
      shown: true,
    },
  ])(
    'opened by $name: shown $shown, settings read only when shown',
    async ({ role, authDisabled, shown }) => {
      fetchShareLinksSettings.mockImplementation(settings(false))
      useConfigStore.setState({ authDisabled })
      useSessionStore.setState({
        user: role ? ({ id: 'u1', username: 'u', role } as never) : null,
      })

      renderRoute()
      await act(async () => {})

      expect(!!screen.queryByTestId('share-links-settings')).toBe(shown)
      expect(!!screen.queryByTestId('settings-index')).toBe(!shown)
      expect(fetchShareLinksSettings).toHaveBeenCalledTimes(shown ? 1 : 0)
      expect(updateShareLinksSettings).not.toHaveBeenCalled()
      expect(fetchAllShareLinks).toHaveBeenCalledTimes(shown ? 1 : 0)
    },
  )
})
