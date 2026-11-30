import { findPagesBySlug } from '@/lib/pageSearch'
import { getWikiTargetRoutePath } from '@/lib/wikiPath'
import { useTreeStore } from '@/stores/tree'
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { useLocation, useNavigate } from 'react-router'
import { toast } from 'sonner'

// Sends a not-found page to the one page elsewhere with the same slug, so
// bookmarks survive a move. Several or no matches are listed by Page404.
export function useMovedPageRedirect(notFound: boolean) {
  const { t } = useTranslation('viewer')
  const navigate = useNavigate()
  const { pathname, hash } = useLocation()
  const byId = useTreeStore((s) => s.byId)

  useEffect(() => {
    if (!notFound) return
    const from = getWikiTargetRoutePath(pathname)
    const hits = findPagesBySlug(from, byId)
    if (hits.length !== 1) return
    navigate(`/${hits[0].path}${hash}`, { replace: true })
    toast.info(t('movedPage.redirected', { from }))
  }, [notFound, pathname, hash, byId, navigate, t])
}
