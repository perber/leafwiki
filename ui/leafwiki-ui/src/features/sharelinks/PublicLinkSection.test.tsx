import { ApiError } from '@/lib/api/auth'
import { ApiLocalizedError } from '@/lib/api/errors'
import { shareDialogSectionRegistry } from '@/lib/registries'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { PermalinkDialog } from '@/features/page/PermalinkDialog'
import { useSessionStore } from '@/stores/session'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { PublicLinkSection } from './PublicLinkSection'
import { useShareLinksStore } from './shareLinksStore'

// Only the sections matter here, not the dialog frame.
vi.mock('@/components/BaseDialog', () => ({
  default: ({ children }: { children?: ReactNode }) => <div>{children}</div>,
}))

const TOKEN = 'tok_SECRET-abc123'

const fetchShareLinksSettings = vi.fn()
const createShareLink = vi.fn()
const fetchPageShareLinks = vi.fn()
vi.mock('@/lib/api/shareLinks', () => ({
  fetchShareLinksSettings: (...args: unknown[]) =>
    fetchShareLinksSettings(...args),
  createShareLink: (...args: unknown[]) => createShareLink(...args),
  fetchPageShareLinks: (...args: unknown[]) => fetchPageShareLinks(...args),
}))

const SWITCHED_OFF = 'Public links are switched off on this wiki.'
const ON = { enabled: true, envManaged: false }
const OFF = { enabled: false, envManaged: false }
const page = { id: 'page-1', slug: 'my-page', title: 'My Page' }

function shareLink(id: string) {
  return {
    id,
    pageId: 'page-1',
    includeChildren: false,
    creatorKind: 'user',
    createdAt: '2026-12-24T10:00:00Z',
    status: 'active',
  }
}

async function renderSection() {
  const view = render(<PublicLinkSection pageId="page-1" />)
  // Let the settings request settle.
  await act(async () => {})
  return view
}

beforeEach(() => {
  vi.clearAllMocks()
  useShareLinksStore.setState(useShareLinksStore.getInitialState())
  fetchPageShareLinks.mockResolvedValue([])
})

