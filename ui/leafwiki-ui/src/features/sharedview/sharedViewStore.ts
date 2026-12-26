import { ApiError } from '@/lib/api/auth'
import { asApiLocalizedError } from '@/lib/api/errors'
import { fetchSharedPage, type SharedPage } from '@/lib/api/shared'
import { create } from 'zustand'

// What the shared view shows: the page, or why there is none. The token is
// passed to load and never kept here (#1252).
export type SharedViewStatus =
  | 'loading'
  | 'ready'
  | 'unavailable'
  | 'tooManyAttempts'
  | 'restoring'
  | 'failed'

// Identifies the view that asked for the page, an opaque object without the
// token: a view shows status and page only while `owner` is its own, so it
// never renders what was loaded for another link or page.
export type SharedViewOwner = object

type SharedViewStore = {
  owner: SharedViewOwner | null
  status: SharedViewStatus
  page: SharedPage | null
  load: (
    owner: SharedViewOwner,
    token: string,
    pageId?: string,
  ) => Promise<void>
  clear: () => void
}

// The read in flight; a newer load aborts it, so a slow answer for a page the
// reader already left never replaces the current one.
let inFlight: AbortController | null = null

export const useSharedViewStore = create<SharedViewStore>((set) => ({
  owner: null,
  status: 'loading',
  page: null,

  clear: () => {
    inFlight?.abort()
    inFlight = null
    set({ owner: null, status: 'loading', page: null })
  },

  load: async (owner, token, pageId) => {
    inFlight?.abort()
    const controller = new AbortController()
    inFlight = controller
    set({ owner, status: 'loading', page: null })
    try {
      const page = await fetchSharedPage(token, pageId, controller.signal)
      if (!controller.signal.aborted) set({ status: 'ready', page })
    } catch (err) {
      if (!controller.signal.aborted) set({ status: statusOf(err) })
    }
  },
}))

function statusOf(err: unknown): SharedViewStatus {
  switch (asApiLocalizedError(err)?.code) {
    case 'share_link_not_found':
      return 'unavailable'
    case 'share_link_too_many_attempts':
      return 'tooManyAttempts'
    case 'share_link_store_unavailable':
      return 'restoring'
  }
  // Pinned off by --enable-share-links=false, the route does not exist.
  return err instanceof ApiError && err.status === 404
    ? 'unavailable'
    : 'failed'
}
