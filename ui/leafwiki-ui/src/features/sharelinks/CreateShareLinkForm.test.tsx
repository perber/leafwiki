import { ApiLocalizedError } from '@/lib/api/errors'
import { endOfLocalDayRFC3339 } from '@/lib/dateInput'
import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { CreateShareLinkForm } from './CreateShareLinkForm'
import { useShareLinksStore } from './shareLinksStore'

const createShareLink = vi.fn()
vi.mock('@/lib/api/shareLinks', () => ({
  createShareLink: (...args: unknown[]) => createShareLink(...args),
}))

const copyMock = vi.fn<(text: string) => boolean>(() => true)
vi.mock('copy-to-clipboard', () => ({
  default: (text: string) => copyMock(text),
}))

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

import { toast } from 'sonner'

const NOW = new Date('2026-12-24T10:00:00Z')
const DAY_MS = 24 * 60 * 60 * 1000
const TOKEN = 'tok_SECRET-abc123'
const onSwitchedOff = vi.fn()
const onCreated = vi.fn()

function setup() {
  const user = userEvent.setup({ pointerEventsCheck: 0 })
  const view = render(
    <CreateShareLinkForm
      pageId="page-1"
      onSwitchedOff={onSwitchedOff}
      onCreated={onCreated}
    />,
  )
  return { user, ...view }
}