describe('PublicLinkSection', () => {
  it.each([
    { name: 'switched on', settings: async () => ON, listed: true },
    // Switched off, existing links stay stored and revocable (#1252).
    { name: 'switched off', settings: async () => OFF, listed: true },
    {
      name: 'unreadable',
      settings: async () => Promise.reject(new ApiError('boom', 500)),
      listed: false,
    },
  ])(
    "lists the page's links when share links are $name: $listed",
    async ({ settings, listed }) => {
      fetchShareLinksSettings.mockImplementation(settings)

      await renderSection()

      expect(screen.queryByTestId('public-link-list-empty') !== null).toBe(
        listed,
      )
      expect(fetchPageShareLinks).toHaveBeenCalledTimes(listed ? 1 : 0)
    },
  )

  // A create leaves the list as the user left it; the count shows the new
  // link either way.
  it.each([
    {
      name: 'keeps a collapsed list collapsed',
      before: [],
      openFirst: false,
      heading: '1 public link to this page',
      items: 0,
    },
    {
      name: 'keeps an opened list open',
      before: [shareLink('l0')],
      openFirst: true,
      heading: '2 public links to this page',
      items: 2,
    },
  ])(
    'refreshes the list after creating a link and $name',
    async ({ before, openFirst, heading, items }) => {
      const user = userEvent.setup()
      fetchShareLinksSettings.mockResolvedValue(ON)
      createShareLink.mockResolvedValue({ link: { id: 'l1' }, token: TOKEN })
      fetchPageShareLinks
        .mockResolvedValueOnce(before)
        .mockResolvedValueOnce([...before, shareLink('l1')])
      await renderSection()
      if (openFirst) {
        await user.click(screen.getByTestId('public-link-list-toggle'))
      }

      await user.click(screen.getByTestId('public-link-create-button'))

      expect(fetchPageShareLinks).toHaveBeenCalledTimes(2)
      const toggle = screen.getByTestId('public-link-list-toggle')
      expect(toggle.textContent).toBe(heading)
      expect(toggle.getAttribute('aria-expanded')).toBe(String(openFirst))
      expect(screen.queryAllByTestId('public-link-list-item')).toHaveLength(
        items,
      )
      expect(screen.getByTestId('public-link-url-input')).toBeTruthy()
    },
  )

  it("keeps another page's list when a create from a closed dialog answers late", async () => {
    const user = userEvent.setup()
    fetchShareLinksSettings.mockResolvedValue(ON)
    let settleCreate!: (v: unknown) => void
    createShareLink.mockReturnValue(
      new Promise((resolve) => (settleCreate = resolve)),
    )
    fetchPageShareLinks.mockImplementation(async (pageId: string) =>
      pageId === 'page-2'
        ? [
            {
              id: 'l2',
              pageId: 'page-2',
              includeChildren: false,
              creatorKind: 'unknown',
              createdAt: '2026-12-24T10:00:00Z',
              status: 'active',
            },
          ]
        : [],
    )
    const first = await renderSection()
    await user.click(screen.getByTestId('public-link-create-button'))
    first.unmount()

    // The share dialog is opened on another page meanwhile.
    render(<PublicLinkSection pageId="page-2" />)
    await act(async () => {})
    const toggle = screen.getByTestId('public-link-list-toggle')
    expect(toggle.textContent).toBe('1 public link to this page')
    await act(async () => settleCreate({ link: { id: 'l1' }, token: TOKEN }))

    expect(toggle.textContent).toBe('1 public link to this page')
  })

  it('renders nothing while the settings are loading', () => {
    fetchShareLinksSettings.mockReturnValue(new Promise(() => {}))

    const { container } = render(<PublicLinkSection pageId="page-1" />)

    expect(container).toBeEmptyDOMElement()
  })

  it('renders nothing when share links are unavailable (settings 404)', async () => {
    fetchShareLinksSettings.mockRejectedValue(new ApiError('not found', 404))

    const { container } = await renderSection()

    expect(container).toBeEmptyDOMElement()
    expect(fetchPageShareLinks).not.toHaveBeenCalled()
  })

  it('shows a notice when share links are switched off', async () => {
    fetchShareLinksSettings.mockResolvedValue(OFF)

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
    fetchShareLinksSettings.mockResolvedValueOnce(OFF)
    const first = await renderSection()
    first.unmount()
    fetchShareLinksSettings.mockReturnValueOnce(new Promise(() => {}))

    render(<PublicLinkSection pageId="page-1" />)

    expect(screen.getByTestId('public-link-switched-off')).toBeTruthy()
    expect(fetchShareLinksSettings).toHaveBeenCalledTimes(2)
  })

  it('switches to the notice when creating answers share_link_disabled', async () => {
    const user = userEvent.setup()
    fetchShareLinksSettings.mockResolvedValue(ON)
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
    fetchShareLinksSettings.mockResolvedValue(ON)
    const section = shareDialogSectionRegistry
      .getAllSections()
      .find((s) => s.id === 'public-link')!

    render(section.render({ page, role: 'editor' }))

    expect(await screen.findByTestId('public-link-create-button')).toBeTruthy()
    expect(fetchShareLinksSettings).toHaveBeenCalledTimes(1)
  })
})

describe('public link section in the share dialog', () => {
  function signIn(role: 'admin' | 'editor' | 'viewer') {
    useSessionStore.setState({
      user: {
        id: 'u1',
        username: 'u1',
        email: 'u1@example.com',
        role,
        totpEnabled: false,
      },
    })
  }

  beforeEach(() => {
    fetchShareLinksSettings.mockResolvedValue(ON)
  })

  afterEach(() => {
    useSessionStore.setState({ user: null })
  })

  it('goes away, with the shown link, when the role drops to viewer while open', async () => {
    createShareLink.mockResolvedValue({ link: { id: 'l1' }, token: TOKEN })
    const user = userEvent.setup()
    signIn('editor')
    render(<PermalinkDialog page={page} />)
    await user.click(await screen.findByTestId('public-link-create-button'))
    expect(screen.getByTestId('public-link-url-input')).toBeTruthy()

    act(() => signIn('viewer'))

    expect(screen.queryByTestId('public-link-section')).toBeNull()
    expect(document.body.textContent).not.toContain(TOKEN)
    act(() => signIn('editor'))
    expect(await screen.findByTestId('public-link-create-button')).toBeTruthy()
  })

  it('shows the form after a failed settings read once a reopen succeeds', async () => {
    fetchShareLinksSettings.mockRejectedValueOnce(new ApiError('boom', 500))
    signIn('editor')
    const first = render(<PermalinkDialog page={page} />)
    expect(await screen.findByTestId('public-link-load-error')).toBeTruthy()
    first.unmount()

    render(<PermalinkDialog page={page} />)

    expect(await screen.findByTestId('public-link-create-button')).toBeTruthy()
    expect(screen.queryByTestId('public-link-load-error')).toBeNull()
  })
})
