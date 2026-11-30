import { render, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useLastWikiLocationStore } from '@/stores/lastWikiLocation'
import { type AppMode, useAppMode } from './useAppMode'
import { useTrackLastWikiLocation } from './useTrackLastWikiLocation'

vi.mock('@/lib/config', () => ({ BASE_PATH: '/wiki' }))

// The app's router runs with basename = BASE_PATH, so useLocation() already
// returns the path without the base; these tests mirror that setup.
function wrapperFor(browserPath: string) {
  return ({ children }: { children: ReactNode }) => (
    <MemoryRouter basename="/wiki" initialEntries={[browserPath]}>
      {children}
    </MemoryRouter>
  )
}

describe('useAppMode under a base path', () => {
  it.each<[string, AppMode]>([
    ['/wiki/settings', 'settings'],
    ['/wiki/settings/', 'settings'],
    ['/wiki/settings/account', 'settings'],
    ['/wiki/settings?tab=x', 'settings'],
    ['/wiki/settings#top', 'settings'],
    ['/wiki/settings-1', 'view'],
    ['/wiki/settingsfoo', 'view'],
    ['/wiki/settings-1?next=/settings/', 'view'],
    ['/wiki/settings-1#/settings', 'view'],
    ['/wiki/docs/settings', 'view'],
    ['/wiki/history', 'history'],
    ['/wiki/history-1', 'view'],
  ])('%s is in %s mode', (path, mode) => {
    expect(
      renderHook(() => useAppMode(), { wrapper: wrapperFor(path) }).result
        .current,
    ).toBe(mode)
  })
})

describe('useTrackLastWikiLocation under a base path', () => {
  beforeEach(() => {
    useLastWikiLocationStore.setState({ location: null })
  })

  function Harness() {
    useTrackLastWikiLocation()
    return null
  }

  it.each<[string, string | null]>([
    ['/wiki/settings', null],
    ['/wiki/settings/account', null],
    ['/wiki/settings-1', '/settings-1'],
    ['/wiki/settingsfoo', '/settingsfoo'],
    ['/wiki/docs/settings', '/docs/settings'],
  ])('%s remembers %s', (path, remembered) => {
    render(<Harness />, { wrapper: wrapperFor(path) })
    expect(useLastWikiLocationStore.getState().location?.pathname ?? null).toBe(
      remembered,
    )
  })
})
