// Records the current route into useLastWikiLocationStore whenever the app is
// not on a Settings page. Mounted once from AppLayout, which stays mounted
// across view/edit/history/settings navigations, so by the time SettingsLayout
// reads the store it holds the location the user came from.

import { useLastWikiLocationStore } from '@/stores/lastWikiLocation'
import { isUnderRouteSegment, stripBasePath } from '@/lib/routePath'
import { useEffect } from 'react'
import { useLocation } from 'react-router'

function isSettingsPath(pathname: string) {
  const path = stripBasePath(pathname) ?? pathname
  return isUnderRouteSegment(path, 'settings')
}

export function useTrackLastWikiLocation() {
  const location = useLocation()
  const setLocation = useLastWikiLocationStore((s) => s.setLocation)

  useEffect(() => {
    if (isSettingsPath(location.pathname)) return
    setLocation({
      pathname: location.pathname,
      search: location.search,
      state: location.state,
    })
  }, [location.pathname, location.search, location.state, setLocation])
}
