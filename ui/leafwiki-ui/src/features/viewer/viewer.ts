// store to manage the viewer state
// f.g. loading, error, page data

import { getPageByPath, Page } from '@/lib/api/pages'
import i18next from '@/lib/i18n'
import { isPageNotFoundError } from '@/lib/api/errors'
import { create } from 'zustand'
import { useProgressbarStore } from '../progressbar/progressbarStore'

interface ViewerState {
  error: string | null
  isLoading: boolean
  notFound: boolean
  // Lookup path of the last load, so a new route can ignore the previous route's flags.
  loadedPath: string | null
  page: Page | null
  setError: (error: string | null) => void
  clear: () => void
  loadPageData: (path: string) => Promise<void>
}

let loadController: AbortController | null = null

export const useViewerStore = create<ViewerState>((set) => ({
  error: null,
  isLoading: false,
  notFound: false,
  loadedPath: null,
  page: null,
  setError: (error) => set({ error }),
  clear: () => {
    loadController?.abort()
    loadController = null
    set({
      error: null,
      isLoading: false,
      notFound: false,
      loadedPath: null,
      page: null,
    })
  },
  loadPageData: async (path: string) => {
    loadController?.abort()
    loadController = new AbortController()
    const { signal } = loadController

    useProgressbarStore.getState().setLoading(true)
    set({ error: null, isLoading: true, notFound: false, loadedPath: path })
    try {
      const page = await getPageByPath(path, signal)
      set({ page, notFound: false })
    } catch (err) {
      if (signal.aborted) return

      if (isPageNotFoundError(err)) {
        set({ error: null, notFound: true, page: null })
      } else if (err instanceof Error) {
        set({ error: err.message, notFound: false })
      } else {
        set({
          error: i18next.t('common.unknownError', { ns: 'page' }),
          notFound: false,
        })
      }
    } finally {
      if (!signal.aborted) {
        set({ isLoading: false })
        useProgressbarStore.getState().setLoading(false)
      }
    }
  },
}))
