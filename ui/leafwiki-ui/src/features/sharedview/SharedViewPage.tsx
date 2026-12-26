import MarkdownPreview from '@/features/preview/MarkdownPreview'
import { useSetTitle } from '@/features/viewer/setTitle'
import { Loader2 } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useParams } from 'react-router'
import SharedLayout from './SharedLayout'
import SharedLinkUnavailable from './SharedLinkUnavailable'
import { createSharedLinkResolver } from './sharedLinkResolver'
import { useSharedViewStore, type SharedViewOwner } from './sharedViewStore'

// The public viewer of a share link: /s/<token> shows the shared page,
// /s/<token>/<pageId> a page inside the link. It sits outside the wiki's
// auth wrappers and reads only through /api/shared (#1252). The token stays
// in the route param; it never reaches a store, the title or a message.
export default function SharedViewPage() {
  const { token = '', pageId } = useParams()

  // A new link or page mounts a new body, which owns nothing in the store
  // yet: it shows the loading state from its first commit instead of the
  // previous page with the new token or page id.
  return (
    <SharedLayout>
      <SharedViewBody
        key={`${token}\u0000${pageId ?? ''}`}
        token={token}
        pageId={pageId}
      />
    </SharedLayout>
  )
}

function SharedViewBody({ token, pageId }: { token: string; pageId?: string }) {
  const { t } = useTranslation('sharedView')
  const [owner] = useState<SharedViewOwner>(() => ({}))
  const isOwn = useSharedViewStore((s) => s.owner === owner)
  const storeStatus = useSharedViewStore((s) => s.status)
  const storePage = useSharedViewStore((s) => s.page)
  const load = useSharedViewStore((s) => s.load)
  const clear = useSharedViewStore((s) => s.clear)
  const linkResolver = useMemo(() => createSharedLinkResolver(token), [token])
  const status = isOwn ? storeStatus : 'loading'
  const page = isOwn ? storePage : null

  useEffect(() => {
    void load(owner, token, pageId)
    return clear
  }, [load, clear, owner, token, pageId])

  useSetTitle({ title: status === 'ready' && page ? page.title : '' })

  if (status === 'loading') {
    return (
      <div className="flex flex-1 items-center justify-center" role="status">
        <Loader2 className="text-muted-foreground h-8 w-8 animate-spin" />
        <span className="sr-only">{t('loading.srOnly')}</span>
      </div>
    )
  }
  if (status !== 'ready' || !page) {
    return (
      <SharedLinkUnavailable reason={status === 'ready' ? 'failed' : status} />
    )
  }
  return (
    <div className="page-viewer">
      <div className="page-viewer__body">
        <article className="page-viewer__content">
          <h1 className="text-page-text mb-4 text-2xl font-semibold">
            {page.title}
          </h1>
          <MarkdownPreview content={page.content} linkResolver={linkResolver} />
        </article>
      </div>
    </div>
  )
}