// The local calendar day of a moment as an <input type="date"> value.
function dateOnly(d: Date) {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

async function pickExpiry(
  user: ReturnType<typeof userEvent.setup>,
  name: string,
) {
  await user.click(screen.getByTestId('public-link-expiry-select'))
  await user.click(await screen.findByRole('option', { name }))
}

function setExpiryDate(value: string) {
  fireEvent.change(screen.getByLabelText('Expiry date'), {
    target: { value },
  })
}

// Keeps the create request open until the returned function answers it.
function pendingCreate() {
  let resolve!: (v: unknown) => void
  createShareLink.mockReturnValue(new Promise((r) => (resolve = r)))
  return () => resolve({ link: { id: 'l1' }, token: TOKEN })
}

function createButton() {
  return screen.getByTestId('public-link-create-button')
}

beforeEach(() => {
  vi.clearAllMocks()
  // Only Date is faked: userEvent and Radix still need real timers.
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
  createShareLink.mockResolvedValue({ link: { id: 'l1' }, token: TOKEN })
  // jsdom has no real layout/pointer-capture engine, which Radix's Select
  // relies on when opening its popover — stub the bits it touches.
  window.HTMLElement.prototype.scrollIntoView = vi.fn()
  window.HTMLElement.prototype.hasPointerCapture = vi
    .fn()
    .mockReturnValue(false)
  window.HTMLElement.prototype.releasePointerCapture = vi.fn()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('CreateShareLinkForm', () => {
  it('asks for a confirmation before a subtree link can be created', async () => {
    const { user } = setup()
    expect(screen.queryByTestId('public-link-subtree-warning')).toBeNull()
    expect(createButton()).toBeEnabled()

    await user.click(screen.getByRole('checkbox', { name: 'Include subpages' }))

    expect(
      screen.getByTestId('public-link-subtree-warning').textContent,
    ).toMatch(/added or moved below it later/)
    expect(createButton()).toBeDisabled()

    await user.click(screen.getByTestId('public-link-confirm-subtree'))

    expect(createButton()).toBeEnabled()
  })

  it('asks again after the subpages were left out and included again', async () => {
    const { user } = setup()
    const includeChildren = screen.getByTestId('public-link-include-children')
    await user.click(includeChildren)
    await user.click(screen.getByTestId('public-link-confirm-subtree'))

    await user.click(includeChildren)
    expect(screen.queryByTestId('public-link-confirm-subtree')).toBeNull()
    expect(createButton()).toBeEnabled()
    await user.click(includeChildren)

    expect(screen.getByTestId('public-link-confirm-subtree')).toHaveAttribute(
      'aria-checked',
      'false',
    )
    expect(createButton()).toBeDisabled()
  })

  it.each([
    {
      name: 'a single page with the default expiry of 30 days',
      expiry: undefined,
      subtree: false,
      want: { expiresAt: new Date(NOW.getTime() + 30 * DAY_MS).toISOString() },
    },
    {
      name: 'a single page that never expires',
      expiry: 'Never',
      subtree: false,
      want: {},
    },
    {
      name: 'a confirmed subtree for 1 day',
      expiry: 'In 1 day',
      subtree: true,
      want: {
        includeChildren: true,
        confirmSubtree: true,
        expiresAt: new Date(NOW.getTime() + DAY_MS).toISOString(),
      },
    },
    {
      name: 'a single page for 7 days',
      expiry: 'In 7 days',
      subtree: false,
      want: { expiresAt: new Date(NOW.getTime() + 7 * DAY_MS).toISOString() },
    },
  ])('sends $name', async ({ expiry, subtree, want }) => {
    vi.setSystemTime(NOW.getTime() - 5 * 60 * 1000)
    const { user } = setup()
    if (subtree) {
      await user.click(screen.getByTestId('public-link-include-children'))
      await user.click(screen.getByTestId('public-link-confirm-subtree'))
    }
    if (expiry) await pickExpiry(user, expiry)
    // The expiry counts from the click on Create, not from opening the form.
    vi.setSystemTime(NOW)

    await user.click(createButton())

    expect(createShareLink).toHaveBeenCalledTimes(1)
    expect(createShareLink).toHaveBeenCalledWith('page-1', want)
  })

  it.each([
    { name: 'today', date: dateOnly(NOW) },
    { name: 'a later day', date: '2027-01-15' },
  ])('sends the end of a custom day: $name', async ({ date }) => {
    const { user } = setup()
    expect(screen.queryByLabelText('Expiry date')).toBeNull()

    await pickExpiry(user, 'Custom date…')
    setExpiryDate(date)
    await user.click(createButton())

    expect(createShareLink).toHaveBeenCalledWith('page-1', {
      expiresAt: endOfLocalDayRFC3339(date),
    })
  })

  it.each([
    { name: 'no date', date: '' },
    { name: 'yesterday', date: dateOnly(new Date(NOW.getTime() - DAY_MS)) },
  ])(
    'rejects $name as a custom expiry before sending anything',
    async ({ date }) => {
      const { user } = setup()
      await pickExpiry(user, 'Custom date…')
      setExpiryDate(date)

      await user.click(createButton())

      expect(createShareLink).not.toHaveBeenCalled()
      const input = screen.getByLabelText('Expiry date')
      expect(input).toHaveAttribute('aria-invalid', 'true')
      expect(document.activeElement).toBe(input)
      expect(input).toHaveAccessibleDescription('Choose today or a later day.')

      setExpiryDate('2027-01-15')
      expect(input).not.toHaveAttribute('aria-invalid', 'true')
      expect(screen.queryByText('Choose today or a later day.')).toBeNull()
    },
  )

  it('offers no past day in the date picker', async () => {
    const { user } = setup()

    await pickExpiry(user, 'Custom date…')

    expect(screen.getByLabelText('Expiry date')).toHaveAttribute(
      'min',
      dateOnly(NOW),
    )
  })

  it('hides the custom date again when a preset is picked', async () => {
    const { user } = setup()
    await pickExpiry(user, 'Custom date…')
    setExpiryDate('2020-01-01')
    await user.click(createButton())

    await pickExpiry(user, 'In 7 days')

    expect(screen.queryByLabelText('Expiry date')).toBeNull()
    expect(screen.queryByText('Choose today or a later day.')).toBeNull()
    await user.click(createButton())
    expect(createShareLink).toHaveBeenCalledWith('page-1', {
      expiresAt: new Date(NOW.getTime() + 7 * DAY_MS).toISOString(),
    })
  })

  it('reaches the custom date with the keyboard', async () => {
    const { user } = setup()
    screen.getByTestId('public-link-expiry-select').focus()

    await user.keyboard('{Enter}')
    await screen.findByRole('option', { name: 'Custom date…' })
    await user.keyboard('{End}{Enter}')
    await user.tab()

    expect(document.activeElement).toBe(screen.getByLabelText('Expiry date'))
  })

  it('shows the link once, copies it, and forgets it on close', async () => {
    const { user, unmount } = setup()

    await user.click(createButton())

    const url = `${window.location.origin}/s/${TOKEN}`
    const input = screen.getByTestId('public-link-url-input')
    expect((input as HTMLInputElement).value).toBe(url)
    expect(document.activeElement).toBe(input)
    expect(
      screen.getByTestId('public-link-shown-once-note').textContent,
    ).toMatch(/shown only once/)
    expect(screen.queryByTestId('public-link-create-button')).toBeNull()

    await user.click(screen.getByTestId('public-link-copy-button'))

    expect(copyMock).toHaveBeenCalledWith(url)
    expect(toast.success).toHaveBeenCalledWith('Public link copied')
    expect(JSON.stringify(vi.mocked(toast.success).mock.calls)).not.toContain(
      TOKEN,
    )
    expect(JSON.stringify(useShareLinksStore.getState())).not.toContain(TOKEN)
    expect(JSON.stringify({ ...localStorage })).not.toContain(TOKEN)

    // Closing the dialog unmounts the section; a new one starts empty.
    unmount()
    setup()

    expect(screen.queryByTestId('public-link-url-input')).toBeNull()
    expect(document.body.textContent).not.toContain(TOKEN)
    expect(createButton()).toBeEnabled()
  })

  it('tells the section once a link was created, without the token', async () => {
    const { user } = setup()

    await user.click(createButton())

    expect(onCreated).toHaveBeenCalledTimes(1)
    expect(onCreated).toHaveBeenCalledWith()
  })

  it('tells the user when copying fails', async () => {
    copyMock.mockReturnValueOnce(false)
    const { user } = setup()
    await user.click(createButton())

    await user.click(screen.getByTestId('public-link-copy-button'))

    expect(toast.error).toHaveBeenCalledWith('Could not copy the public link')
    expect(toast.success).not.toHaveBeenCalled()
  })

  it('hands share_link_disabled to the section instead of showing an error', async () => {
    createShareLink.mockRejectedValue(
      new ApiLocalizedError({
        code: 'share_link_disabled',
        message: 'share links are switched off',
        template: 'share links are switched off',
      }),
    )
    const { user } = setup()

    await user.click(createButton())

    expect(onSwitchedOff).toHaveBeenCalledTimes(1)
    expect(onCreated).not.toHaveBeenCalled()
    expect(screen.queryByTestId('public-link-create-error')).toBeNull()
  })

  it.each([
    {
      name: 'a localized server error',
      err: new ApiLocalizedError({
        code: 'share_link_invalid_page',
        message: 'the page to share does not exist',
        template: 'the page to share does not exist',
      }),
      want: 'The page to share does not exist',
    },
    {
      name: 'an unknown failure',
      err: 'nope',
      want: 'Could not create the public link',
    },
  ])('shows $name below the form', async ({ err, want }) => {
    createShareLink.mockRejectedValue(err)
    const { user } = setup()

    await user.click(createButton())

    expect(screen.getByTestId('public-link-create-error').textContent).toBe(
      want,
    )
    expect(onSwitchedOff).not.toHaveBeenCalled()
    expect(onCreated).not.toHaveBeenCalled()
    expect(createButton()).toBeEnabled()
  })

  it('creates one link however often Create is clicked while it runs', async () => {
    const resolve = pendingCreate()
    const { user } = setup()

    await user.dblClick(createButton())
    await user.click(createButton())

    expect(createButton()).toBeDisabled()
    expect(createShareLink).toHaveBeenCalledTimes(1)

    await act(async () => resolve())

    expect(screen.getByTestId('public-link-url-input')).toBeTruthy()
    expect(createShareLink).toHaveBeenCalledTimes(1)
  })

  it('drops the answer when the dialog closes while creating', async () => {
    const consoleError = vi.spyOn(console, 'error')
    const resolve = pendingCreate()
    const { user, unmount } = setup()
    await user.click(createButton())

    unmount()
    await act(async () => resolve())

    expect(document.body.textContent).not.toContain(TOKEN)
    expect(consoleError).not.toHaveBeenCalled()
    consoleError.mockRestore()
  })

  it('clears the error when a retry succeeds', async () => {
    createShareLink.mockRejectedValueOnce('nope')
    const { user } = setup()
    await user.click(createButton())
    expect(screen.getByTestId('public-link-create-error')).toBeTruthy()

    await user.click(createButton())

    expect(screen.queryByTestId('public-link-create-error')).toBeNull()
    expect(screen.getByTestId('public-link-url-input')).toBeTruthy()
  })

  it('never puts the token in the title, the console or a toast', async () => {
    const spies = (['log', 'info', 'warn', 'error', 'debug'] as const).map(
      (m) => vi.spyOn(console, m),
    )
    const { user } = setup()
    expect(document.body.innerHTML).not.toContain(TOKEN)

    await user.click(createButton())
    await user.click(screen.getByTestId('public-link-copy-button'))
    copyMock.mockReturnValueOnce(false)
    await user.click(screen.getByTestId('public-link-copy-button'))

    expect(document.title).not.toContain(TOKEN)
    const calls = [
      ...spies.flatMap((s) => s.mock.calls),
      ...vi.mocked(toast.success).mock.calls,
      ...vi.mocked(toast.error).mock.calls,
    ]
    expect(JSON.stringify(calls)).not.toContain(TOKEN)
    expect(JSON.stringify({ ...sessionStorage })).not.toContain(TOKEN)
    spies.forEach((s) => s.mockRestore())
  })
})
