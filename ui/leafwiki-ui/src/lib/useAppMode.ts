// useAppMode returns the current application mode.
import { isUnderRouteSegment, stripBasePath } from '@/lib/routePath'
import { useLocation } from 'react-router'

export type AppMode = 'edit' | 'history' | 'view' | 'dialog' | 'settings'

// based on the current route it will return the app mode
export function useAppMode(): AppMode {
  const location = useLocation()
  const pathname = stripBasePath(location.pathname) ?? location.pathname

  if (pathname.startsWith('/e/')) {
    return 'edit'
  }

  if (isUnderRouteSegment(pathname, 'history')) {
    return 'history'
  }

  if (isUnderRouteSegment(pathname, 'settings')) {
    return 'settings'
  }

  return 'view'
}
