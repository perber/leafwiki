import { ApiError } from '@/lib/api/auth'
import { asApiLocalizedError } from '@/lib/api/errors'
import {
  fetchPageShareLinks,
  fetchShareLinksSettings,
  revokeShareLink,
  type ShareLink,
} from '@/lib/api/shareLinks'
import { create } from 'zustand'

// unknown: not loaded yet; unavailable: pinned off (the route answers 404);
// off/on: the admin switch; error: the settings couldn't be read.
export type ShareLinksAvailability =
  'unknown' | 'unavailable' | 'off' | 'on' | 'error'

// The links of one page, tagged with it: a list for another page is never
// shown, not even for the render before the new request starts.
export type PageLinks = {
  pageId: string
  status: 'loading' | 'ready' | 'error'
  links: ShareLink[]
}

type ShareLinksStore = {
  availability: ShareLinksAvailability
  pageLinks: PageLinks | null
  // Reloads the settings. The last known availability stays until the answer
  // arrives, so a reopened dialog doesn't jump. Never rejects.
  loadSettings: () => Promise<void>
  // Creating a link answered share_link_disabled: switched off meanwhile.
  markSwitchedOff: () => void
  // Reloads the page's links, keeping the shown ones of the same page until
  // the answer arrives. Never rejects.
  loadPageLinks: (pageId: string) => Promise<void>
  // Reloads the list only while it is this page's: a create or revoke that
  // answers after the dialog moved to another page must not take it over.
  refreshPageLinks: (pageId: string) => Promise<void>
  // Revokes a link and refreshes the list. A link that is already gone counts
  // as revoked; other failures reject and leave the list as it was.
  revokePageLink: (pageId: string, id: string) => Promise<void>
}

// Count settings requests and switch-offs, and page link requests; only the
// newest may write, so a slow older answer can't overwrite a newer state.
let latestRequest = 0
let latestLinksRequest = 0

// Holds the switch state and link metadata; a created link's token never
// goes here (the list API doesn't return tokens).
export const useShareLinksStore = create<ShareLinksStore>((set, get) => ({
  availability: 'unknown',
  pageLinks: null,

  loadSettings: async () => {
    const request = ++latestRequest
    let availability: ShareLinksAvailability
    try {
      const settings = await fetchShareLinksSettings()
      availability = settings.enabled ? 'on' : 'off'
    } catch (err) {
      availability =
        err instanceof ApiError && err.status === 404 ? 'unavailable' : 'error'
    }
    if (request === latestRequest) {
      set({ availability })
    }
  },

  markSwitchedOff: () => {
    // Newer than any load still in flight: its answer is ignored.
    latestRequest++
    set({ availability: 'off' })
  },

  loadPageLinks: async (pageId) => {
    const request = ++latestLinksRequest
    const shown = get().pageLinks
    // The same page keeps its last known list; another page starts empty.
    set({
      pageLinks:
        shown?.pageId === pageId
          ? shown
          : { pageId, status: 'loading', links: [] },
    })
    let next: PageLinks
    try {
      const links = await fetchPageShareLinks(pageId)
      next = { pageId, status: 'ready', links }
    } catch {
      // A failed reload keeps a list already shown for this page (after a
      // revoke it already lacks the revoked link); only a first load fails.
      const held = get().pageLinks
      next =
        held?.pageId === pageId && held.status === 'ready'
          ? held
          : { pageId, status: 'error', links: [] }
    }
    if (request === latestLinksRequest) {
      set({ pageLinks: next })
    }
  },

  refreshPageLinks: async (pageId) => {
    if (get().pageLinks?.pageId === pageId) {
      await get().loadPageLinks(pageId)
    }
  },

  revokePageLink: async (pageId, id) => {
    try {
      await revokeShareLink(id)
    } catch (err) {
      if (asApiLocalizedError(err)?.code !== 'share_link_not_found') {
        throw err
      }
    }
    const shown = get().pageLinks
    if (shown?.pageId !== pageId) {
      return
    }
    set({
      pageLinks: { ...shown, links: shown.links.filter((l) => l.id !== id) },
    })
    await get().refreshPageLinks(pageId)
  },
}))
