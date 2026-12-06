import { ApiLocalizedError } from '@/lib/api/errors'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useViewerStore } from './viewer'

const getPageByPath = vi.hoisted(() => vi.fn())
vi.mock('@/lib/api/pages', () => ({ getPageByPath }))

beforeEach(() => {
  useViewerStore.getState().clear()
})

describe('viewer store', () => {
  it('ties a not-found result to the path it was loaded for', async () => {
    getPageByPath.mockRejectedValueOnce(
      new ApiLocalizedError({
        code: 'page_not_found',
        message: 'not found',
        template: 'not found',
      }),
    )
    await useViewerStore.getState().loadPageData('old/leafwiki')
    expect(useViewerStore.getState()).toMatchObject({
      notFound: true,
      loadedPath: 'old/leafwiki',
    })

    useViewerStore.getState().clear()
    expect(useViewerStore.getState().loadedPath).toBeNull()
  })
})
