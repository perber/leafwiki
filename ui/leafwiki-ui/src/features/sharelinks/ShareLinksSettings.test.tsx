import '@/lib/i18n'
import { ApiError } from '@/lib/api/auth'
import { ApiLocalizedError } from '@/lib/api/errors'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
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
vi.mock('@/lib/api/shareLinks', () => ({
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
  const view = render(<ShareLinksSettings />)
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
