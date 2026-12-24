import { ApiError } from '@/lib/api/auth'
import { ApiLocalizedError } from '@/lib/api/errors'
import type { ShareLink } from '@/lib/api/shareLinks'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useShareLinksStore } from './shareLinksStore'

const fetchShareLinksSettings = vi.fn()
const fetchPageShareLinks = vi.fn()
const revokeShareLink = vi.fn()
const updateShareLinksSettings = vi.fn()
vi.mock('@/lib/api/shareLinks', () => ({
  fetchShareLinksSettings: (...args: unknown[]) =>
    fetchShareLinksSettings(...args),
  fetchPageShareLinks: (...args: unknown[]) => fetchPageShareLinks(...args),
  revokeShareLink: (...args: unknown[]) => revokeShareLink(...args),
  updateShareLinksSettings: (...args: unknown[]) =>
    updateShareLinksSettings(...args),
}))

type Answer = { settle: () => void }

// Each call returns a request the test settles when it wants.
function deferredAnswers(...outcomes: Array<() => Promise<unknown>>) {
  const answers: Answer[] = []
  for (const outcome of outcomes) {
    let settle!: () => void
    const request = new Promise((resolve) => (settle = () => resolve(null)))
    fetchShareLinksSettings.mockImplementationOnce(() => request.then(outcome))
    answers.push({ settle })
  }
  return answers
}

const on = () => Promise.resolve({ enabled: true, envManaged: false })
const off = () => Promise.resolve({ enabled: false, envManaged: false })
const notFound = () => Promise.reject(new ApiError('not found', 404))

describe('useShareLinksStore.loadSettings', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useShareLinksStore.setState(useShareLinksStore.getInitialState())
  })

  // Something newer than the first load: a second load, settled first, or a
  // create that answered share_link_disabled.
  const loadAgain = (outcome: () => Promise<unknown>) => async () => {
    const [answer] = deferredAnswers(outcome)
    const load = useShareLinksStore.getState().loadSettings()
    answer.settle()
    await load
  }
  const switchOff = async () => useShareLinksStore.getState().markSwitchedOff()

  it.each([
    { name: 'an older answer', older: on, newer: loadAgain(off), want: 'off' },
    {
      name: 'an older failure',
      older: notFound,
      newer: loadAgain(on),
      want: 'on',
    },
    {
      name: 'an answer older than a switch-off from create',
      older: on,
      newer: switchOff,
      want: 'off',
    },
  ])(
    'keeps the newest state when $name arrives last',
    async ({ older, newer, want }) => {
      const [first] = deferredAnswers(older)
      const firstLoad = useShareLinksStore.getState().loadSettings()

      await newer()
      first.settle()
      await firstLoad

      expect(useShareLinksStore.getState().availability).toBe(want)
    },
  )

  it.each([
    { name: 'pinned', envManaged: true },
    { name: 'switched at runtime', envManaged: false },
  ])('reads whether the switch is $name', async ({ envManaged }) => {
    fetchShareLinksSettings.mockResolvedValue({ enabled: true, envManaged })

    await useShareLinksStore.getState().loadSettings()

    expect(useShareLinksStore.getState()).toMatchObject({
      availability: 'on',
      envManaged,
    })
  })
})

