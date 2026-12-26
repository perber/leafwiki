import { beforeEach, describe, expect, it, vi } from 'vitest'
import { copyWithToast } from './copyWithToast'

const copyMock = vi.fn<(text: string) => boolean>()
vi.mock('copy-to-clipboard', () => ({
  default: (text: string) => copyMock(text),
}))

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

import { toast } from 'sonner'

describe('copyWithToast', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it.each([
    {
      name: 'succeeds',
      copied: true,
      toastFn: 'success',
      other: 'error',
      message: 'Copied',
    },
    {
      name: 'fails',
      copied: false,
      toastFn: 'error',
      other: 'success',
      message: 'Could not copy',
    },
  ] as const)(
    'copies the text and toasts once when copying $name',
    ({ copied, toastFn, other, message }) => {
      copyMock.mockReturnValueOnce(copied)

      expect(copyWithToast('https://x/s/tok', 'Copied', 'Could not copy')).toBe(
        copied,
      )

      expect(copyMock).toHaveBeenCalledWith('https://x/s/tok')
      expect(toast[toastFn]).toHaveBeenCalledWith(message)
      expect(toast[toastFn]).toHaveBeenCalledTimes(1)
      expect(toast[other]).not.toHaveBeenCalled()
    },
  )
})
