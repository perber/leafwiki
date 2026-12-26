import {
  fetchAllShareLinks,
  revokeShareLink,
  type AdminShareLink,
} from '@/lib/api/shareLinks'
import { bcp47 } from '@/lib/dateLocale'
import { useDateTimeFormat } from '@/lib/useDateTimeFormat'
import { useEffect, useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { RevokeShareLinkButton } from './RevokeShareLinkButton'
import { ShareLinkStatusBadge } from './ShareLinkStatusBadge'
import { useShareLinksStore } from './shareLinksStore'
import { useShareLinkLabels, type ShareLinkLabels } from './useShareLinkLabels'

type ListState =
  | { status: 'loading' }
  | { status: 'error' }
  | { status: 'ready'; links: AdminShareLink[] }

const COLUMNS = [
  'page',
  'status',
  'scope',
  'created',
  'expires',
  'views',
  'lastOpened',
  'actions',
] as const

type AllShareLinksProps = {
  // The heading that names the table.
  labelledBy?: string
}

// Built once per list, not per row.
type RowFormats = {
  labels: ShareLinkLabels
  numbers: Intl.NumberFormat
  formatDateTime: (value?: string) => string
}

// Settings > Public links: every link of the wiki for admins (#1252). The
// list lives in component state, not in shareLinksStore: it is loaded fresh
// each time the page opens and shares only the API client with the share
// dialog. The API never returns tokens, so no link here opens a share URL.
export function AllShareLinks({ labelledBy }: AllShareLinksProps) {
  const { t, i18n } = useTranslation('shareLinks')
  const { formatDateTime } = useDateTimeFormat()
  const labels = useShareLinkLabels()
  const formats = useMemo<RowFormats>(
    () => ({
      labels,
      numbers: new Intl.NumberFormat(bcp47(i18n.language)),
      formatDateTime,
    }),
    [labels, i18n.language, formatDateTime],
  )
  const [state, setState] = useState<ListState>({ status: 'loading' })

  useEffect(() => {
    const controller = new AbortController()
    fetchAllShareLinks(controller.signal).then(
      (links) => {
        if (!controller.signal.aborted) setState({ status: 'ready', links })
      },
      () => {
        if (!controller.signal.aborted) setState({ status: 'error' })
      },
    )
    return () => controller.abort()
  }, [])

  // Rejects on failure, so the button keeps the link and shows the error.
  const revoke = async (link: AdminShareLink) => {
    await revokeShareLink(link.id)
    setState((s) =>
      s.status === 'ready'
        ? { ...s, links: s.links.filter((l) => l.id !== link.id) }
        : s,
    )
    // A share dialog showing this page's links follows (it reloads only
    // while it shows this page).
    void useShareLinksStore.getState().refreshPageLinks(link.pageId)
  }

  let message: { testId: string; text: string } | null = null
  if (state.status === 'loading') {
    message = { testId: 'all-share-links-loading', text: t('allLinks.loading') }
  } else if (state.status === 'error') {
    message = { testId: 'all-share-links-error', text: t('allLinks.loadError') }
  } else if (state.links.length === 0) {
    message = { testId: 'all-share-links-empty', text: t('allLinks.empty') }
  }

  return (
    <div className="settings__table-card" data-testid="all-share-links">
      <div className="settings__table-scroll">
        <table className="settings__table" aria-labelledby={labelledBy}>
          <thead className="settings__table-head">
            <tr>
              {COLUMNS.map((column) => (
                <th key={column} className="settings__table-header-cell">
                  {t(`allLinks.column.${column}`)}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {message && (
              <tr>
                <td
                  colSpan={COLUMNS.length}
                  className="settings__table-body-message"
                  data-testid={message.testId}
                >
                  {message.text}
                </td>
              </tr>
            )}
            {state.status === 'ready' &&
              state.links.map((link) => (
                <AllShareLinksRow
                  key={link.id}
                  link={link}
                  formats={formats}
                  onRevoke={() => revoke(link)}
                />
              ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

function AllShareLinksRow({
  link,
  formats: { labels, numbers, formatDateTime },
  onRevoke,
}: {
  link: AdminShareLink
  formats: RowFormats
  onRevoke: () => Promise<void>
}) {
  const { t } = useTranslation('shareLinks')
  // The page and creation tell this link apart for its revoke button.
  const pageId = useId()
  const createdId = useId()

  return (
    <tr className="settings__table-row" data-testid="all-share-links-row">
      <td id={pageId} className="settings__table-cell">
        {link.page ? (
          <Link to={`/${link.page.path}`} className="underline">
            {link.page.title || link.page.path}
          </Link>
        ) : (
          <span className="text-muted-foreground">
            {t('allLinks.deletedPage')}
          </span>
        )}
      </td>
      <td className="settings__table-cell">
        <ShareLinkStatusBadge status={link.status} />
      </td>
      <td className="settings__table-cell">{labels.scope(link)}</td>
      <td id={createdId} className="settings__table-cell">
        {labels.created(link)}
      </td>
      <td className="settings__table-cell">{labels.expiry(link)}</td>
      <td className="settings__table-cell" data-testid="all-share-links-views">
        {numbers.format(link.views)}
      </td>
      <td
        className="settings__table-cell"
        data-testid="all-share-links-last-opened"
      >
        {link.lastAccessedAt
          ? formatDateTime(link.lastAccessedAt)
          : t('allLinks.neverOpened')}
      </td>
      <td className="settings__actions-cell">
        <RevokeShareLinkButton
          onRevoke={onRevoke}
          describedBy={`${pageId} ${createdId}`}
        />
      </td>
    </tr>
  )
}