describe('useShareLinksStore.switchSharing', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useShareLinksStore.setState(useShareLinksStore.getInitialState())
  })

  const state = () => useShareLinksStore.getState()

  it.each([
    { enabled: true, want: 'on' },
    { enabled: false, want: 'off' },
  ])(
    'stores the answer of switching to $enabled',
    async ({ enabled, want }) => {
      updateShareLinksSettings.mockResolvedValue({ enabled })

      await state().switchSharing(enabled)

      expect(updateShareLinksSettings).toHaveBeenCalledWith(enabled)
      expect(state().availability).toBe(want)
    },
  )

  it('wins over a settings load that answers after it', async () => {
    const [stale] = deferredAnswers(off)
    const staleLoad = state().loadSettings()
    updateShareLinksSettings.mockResolvedValue({ enabled: true })

    await state().switchSharing(true)
    stale.settle()
    await staleLoad

    expect(state().availability).toBe('on')
  })

  it('keeps the newest sent switch when an older one answers last', async () => {
    let settleOff!: (value: unknown) => void
    updateShareLinksSettings
      .mockImplementationOnce(
        () => new Promise((resolve) => (settleOff = resolve)),
      )
      .mockResolvedValueOnce({ enabled: true })
    const switchOff = state().switchSharing(false)

    await state().switchSharing(true)
    settleOff({ enabled: false })
    await switchOff

    expect(state().availability).toBe('on')
  })

  it('lets a settings load started after the switch answered win', async () => {
    updateShareLinksSettings.mockResolvedValue({ enabled: true })
    await state().switchSharing(true)
    fetchShareLinksSettings.mockResolvedValue({
      enabled: false,
      envManaged: false,
    })

    await state().loadSettings()

    expect(state().availability).toBe('off')
  })

  it('shows the pinned state when the switch got pinned meanwhile (409)', async () => {
    const err = new ApiLocalizedError({
      code: 'share_link_env_managed',
      message: 'share links are managed by the environment',
      template: 'share links are managed by the environment',
    })
    updateShareLinksSettings.mockRejectedValue(err)
    fetchShareLinksSettings.mockResolvedValue({
      enabled: true,
      envManaged: true,
    })
    useShareLinksStore.setState({ availability: 'off', envManaged: false })

    await expect(state().switchSharing(true)).rejects.toBe(err)

    expect(state()).toMatchObject({ availability: 'on', envManaged: true })
  })

  it('marks share links unavailable when they got pinned off (404)', async () => {
    const err = new ApiError('not found', 404)
    updateShareLinksSettings.mockRejectedValue(err)
    useShareLinksStore.setState({ availability: 'off' })

    await expect(state().switchSharing(true)).rejects.toBe(err)

    expect(state().availability).toBe('unavailable')
  })

  it.each([
    { name: 'was applied', applied: true, want: 'on' },
    { name: 'was not applied', applied: false, want: 'off' },
  ])(
    'reloads the settings after any other failure, as the switch $name',
    async ({ applied, want }) => {
      // A proxy can lose the answer of a PUT the server applied.
      const err = new ApiError('bad gateway', 502)
      updateShareLinksSettings.mockRejectedValue(err)
      fetchShareLinksSettings.mockResolvedValue({
        enabled: applied,
        envManaged: false,
      })
      useShareLinksStore.setState({ availability: 'off' })

      await expect(state().switchSharing(true)).rejects.toBe(err)

      expect(fetchShareLinksSettings).toHaveBeenCalledTimes(1)
      expect(state().availability).toBe(want)
    },
  )

  it.each([
    {
      name: '409 share_link_env_managed',
      err: new ApiLocalizedError({
        code: 'share_link_env_managed',
        message: 'share links are managed by the environment',
        template: 'share links are managed by the environment',
      }),
    },
    { name: '404', err: new ApiError('not found', 404) },
    { name: '502', err: new ApiError('bad gateway', 502) },
  ])(
    'leaves the state of a newer switch alone when an older one fails with $name',
    async ({ err }) => {
      let failOlder!: (reason: unknown) => void
      updateShareLinksSettings
        .mockImplementationOnce(
          () => new Promise((_, reject) => (failOlder = reject)),
        )
        .mockResolvedValueOnce({ enabled: true })
      const older = state().switchSharing(false)

      await state().switchSharing(true)
      failOlder(err)

      await expect(older).rejects.toBe(err)
      expect(state()).toMatchObject({ availability: 'on', envManaged: false })
      expect(fetchShareLinksSettings).not.toHaveBeenCalled()
    },
  )
})

