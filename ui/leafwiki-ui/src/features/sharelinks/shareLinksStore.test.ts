import { ApiError } from '@/lib/api/auth'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useShareLinksStore } from './shareLinksStore'

const fetchShareLinksSettings = vi.fn()
vi.mock('@/lib/api/shareLinks', () => ({
  fetchShareLinksSettings: (...args: unknown[]) =>
    fetchShareLinksSettings(...args),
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
})
