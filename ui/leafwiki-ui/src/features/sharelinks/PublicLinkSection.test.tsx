import { ApiError } from '@/lib/api/auth'
import { ApiLocalizedError } from '@/lib/api/errors'
import { shareDialogSectionRegistry } from '@/lib/registries'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { PublicLinkSection } from './PublicLinkSection'
import { useShareLinksStore } from './shareLinksStore'

const fetchShareLinksSettings = vi.fn()
const createShareLink = vi.fn()
vi.mock('@/lib/api/shareLinks', () => ({
  fetchShareLinksSettings: (...args: unknown[]) =>
    fetchShareLinksSettings(...args),
  createShareLink: (...args: unknown[]) => createShareLink(...args),
}))

const SWITCHED_OFF = 'Public links are switched off on this wiki.'

async function renderSection() {
  const view = render(<PublicLinkSection pageId="page-1" />)
  // Let the settings request settle.
  await act(async () => {})
  return view
}

beforeEach(() => {
  vi.clearAllMocks()
  useShareLinksStore.setState(useShareLinksStore.getInitialState())
})

describe('PublicLinkSection', () => {
  it('renders nothing while the settings are loading', () => {
    fetchShareLinksSettings.mockReturnValue(new Promise(() => {}))

    const { container } = render(<PublicLinkSection pageId="page-1" />)

    expect(container).toBeEmptyDOMElement()
  })

  it('renders nothing when share links are unavailable (settings 404)', async () => {
    fetchShareLinksSettings.mockRejectedValue(new ApiError('not found', 404))

    const { container } = await renderSection()

    expect(container).toBeEmptyDOMElement()
  })

  it('shows a notice when share links are switched off', async () => {
    fetchShareLinksSettings.mockResolvedValue({
      enabled: false,
      envManaged: false,
    })

    await renderSection()

    expect(screen.getByTestId('public-link-switched-off').textContent).toBe(
      SWITCHED_OFF,
    )
    expect(screen.queryByTestId('public-link-create-button')).toBeNull()
  })

  it('shows the form when share links are switched on', async () => {
    fetchShareLinksSettings.mockResolvedValue({
      enabled: true,
      envManaged: true,
    })

    await renderSection()

    expect(screen.getByTestId('public-link-create-button')).toBeTruthy()
    expect(screen.queryByTestId('public-link-switched-off')).toBeNull()
  })

  it.each([
    { name: 'a server error', err: new ApiError('boom', 500) },
    { name: 'a network error', err: new TypeError('Failed to fetch') },
    { name: 'a non-error rejection', err: 'nope' },
  ])('shows a quiet notice instead of throwing on $name', async ({ err }) => {
    fetchShareLinksSettings.mockRejectedValue(err)

    await renderSection()

    expect(screen.getByTestId('public-link-load-error')).toBeTruthy()
    expect(screen.queryByTestId('public-link-create-button')).toBeNull()
  })

  it('keeps the last known state while reloading, so the dialog does not jump', async () => {
    fetchShareLinksSettings.mockResolvedValueOnce({
      enabled: false,
      envManaged: false,
    })
    const first = await renderSection()
    first.unmount()
    fetchShareLinksSettings.mockReturnValueOnce(new Promise(() => {}))

    render(<PublicLinkSection pageId="page-1" />)

    expect(screen.getByTestId('public-link-switched-off')).toBeTruthy()
    expect(fetchShareLinksSettings).toHaveBeenCalledTimes(2)
  })

  it('switches to the notice when creating answers share_link_disabled', async () => {
    const user = userEvent.setup()
    fetchShareLinksSettings.mockResolvedValue({
      enabled: true,
      envManaged: false,
    })
    createShareLink.mockRejectedValue(
      new ApiLocalizedError({
        code: 'share_link_disabled',
        message: 'share links are switched off',
        template: 'share links are switched off',
      }),
    )
    await renderSection()

    await user.click(screen.getByTestId('public-link-create-button'))

    expect(screen.getByTestId('public-link-switched-off').textContent).toBe(
      SWITCHED_OFF,
    )
    expect(screen.queryByTestId('public-link-create-button')).toBeNull()
  })
})

describe('public link section registration', () => {
  const page = { id: 'page-1', slug: 'my-page', title: 'My Page' }

  it.each([
    { name: 'an admin', role: 'admin', shown: true },
    { name: 'an editor', role: 'editor', shown: true },
    { name: 'a viewer', role: 'viewer', shown: false },
    // With auth disabled nobody is signed in (ADR-0031).
    { name: 'nobody signed in (auth disabled)', role: undefined, shown: false },
  ])('is shown to $name: $shown', ({ role, shown }) => {
    const ids = shareDialogSectionRegistry
      .getSections({ page, role })
      .map((s) => s.id)

    expect(ids).toEqual(shown ? ['permalink', 'public-link'] : ['permalink'])
  })

  it('loads the section lazily into the dialog', async () => {
    fetchShareLinksSettings.mockResolvedValue({
      enabled: true,
      envManaged: false,
    })
    const section = shareDialogSectionRegistry
      .getAllSections()
      .find((s) => s.id === 'public-link')!

    render(section.render({ page, role: 'editor' }))

    expect(await screen.findByTestId('public-link-create-button')).toBeTruthy()
    expect(fetchShareLinksSettings).toHaveBeenCalledTimes(1)
  })
})
