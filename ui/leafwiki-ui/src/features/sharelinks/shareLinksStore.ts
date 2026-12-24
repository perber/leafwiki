import { ApiError } from '@/lib/api/auth'
import { fetchShareLinksSettings } from '@/lib/api/shareLinks'
import { create } from 'zustand'

// unknown: not loaded yet; unavailable: pinned off (the route answers 404);
// off/on: the admin switch; error: the settings couldn't be read.
export type ShareLinksAvailability =
  'unknown' | 'unavailable' | 'off' | 'on' | 'error'

type ShareLinksStore = {
  availability: ShareLinksAvailability
  // Reloads the settings. The last known availability stays until the answer
  // arrives, so a reopened dialog doesn't jump. Never rejects.
  loadSettings: () => Promise<void>
  // Creating a link answered share_link_disabled: switched off meanwhile.
  markSwitchedOff: () => void
}

// Counts settings requests and switch-offs; only the newest may set the
// availability, so a slow older answer can't overwrite a newer state.
let latestRequest = 0

// Holds only the switch state; a created link's token never goes here.
export const useShareLinksStore = create<ShareLinksStore>((set) => ({
  availability: 'unknown',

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
}))
