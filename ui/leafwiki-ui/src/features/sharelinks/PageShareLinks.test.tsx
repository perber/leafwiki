import { HotKeyHandler } from '@/components/HotKeyHandler'
import { ApiError } from '@/lib/api/auth'
import { ApiLocalizedError } from '@/lib/api/errors'
import type { ShareLink } from '@/lib/api/shareLinks'
import { formatDateOnly, formatDateTime } from '@/lib/formatDate'
import { createHotkeyDefinition } from '@/lib/shortcuts/shortcutCatalog'
import { useDialogsStore } from '@/stores/dialogs'
import { useHotKeysStore } from '@/stores/hotkeys'
import { useUserSettingsStore } from '@/stores/userSettings'
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { PageShareLinks } from './PageShareLinks'
import { useShareLinksStore } from './shareLinksStore'

const fetchPageShareLinks = vi.fn()
const revokeShareLink = vi.fn()
vi.mock('@/lib/api/shareLinks', () => ({
  fetchPageShareLinks: (...args: unknown[]) => fetchPageShareLinks(...args),
  revokeShareLink: (...args: unknown[]) => revokeShareLink(...args),
}))

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

import { toast } from 'sonner'

const CREATED = '2026-12-01T10:00:00Z'
const EXPIRES = '2027-01-01T10:00:00Z'
// Fixed formats, so the expected dates don't depend on the test machine.
const PREFS = { dateFormat: 'iso', timeFormat: '24h' }

function link(overrides: Partial<ShareLink> = {}): ShareLink {
  return {
    id: 'l1',
    pageId: 'page-a',
    includeChildren: false,
    creatorKind: 'user',
    createdBy: { id: 'u1', username: 'alice' },
    createdAt: CREATED,
    expiresAt: EXPIRES,
    status: 'active',
    ...overrides,
  }
}

// Opens the collapsed list unless told not to; without links (or with an
// error) there is nothing to open.
async function renderLinks(pageId = 'page-a', { expand = true } = {}) {
  const user = userEvent.setup()
  const view = render(<PageShareLinks pageId={pageId} />)
  // Let the list request settle.
  await act(async () => {})
  if (expand) {
    await user.click(toggle())
  }
  return { user, ...view }
}

function toggle() {
  return screen.getByTestId('public-link-list-toggle')
}

function items() {
  return screen.queryAllByTestId('public-link-list-item')
}

beforeEach(() => {
  vi.clearAllMocks()
  useShareLinksStore.setState(useShareLinksStore.getInitialState())
  useUserSettingsStore.setState(PREFS)
})

