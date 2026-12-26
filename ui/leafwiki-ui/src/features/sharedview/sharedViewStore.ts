import { ApiError } from '@/lib/api/auth'
import { asApiLocalizedError } from '@/lib/api/errors'
import {
  fetchSharedPage,
  fetchSharedTree,
  type SharedPage,
  type SharedTreeNode,
} from '@/lib/api/shared'
import { create } from 'zustand'

// What the shared view shows: the page, or why there is none, and the
// navigation of the link. The token is passed to load and loadTree and never
// kept here (#1252).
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
  // The link's navigation, read once per token and owned like the page; null
  // while loading or when the read failed, which only hides the navigation.
  treeOwner: SharedViewOwner | null
  tree: SharedTreeNode | null
  loadTree: (owner: SharedViewOwner, token: string) => Promise<void>
  clearTree: () => void
}

// The read in flight; a newer load aborts it, so a slow answer for a page the
// reader already left never replaces the current one.
let inFlight: AbortController | null = null
let treeInFlight: AbortController | null = null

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

  treeOwner: null,
  tree: null,

  clearTree: () => {
    treeInFlight?.abort()
    treeInFlight = null
    set({ treeOwner: null, tree: null })
  },

  loadTree: async (owner, token) => {
    treeInFlight?.abort()
    const controller = new AbortController()
    treeInFlight = controller
    set({ treeOwner: owner, tree: null })
    try {
      const tree = await fetchSharedTree(token, controller.signal)
      if (!controller.signal.aborted) set({ tree })
    } catch {
      // The page still shows; it just has no navigation.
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
