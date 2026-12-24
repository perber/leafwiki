import type { ShareLink } from '@/lib/api/shareLinks'
import { useDateTimeFormat } from '@/lib/useDateTimeFormat'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

// What the labels read of a link: the page's links and the admin list of all
// links share them.
export type ShareLinkLabelSource = Pick<
  ShareLink,
  'includeChildren' | 'createdAt' | 'expiresAt' | 'creatorKind' | 'createdBy'
> & { status: string }

export type ShareLinkLabels = {
  scope: (link: ShareLinkLabelSource) => string
  expiry: (link: ShareLinkLabelSource) => string
  created: (link: ShareLinkLabelSource) => string
}

// The texts that describe a link: what it opens, when it expires and who
// created it when.
export function useShareLinkLabels(): ShareLinkLabels {
  const { t } = useTranslation('shareLinks')
  const { formatDateTime, formatDateOnly } = useDateTimeFormat()

  return useMemo(
    () => ({
      scope: (link) =>
        t(link.includeChildren ? 'link.scope.subtree' : 'link.scope.page'),
      expiry: (link) => {
        if (!link.expiresAt) {
          return t('link.neverExpires')
        }
        return t(isExpired(link) ? 'link.expired' : 'link.expires', {
          date: formatDateTime(link.expiresAt),
        })
      },
      created: (link) =>
        t(`link.created.${creatorKey(link)}`, {
          date: formatDateOnly(link.createdAt),
          name: link.createdBy?.username,
        }),
    }),
    [t, formatDateTime, formatDateOnly],
  )
}

// The server's status decides for active and expired links. Dangling wins
// over expired there, so for any other status the date tells.
function isExpired(link: ShareLinkLabelSource): boolean {
  if (link.status === 'active' || link.status === 'expired') {
    return link.status === 'expired'
  }
  return !!link.expiresAt && Date.parse(link.expiresAt) <= Date.now()
}

// A user link without its label would show the name placeholder; it reads
// like a link whose creator is unknown.
function creatorKey(link: ShareLinkLabelSource): ShareLink['creatorKind'] {
  return link.creatorKind === 'user' && !link.createdBy?.username
    ? 'unknown'
    : link.creatorKind
}
