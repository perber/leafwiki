import * as authAPI from '@/lib/api/auth'
import { create } from 'zustand'
import { persist } from 'zustand/middleware'

type UserInfo = {
  id: string
  username: string
  email: string
  role: 'admin' | 'editor' | 'viewer'
  totpEnabled: boolean
}

// Unix timestamp in seconds, matching the backend's use of time.Now().Unix().
type UnixTimestampSeconds = number

type SessionState = {
  isRefreshing: boolean
  // True once the first auth bootstrap has finished, successfully or not. Until
  // then a missing user means "not known yet", not "signed out". Not persisted:
  // every page load has to find out again.
  authBootstrapped: boolean
  accessTokenExpiresAt: UnixTimestampSeconds | null
  user: UserInfo | null
  setAccessTokenExpiresAt: (value: UnixTimestampSeconds | null) => void
  setUser: (user: UserInfo | null) => void
  setRefreshing: (value: boolean) => void
  setAuthBootstrapped: (value: boolean) => void
  logout: () => Promise<void>
}

export const useSessionStore = create<SessionState>()(
  persist(
    (set) => ({
      user: null,
      isRefreshing: false,
      authBootstrapped: false,
      accessTokenExpiresAt: null,
      setAccessTokenExpiresAt: (value) => set({ accessTokenExpiresAt: value }),
      setRefreshing: (value) => set({ isRefreshing: value }),
      setAuthBootstrapped: (value) => set({ authBootstrapped: value }),
      setUser: (user) => set({ user }),
      logout: async () => {
        try {
          await authAPI.logout()
        } catch (err) {
          console.warn('Logout failed:', err)
        } finally {
          set({ user: null, accessTokenExpiresAt: null })
        }
      },
    }),
    {
      name: 'session-storage',
      partialize: (state) => ({
        accessTokenExpiresAt: state.accessTokenExpiresAt,
        user: state.user,
      }),
    },
  ),
)