describe('useShareLinksStore page links', () => {
  const link = (id: string, pageId = 'page-a'): ShareLink => ({
    id,
    pageId,
    includeChildren: false,
    creatorKind: 'user',
    createdAt: '2026-12-01T10:00:00Z',
    status: 'active',
  })

  beforeEach(() => {
    vi.clearAllMocks()
    useShareLinksStore.setState(useShareLinksStore.getInitialState())
  })

  const pageLinks = () => useShareLinksStore.getState().pageLinks

  it("loads the page's links", async () => {
    fetchPageShareLinks.mockResolvedValue([link('l1')])

    await useShareLinksStore.getState().loadPageLinks('page-a')

    expect(fetchPageShareLinks).toHaveBeenCalledWith('page-a')
    expect(pageLinks()).toEqual({
      pageId: 'page-a',
      status: 'ready',
      links: [link('l1')],
    })
  })

  it('drops the links of another page as soon as a new page loads', () => {
    useShareLinksStore.setState({
      pageLinks: { pageId: 'page-a', status: 'ready', links: [link('l1')] },
    })
    fetchPageShareLinks.mockReturnValue(new Promise(() => {}))

    void useShareLinksStore.getState().loadPageLinks('page-b')

    expect(pageLinks()).toEqual({
      pageId: 'page-b',
      status: 'loading',
      links: [],
    })
  })

  it('keeps the links of the same page while reloading', () => {
    useShareLinksStore.setState({
      pageLinks: { pageId: 'page-a', status: 'ready', links: [link('l1')] },
    })
    fetchPageShareLinks.mockReturnValue(new Promise(() => {}))

    void useShareLinksStore.getState().loadPageLinks('page-a')

    expect(pageLinks()?.links).toEqual([link('l1')])
  })

  it.each([
    {
      name: 'a list already shown',
      held: { pageId: 'page-a', status: 'ready', links: [link('l1')] },
      want: { pageId: 'page-a', status: 'ready', links: [link('l1')] },
    },
    {
      name: 'the first load',
      held: null,
      want: { pageId: 'page-a', status: 'error', links: [] },
    },
    {
      name: "another page's list",
      held: { pageId: 'page-b', status: 'ready', links: [link('lb')] },
      want: { pageId: 'page-a', status: 'error', links: [] },
    },
  ] as const)(
    'on a failed reload keeps $name only if it is the same page',
    async ({ held, want }) => {
      useShareLinksStore.setState({
        pageLinks: held && { ...held, links: [...held.links] },
      })
      fetchPageShareLinks.mockRejectedValue(new ApiError('boom', 500))

      await useShareLinksStore.getState().loadPageLinks('page-a')

      expect(pageLinks()).toEqual(want)
    },
  )

  it.each([
    { name: 'a server error', err: new ApiError('boom', 500) },
    { name: 'a non-error rejection', err: 'nope' },
  ])(
    'marks the list as failed on $name, without rejecting',
    async ({ err }) => {
      fetchPageShareLinks.mockRejectedValue(err)

      await expect(
        useShareLinksStore.getState().loadPageLinks('page-a'),
      ).resolves.toBeUndefined()

      expect(pageLinks()).toEqual({
        pageId: 'page-a',
        status: 'error',
        links: [],
      })
    },
  )

  it('ignores a slow answer for the previous page', async () => {
    let settleA!: (links: unknown) => void
    fetchPageShareLinks
      .mockImplementationOnce(
        () => new Promise((resolve) => (settleA = resolve)),
      )
      .mockResolvedValueOnce([link('l2', 'page-b')])
    const loadA = useShareLinksStore.getState().loadPageLinks('page-a')
    await useShareLinksStore.getState().loadPageLinks('page-b')

    settleA([link('l1')])
    await loadA

    expect(pageLinks()).toEqual({
      pageId: 'page-b',
      status: 'ready',
      links: [link('l2', 'page-b')],
    })
  })

  describe('revokePageLink', () => {
    beforeEach(() => {
      useShareLinksStore.setState({
        pageLinks: {
          pageId: 'page-a',
          status: 'ready',
          links: [link('l1'), link('l2')],
        },
      })
    })

    it('revokes the link and reloads the list', async () => {
      revokeShareLink.mockResolvedValue(null)
      fetchPageShareLinks.mockResolvedValue([link('l2')])

      await useShareLinksStore.getState().revokePageLink('page-a', 'l1')

      expect(revokeShareLink).toHaveBeenCalledWith('l1')
      expect(fetchPageShareLinks).toHaveBeenCalledWith('page-a')
      expect(pageLinks()?.links).toEqual([link('l2')])
    })

    it('drops the revoked link before the reload answers', async () => {
      revokeShareLink.mockResolvedValue(null)
      fetchPageShareLinks.mockReturnValue(new Promise(() => {}))

      void useShareLinksStore.getState().revokePageLink('page-a', 'l1')
      await vi.waitFor(() => expect(fetchPageShareLinks).toHaveBeenCalled())

      expect(pageLinks()?.links).toEqual([link('l2')])
    })

    it('keeps the list without the revoked link when the reload fails', async () => {
      revokeShareLink.mockResolvedValue(null)
      fetchPageShareLinks.mockRejectedValue(new ApiError('boom', 500))

      await expect(
        useShareLinksStore.getState().revokePageLink('page-a', 'l1'),
      ).resolves.toBeUndefined()

      expect(pageLinks()).toEqual({
        pageId: 'page-a',
        status: 'ready',
        links: [link('l2')],
      })
    })

    it('treats an already revoked link (share_link_not_found) as revoked', async () => {
      revokeShareLink.mockRejectedValue(
        new ApiLocalizedError({
          code: 'share_link_not_found',
          message: 'share link not found',
          template: 'share link not found',
        }),
      )
      fetchPageShareLinks.mockResolvedValue([link('l2')])

      await expect(
        useShareLinksStore.getState().revokePageLink('page-a', 'l1'),
      ).resolves.toBeUndefined()

      expect(pageLinks()?.links).toEqual([link('l2')])
    })

    it('rejects with the request error and keeps the list', async () => {
      const err = new ApiError('boom', 500)
      revokeShareLink.mockRejectedValue(err)

      await expect(
        useShareLinksStore.getState().revokePageLink('page-a', 'l1'),
      ).rejects.toBe(err)

      expect(fetchPageShareLinks).not.toHaveBeenCalled()
      expect(pageLinks()?.links).toEqual([link('l1'), link('l2')])
    })

    it('keeps the revoked link out when an older reload answers last', async () => {
      let settleStale!: (links: unknown) => void
      fetchPageShareLinks
        .mockImplementationOnce(
          () => new Promise((resolve) => (settleStale = resolve)),
        )
        .mockResolvedValueOnce([link('l2')])
      revokeShareLink.mockResolvedValue(null)
      const staleLoad = useShareLinksStore.getState().loadPageLinks('page-a')

      await useShareLinksStore.getState().revokePageLink('page-a', 'l1')
      settleStale([link('l1'), link('l2')])
      await staleLoad

      expect(pageLinks()?.links).toEqual([link('l2')])
    })

    it("leaves another page's list alone when the revoke answers after a page switch", async () => {
      let settleRevoke!: () => void
      revokeShareLink.mockReturnValue(
        new Promise<void>((resolve) => (settleRevoke = resolve)),
      )
      fetchPageShareLinks.mockImplementation(async (pageId: string) =>
        pageId === 'page-b' ? [link('lb', 'page-b')] : [link('l2')],
      )
      const revoke = useShareLinksStore
        .getState()
        .revokePageLink('page-a', 'l1')

      // The share dialog was closed and opened on page B meanwhile.
      await useShareLinksStore.getState().loadPageLinks('page-b')
      settleRevoke()
      await revoke

      expect(pageLinks()).toEqual({
        pageId: 'page-b',
        status: 'ready',
        links: [link('lb', 'page-b')],
      })
    })
  })
})
