import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useEffect, useState, type ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { shareDialogSectionRegistry } from '@/lib/registries'
import type { ShareDialogSection } from '@/lib/registries/shareDialogSectionRegistry'
import { useSessionStore } from '@/stores/session'
import type { Page } from '@/lib/api/pages'
import { PermalinkDialog } from './PermalinkDialog'

vi.mock('@/components/BaseDialog', () => ({
  default: ({
    children,
    dialogDescription,
  }: {
    children?: ReactNode
    dialogDescription?: ReactNode
  }) => (
    <div>
      <div>{dialogDescription}</div>
      {children}
    </div>
  ),
}))

vi.mock('react-i18next', () => ({
  initReactI18next: { type: '3rdParty', init: () => {} },
  useTranslation: () => ({
    t: (key: string, opts?: { title?: string }) =>
      ({
        'permalinkDialog.description': `Permanent link to ${opts?.title ?? ''}`,
        'permalinkDialog.urlLabel': 'Permanent link',
        'permalinkDialog.copyLink': 'Copy link',
        'permalinkDialog.openLink': 'Open link',
        'permalinkDialog.purposeNote':
          'This is a permanent internal link. It keeps working even after the page is renamed or moved.',
        'permalinkDialog.accessNote':
          'It is not a public link. Anyone you send it to still needs to sign in to this wiki.',
        'permalinkDialog.copiedToast': 'Permalink copied',
        'permalinkDialog.copyErrorToast': 'Could not copy permalink',
      })[key] ?? key,
  }),
}))

const copyMock = vi.fn<(text: string) => boolean>(() => true)
vi.mock('copy-to-clipboard', () => ({
  default: (text: string) => copyMock(text),
}))

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const page = { id: 'abc123', slug: 'my-page', title: 'My Page' }

describe('PermalinkDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('explains that the link is permanent and still requires sign-in', () => {
    render(<PermalinkDialog page={page} />)

    expect(
      screen.getByTestId('permalink-dialog-purpose-note').textContent,
    ).toMatch(/permanent internal link/i)
    expect(
      screen.getByTestId('permalink-dialog-access-note').textContent,
    ).toMatch(/not a public link/i)
  })

  it('copies the fully-qualified permalink URL', async () => {
    const user = userEvent.setup()
    render(<PermalinkDialog page={page} />)

    await user.click(screen.getByTestId('permalink-dialog-copy-button'))

    expect(copyMock).toHaveBeenCalledTimes(1)
    expect(copyMock).toHaveBeenCalledWith(
      expect.stringContaining('/p/abc123/my-page'),
    )
  })
})

