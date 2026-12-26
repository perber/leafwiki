import { ListView, ListViewStatus } from '@/components/ListView'
import { Button } from '@/components/ui/button'
import type { ShareLink } from '@/lib/api/shareLinks'
import { useDateTimeFormat } from '@/lib/useDateTimeFormat'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { useEffect, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { RevokeShareLinkButton } from './RevokeShareLinkButton'
import { useShareLinksStore } from './shareLinksStore'

type PageShareLinksProps = {
  pageId: string
}

// The page's existing links, each revocable. The list API never returns a
// token, so a link is shown by its metadata only and is never a URL.
//
// The list starts collapsed behind its count, which keeps the share dialog
// short. A create only changes the count and leaves the list as the user
// left it: the new link's URL above is what matters right then (#1252).
export function PageShareLinks({ pageId }: PageShareLinksProps) {
  const { t } = useTranslation('shareLinks')
  const [open, setOpen] = useState(false)
  const listId = useId()
  const loadPageLinks = useShareLinksStore((s) => s.loadPageLinks)
  // Another page's list counts as not loaded yet.
  const pageLinks = useShareLinksStore((s) =>
    s.pageLinks?.pageId === pageId ? s.pageLinks : null,
  )

  useEffect(() => {
    void loadPageLinks(pageId)
  }, [pageId, loadPageLinks])

  // Once the last link is revoked, the next one starts collapsed like the
  // first. Adjusted while rendering, so no frame shows the old state.
  if (open && pageLinks?.status === 'ready' && pageLinks.links.length === 0) {
    setOpen(false)
  }

  if (!pageLinks || pageLinks.status === 'loading') {
    return null
  }
  if (pageLinks.status === 'error') {
    return (
      <p
        className="text-muted-foreground text-sm"
        data-testid="public-link-list-error"
      >
        {t('pageLinks.loadError')}
      </p>
    )
  }
  if (pageLinks.links.length === 0) {
    // Says so instead of showing nothing: a link created in a dialog closed
    // before the answer came would otherwise be easy to miss (#1252).
    return (
      <p
        className="text-muted-foreground text-sm"
        data-testid="public-link-list-empty"
      >
        {t('pageLinks.empty')}
      </p>
    )
  }

  return (
    <div className="space-y-2">
      <h4 className="text-sm font-medium">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="-ml-2 px-2"
          aria-expanded={open}
          aria-controls={listId}
          data-testid="public-link-list-toggle"
          onClick={() => setOpen((o) => !o)}
        >
          {open ? <ChevronDown aria-hidden /> : <ChevronRight aria-hidden />}
          {t('pageLinks.heading', { count: pageLinks.links.length })}
        </Button>
      </h4>
      {/* Always there, so aria-controls never points at nothing. */}
      <div id={listId}>
        {open && (
          <ListView
            as="div"
            className="max-h-60"
            contentClassName="custom-scrollbar overflow-y-auto pr-1"
            testId="public-link-list"
          >
            {/* A real list (ListViewList is a plain div), so screen readers
              announce the number of links and each item. */}
            <ul className="list-view__list">
              {pageLinks.links.map((link) => (
                <PageShareLinkItem key={link.id} pageId={pageId} link={link} />
              ))}
            </ul>
          </ListView>
        )}
      </div>
    </div>
  )
}

function PageShareLinkItem({
  pageId,
  link,
}: {
  pageId: string
  link: ShareLink
}) {
  const { t } = useTranslation('shareLinks')
  const { formatDateTime, formatDateOnly } = useDateTimeFormat()
  const expired = link.status === 'expired'
  // The metadata describes the item's revoke button, so each one says which
  // link it revokes.
  const detailsId = useId()

  let expiry = t('pageLinks.neverExpires')
  if (link.expiresAt) {
    expiry = t(expired ? 'pageLinks.expired' : 'pageLinks.expires', {
      date: formatDateTime(link.expiresAt),
    })
  }

  return (
    <li
      className="list-view__item flex items-start justify-between gap-3"
      data-testid="public-link-list-item"
    >
      <div id={detailsId} className="min-w-0 space-y-1 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <span
            className={`inline-block rounded px-1.5 py-0.5 text-xs font-medium whitespace-nowrap ${
              expired
                ? 'bg-muted-surface text-muted-foreground'
                : 'bg-emerald-100 text-emerald-900 dark:bg-emerald-900/40 dark:text-emerald-100'
            }`}
            data-testid="public-link-status"
          >
            {t(`pageLinks.status.${link.status}`)}
          </span>
          <span>
            {t(
              link.includeChildren
                ? 'pageLinks.scope.subtree'
                : 'pageLinks.scope.page',
            )}
          </span>
        </div>
        <ListViewStatus className="flex-wrap gap-x-2 gap-y-0 py-0">
          <span>{expiry}</span>
          <span aria-hidden="true">·</span>
          <span>
            {t(`pageLinks.created.${creatorKey(link)}`, {
              date: formatDateOnly(link.createdAt),
              name: link.createdBy?.username,
            })}
          </span>
        </ListViewStatus>
      </div>
      <RevokeShareLinkButton
        pageId={pageId}
        linkId={link.id}
        describedBy={detailsId}
      />
    </li>
  )
}

// A user link without its label would show the name placeholder; it reads
// like a link whose creator is unknown.
function creatorKey(link: ShareLink): ShareLink['creatorKind'] {
  return link.creatorKind === 'user' && !link.createdBy?.username
    ? 'unknown'
    : link.creatorKind
}