describe('PageShareLinks', () => {
  it("loads the page's links", async () => {
    fetchPageShareLinks.mockResolvedValue([])

    await renderLinks('page-a', { expand: false })

    expect(fetchPageShareLinks).toHaveBeenCalledWith('page-a')
  })

  it.each([
    {
      name: 'an active single-page link by a user',
      link: link(),
      want: [
        'Active',
        'This page only',
        `Expires ${formatDateTime(EXPIRES, 'en', PREFS)}`,
        `Created ${formatDateOnly(CREATED, 'en', PREFS)} by alice`,
      ],
    },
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
      // The status comes from the server, not from the client's clock.
      name: 'a link the server still counts as active past its expiry',
      link: link({ expiresAt: '2000-01-01T00:00:00Z' }),
      want: [
        'Active',
        `Expires ${formatDateTime('2000-01-01T00:00:00Z', 'en', PREFS)}`,
      ],
    },
    {
      name: 'a link that never expires',
      link: link({ expiresAt: undefined }),
      want: ['Never expires'],
    },
    {
      name: 'a link of the public editor',
      link: link({ creatorKind: 'publicEditor', createdBy: undefined }),
      want: [
        `Created ${formatDateOnly(CREATED, 'en', PREFS)} by the public editor`,
      ],
    },
    {
      name: 'a link of a deleted user',
      link: link({ creatorKind: 'deletedUser', createdBy: undefined }),
      want: [
        `Created ${formatDateOnly(CREATED, 'en', PREFS)} by a deleted user`,
      ],
    },
    {
      name: 'a link whose creator is unknown',
      link: link({ creatorKind: 'unknown', createdBy: undefined }),
      want: [`Created ${formatDateOnly(CREATED, 'en', PREFS)}`],
    },
    {
      name: 'a user link whose creator label is missing',
      link: link({ creatorKind: 'user', createdBy: undefined }),
      want: [`Created ${formatDateOnly(CREATED, 'en', PREFS)}`],
      notWant: [' by '],
    },
  ])('shows $name', async ({ link, want, notWant = [] }) => {
    fetchPageShareLinks.mockResolvedValue([link])

    await renderLinks()

    const [item] = items()
    for (const text of want) {
      expect(item.textContent).toContain(text)
    }
    for (const text of [...notWant, '{{']) {
      expect(item.textContent).not.toContain(text)
    }
  })

  it('keeps the status badge on one line in a fill that is not the text color', async () => {
    fetchPageShareLinks.mockResolvedValue([
      link(),
      link({ id: 'l2', status: 'expired' }),
    ])

    await renderLinks()

    for (const badge of screen.getAllByTestId('public-link-status')) {
      expect(badge.classList).toContain('whitespace-nowrap')
      expect(badge.classList).not.toContain('bg-muted')
    }
  })

  it('shows the count collapsed and the list only when opened', async () => {
    fetchPageShareLinks.mockResolvedValue([link(), link({ id: 'l2' })])

    const { user } = await renderLinks('page-a', { expand: false })

    expect(toggle().textContent).toBe('2 public links to this page')
    expect(toggle().getAttribute('aria-expanded')).toBe('false')
    expect(items()).toHaveLength(0)

    await user.click(toggle())

    expect(toggle().getAttribute('aria-expanded')).toBe('true')
    const controlled = document.getElementById(
      toggle().getAttribute('aria-controls') ?? '',
    )
    expect(controlled?.contains(screen.getByTestId('public-link-list'))).toBe(
      true,
    )
    expect(items()).toHaveLength(2)

    await user.click(toggle())

    expect(toggle().getAttribute('aria-expanded')).toBe('false')
    expect(items()).toHaveLength(0)
  })

  it('starts collapsed again once the last link is revoked', async () => {
    fetchPageShareLinks.mockResolvedValueOnce([link()])
    fetchPageShareLinks.mockResolvedValueOnce([])
    revokeShareLink.mockResolvedValue(null)
    const { user } = await renderLinks()

    await user.click(
      within(items()[0]).getByTestId('public-link-revoke-button'),
    )
    await user.click(screen.getByTestId('public-link-revoke-confirm'))
    expect(screen.getByTestId('public-link-list-empty')).toBeInTheDocument()

    // A link created next only changes the count.
    fetchPageShareLinks.mockResolvedValueOnce([link({ id: 'l2' })])
    await act(() => useShareLinksStore.getState().refreshPageLinks('page-a'))

    expect(toggle().getAttribute('aria-expanded')).toBe('false')
    expect(items()).toHaveLength(0)
  })

  it('opens by keyboard', async () => {
    fetchPageShareLinks.mockResolvedValue([link()])
    const { user } = await renderLinks('page-a', { expand: false })

    await user.tab()
    expect(document.activeElement).toBe(toggle())
    await user.keyboard('{Enter}')

    expect(items()).toHaveLength(1)
  })

  it('counts the links in the heading and as a list', async () => {
    fetchPageShareLinks.mockResolvedValue([link(), link({ id: 'l2' })])

    await renderLinks()

    expect(items()).toHaveLength(2)
    expect(screen.getByText('2 public links to this page')).toBeTruthy()
    expect(
      within(screen.getByRole('list')).getAllByRole('listitem'),
    ).toHaveLength(2)
  })

  it('lists a hundred links', async () => {
    fetchPageShareLinks.mockResolvedValue(
      Array.from({ length: 100 }, (_, i) => link({ id: `l${i}` })),
    )

    await renderLinks()

    expect(items()).toHaveLength(100)
    expect(screen.getByText('100 public links to this page')).toBeTruthy()
  })

  it('says so when the page has no links', async () => {
    fetchPageShareLinks.mockResolvedValue([])

    await renderLinks('page-a', { expand: false })

    expect(screen.getByTestId('public-link-list-empty').textContent).toBe(
      'This page has no public links yet.',
    )
    expect(screen.queryByTestId('public-link-list-toggle')).toBeNull()
  })

  it.each([
    { name: 'a server error', err: new ApiError('boom', 500) },
    { name: 'a network error', err: new TypeError('Failed to fetch') },
  ])('shows a quiet notice instead of throwing on $name', async ({ err }) => {
    fetchPageShareLinks.mockRejectedValue(err)

    await renderLinks('page-a', { expand: false })

    expect(screen.getByTestId('public-link-list-error')).toBeTruthy()
    expect(items()).toHaveLength(0)
  })

  it("never shows another page's links, not even for one render", async () => {
    fetchPageShareLinks.mockResolvedValueOnce([link({ id: 'link-of-a' })])
    const { rerender } = await renderLinks('page-a')
    expect(items()).toHaveLength(1)
    fetchPageShareLinks.mockReturnValueOnce(new Promise(() => {}))

    rerender(<PageShareLinks pageId="page-b" />)

    expect(items()).toHaveLength(0)
    expect(fetchPageShareLinks).toHaveBeenLastCalledWith('page-b')
  })

  it('never shows a token or a link URL', async () => {
    fetchPageShareLinks.mockResolvedValue([
      // Even if a token slipped into the answer, the list doesn't show it.
      { ...link(), token: 'tok_SECRET-abc123' },
    ])

    await renderLinks()

    expect(document.body.textContent).not.toContain('tok_SECRET')
    expect(document.body.textContent).not.toContain('/s/')
    expect(document.querySelector('a')).toBeNull()
  })
})