describe('PermalinkDialog sections', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    useSessionStore.setState({ user: null })
  })

  function stubSections(...sections: ShareDialogSection[]) {
    vi.spyOn(shareDialogSectionRegistry, 'getAllSections').mockReturnValue(
      sections,
    )
  }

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

  function section(
    id: string,
    order: number,
    isEnabled?: ShareDialogSection['isEnabled'],
  ): ShareDialogSection {
    return {
      id,
      order,
      isEnabled,
      render: (ctx) => (
        <p data-testid="test-section">
          {id}: {ctx.page.title}
        </p>
      ),
    }
  }

  it('renders the enabled sections by order with the page', () => {
    stubSections(
      section('second', 2),
      section('hidden', 0, () => false),
      section('first', 1),
    )

    render(<PermalinkDialog page={page} />)

    expect(
      screen.getAllByTestId('test-section').map((el) => el.textContent),
    ).toEqual(['first: My Page', 'second: My Page'])
  })

  it('hands the sections only the id, slug and title of the page', () => {
    const isEnabled = vi.fn<NonNullable<ShareDialogSection['isEnabled']>>(
      () => true,
    )
    stubSections(section('probe', 1, isEnabled))
    const fullPage: Page = {
      ...page,
      path: 'docs/my-page',
      content: '# Secret draft',
      version: 'v1',
      kind: 'page',
    }

    render(<PermalinkDialog page={fullPage} />)

    expect(Object.keys(isEnabled.mock.calls[0][0].page).sort()).toEqual([
      'id',
      'slug',
      'title',
    ])
  })

  it.each([
    { name: 'a signed-in editor', user: 'editor' as const, want: 'editor' },
    { name: 'nobody signed in', user: undefined, want: undefined },
  ])('passes the role of $name to the sections', ({ user, want }) => {
    if (user) signIn(user)
    const isEnabled = vi.fn(() => true)
    stubSections(section('probe', 1, isEnabled))

    render(<PermalinkDialog page={page} />)

    expect(isEnabled).toHaveBeenCalledWith({ page, role: want })
  })

  it('keeps the sections in a body that scrolls on its own', () => {
    stubSections(section('first', 1), section('second', 2))

    render(<PermalinkDialog page={page} />)

    // The footer with Close is outside the body, so it stays in view
    // however tall the sections get (e2e share-link-create checks it).
    const body = screen.getByTestId('permalink-dialog-body')
    expect(body).toHaveClass('overflow-y-auto')
    for (const el of screen.getAllByTestId('test-section')) {
      expect(body).toContainElement(el)
    }
  })

  it('leaves nothing behind for a section that renders nothing', () => {
    function Nothing() {
      return null
    }
    stubSections(section('first', 1), {
      id: 'empty',
      order: 2,
      render: () => <Nothing />,
    })

    render(<PermalinkDialog page={page} />)

    // An empty section adds no wrapper that could take up space.
    expect(screen.getByTestId('permalink-dialog-body').childNodes).toHaveLength(
      1,
    )
    expect(screen.getByTestId('test-section').textContent).toBe(
      'first: My Page',
    )
  })

  it.each([
    { name: 'unavailable', answer: null, want: [] },
    { name: 'available', answer: 'switched off', want: ['switched off'] },
  ])(
    'lets a section decide after its own request: $name',
    async ({ answer, want }) => {
      let resolve: (v: string | null) => void = () => {}
      const request = new Promise<string | null>((r) => (resolve = r))
      function Late() {
        const [note, setNote] = useState<string | null>(null)
        useEffect(() => {
          void request.then(setNote)
        }, [])
        return note ? <p data-testid="late-section">{note}</p> : null
      }
      stubSections(section('first', 1), {
        id: 'late',
        order: 2,
        render: () => <Late />,
      })
      render(<PermalinkDialog page={page} />)
      expect(screen.queryByTestId('late-section')).toBeNull()

      await act(async () => resolve(answer))

      expect(
        screen.queryAllByTestId('late-section').map((el) => el.textContent),
      ).toEqual(want)
      expect(screen.getByTestId('test-section')).toBeTruthy()
    },
  )

  it('hides a role-gated section when the user signs out while it is open', () => {
    signIn('editor')
    stubSections(
      section('editors', 1, (ctx) => ctx.role === 'editor'),
      section('everyone', 2),
    )
    render(<PermalinkDialog page={page} />)
    expect(
      screen.getAllByTestId('test-section').map((el) => el.textContent),
    ).toEqual(['editors: My Page', 'everyone: My Page'])

    act(() => useSessionStore.setState({ user: null }))

    expect(
      screen.getAllByTestId('test-section').map((el) => el.textContent),
    ).toEqual(['everyone: My Page'])
  })

  it('renders only the permalink when nobody is signed in', () => {
    expect(
      shareDialogSectionRegistry.getAllSections().map((s) => s.id),
    ).toEqual(['permalink', 'public-link'])

    const { container } = render(<PermalinkDialog page={page} />)

    expect(
      Array.from(container.querySelectorAll('[data-testid]')).map((el) =>
        el.getAttribute('data-testid'),
      ),
    ).toEqual([
      'permalink-dialog-body',
      'permalink-dialog-url-input',
      'permalink-dialog-copy-button',
      'permalink-dialog-open-button',
      'permalink-dialog-purpose-note',
      'permalink-dialog-access-note',
    ])
    expect(
      (screen.getByTestId('permalink-dialog-url-input') as HTMLInputElement)
        .value,
    ).toBe(`${window.location.origin}/p/abc123/my-page`)
    expect(
      screen.getByTestId('permalink-dialog-open-button').getAttribute('href'),
    ).toBe(`${window.location.origin}/p/abc123/my-page`)
    expect(document.activeElement).toBe(
      screen.getByTestId('permalink-dialog-url-input'),
    )
  })
})
