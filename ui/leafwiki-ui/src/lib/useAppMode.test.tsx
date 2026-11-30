import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter } from 'react-router'
import { describe, expect, it } from 'vitest'
import { type AppMode, useAppMode } from './useAppMode'

function renderAppMode(pathname: string): AppMode {
  const wrapper = ({ children }: { children: ReactNode }) => (
    <MemoryRouter initialEntries={[pathname]}>{children}</MemoryRouter>
  )
  return renderHook(() => useAppMode(), { wrapper }).result.current
}

describe('useAppMode', () => {
  it.each<[string, AppMode]>([
    ['/', 'view'],
    ['/docs/intro', 'view'],
    ['/e/docs/intro', 'edit'],
    ['/e-1', 'view'],
    ['/history', 'history'],
    ['/history/', 'history'],
    ['/history/docs/intro', 'history'],
    ['/history-1', 'view'],
    ['/historyfoo', 'view'],
    ['/settings', 'settings'],
    ['/settings/', 'settings'],
    ['/settings/account', 'settings'],
    // A top-level page whose slug only starts with "settings" is a normal page.
    ['/settings-1', 'view'],
    ['/settingsfoo', 'view'],
    ['/docs/settings', 'view'],
  ])('%s is in %s mode', (pathname, mode) => {
    expect(renderAppMode(pathname)).toBe(mode)
  })
})