describe('revoking a link', () => {
  beforeEach(() => {
    fetchPageShareLinks.mockResolvedValueOnce([link(), link({ id: 'l2' })])
  })

  async function openConfirmation() {
    const view = await renderLinks()
    const [first] = items()
    await view.user.click(
      within(first).getByTestId('public-link-revoke-button'),
    )
    return view
  }

  it('asks first, then revokes, says so and refreshes the list', async () => {
    revokeShareLink.mockResolvedValue(null)
    fetchPageShareLinks.mockResolvedValueOnce([link({ id: 'l2' })])
    const { user } = await openConfirmation()
    expect(revokeShareLink).not.toHaveBeenCalled()

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    expect(revokeShareLink).toHaveBeenCalledWith('l1')
    expect(toast.success).toHaveBeenCalledWith('Public link revoked')
    expect(fetchPageShareLinks).toHaveBeenCalledTimes(2)
    expect(items()).toHaveLength(1)
  })

  it('sends nothing when cancelled', async () => {
    const { user } = await openConfirmation()

    await user.click(screen.getByTestId('public-link-revoke-cancel'))

    expect(revokeShareLink).not.toHaveBeenCalled()
    expect(screen.queryByTestId('public-link-revoke-confirm')).toBeNull()
    expect(items()).toHaveLength(2)
  })

  it('shows the mapped error and keeps the link', async () => {
    revokeShareLink.mockRejectedValue(
      new ApiLocalizedError({
        code: 'share_link_store_unavailable',
        message: 'share link store is suspended for an in-progress restore',
        template: 'share link store is suspended for an in-progress restore',
      }),
    )
    const { user } = await openConfirmation()

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    expect(toast.error).toHaveBeenCalledWith(
      'The server is restoring from a backup — please try again in a moment',
    )
    expect(toast.success).not.toHaveBeenCalled()
    expect(items()).toHaveLength(2)
  })

  it('treats a link revoked meanwhile (404) as revoked', async () => {
    revokeShareLink.mockRejectedValue(
      new ApiLocalizedError({
        code: 'share_link_not_found',
        message: 'share link not found',
        template: 'share link not found',
      }),
    )
    fetchPageShareLinks.mockResolvedValueOnce([link({ id: 'l2' })])
    const { user } = await openConfirmation()

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    expect(toast.success).toHaveBeenCalledWith('Public link revoked')
    expect(toast.error).not.toHaveBeenCalled()
    expect(items()).toHaveLength(1)
  })

  it('revokes once when confirm is double-clicked', async () => {
    revokeShareLink.mockResolvedValue(null)
    fetchPageShareLinks.mockResolvedValue([link({ id: 'l2' })])
    const { user } = await openConfirmation()

    await user.dblClick(screen.getByTestId('public-link-revoke-confirm'))

    expect(revokeShareLink).toHaveBeenCalledTimes(1)
  })

  it('disables the button while its revoke is in flight', async () => {
    revokeShareLink.mockReturnValue(new Promise(() => {}))
    const { user } = await openConfirmation()

    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    const [first] = items()
    expect(
      within(first)
        .getByTestId('public-link-revoke-button')
        .hasAttribute('disabled'),
    ).toBe(true)
  })

  it('survives the list being closed while a revoke is in flight', async () => {
    const consoleError = vi.spyOn(console, 'error')
    let settle!: () => void
    revokeShareLink.mockReturnValue(
      new Promise<void>((resolve) => (settle = resolve)),
    )
    fetchPageShareLinks.mockResolvedValue([link({ id: 'l2' })])
    const { user, unmount } = await openConfirmation()
    await user.click(screen.getByTestId('public-link-revoke-confirm'))

    unmount()
    await act(async () => settle())

    expect(toast.success).toHaveBeenCalledWith('Public link revoked')
    expect(consoleError).not.toHaveBeenCalled()
    consoleError.mockRestore()
  })

  it('works by keyboard and returns focus to the button on cancel', async () => {
    const { user } = await renderLinks('page-a', { expand: false })

    await user.tab()
    await user.keyboard('{Enter}')
    await user.tab()
    const [first] = items()
    const button = within(first).getByTestId('public-link-revoke-button')
    expect(document.activeElement).toBe(button)
    await user.keyboard('{Enter}')
    const confirmation = screen.getByRole('alertdialog')
    expect(confirmation.contains(document.activeElement)).toBe(true)
    await user.keyboard('{Escape}')

    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(document.activeElement).toBe(button)
    expect(revokeShareLink).not.toHaveBeenCalled()
  })

  it('names which link each revoke button revokes', async () => {
    await renderLinks()

    const names = screen
      .getAllByTestId('public-link-revoke-button')
      .map(
        (b) =>
          b.getAttribute('aria-label') ??
          b.getAttribute('aria-describedby') ??
          b.textContent,
      )
    expect(new Set(names).size).toBe(names.length)
  })

  describe('inside the share dialog', () => {
    // The share dialog closes on Escape through the global hotkey
    // (BaseDialog); stand in for it.
    const closeShareDialog = vi.fn()
    const shareDialogEscape = createHotkeyDefinition(
      'dialog.close',
      closeShareDialog,
    )

    beforeEach(() => {
      useDialogsStore.setState({ dialogType: 'page-permalink' })
      useHotKeysStore.getState().registerHotkey(shareDialogEscape)
    })

    afterEach(() => {
      useHotKeysStore.getState().unregisterHotkey(shareDialogEscape)
      useDialogsStore.setState({ dialogType: null })
    })

    it('closes only the confirmation on Escape', async () => {
      render(
        <MemoryRouter>
          <HotKeyHandler />
        </MemoryRouter>,
      )
      const { user } = await openConfirmation()

      await user.keyboard('{Escape}')

      expect(screen.queryByTestId('public-link-revoke-confirm')).toBeNull()
      expect(closeShareDialog).not.toHaveBeenCalled()
      expect(revokeShareLink).not.toHaveBeenCalled()
      await user.keyboard('{Escape}')
      expect(closeShareDialog).toHaveBeenCalledTimes(1)
    })
  })
})
