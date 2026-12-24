import { useTranslation } from 'react-i18next'

type ShareLinkStatusBadgeProps = {
  status: string
}

// A newer server may send a status this client doesn't know yet.
const KNOWN: readonly string[] = ['active', 'expired', 'dangling']

// Active links stand out; every other status opens nothing.
export function ShareLinkStatusBadge({ status }: ShareLinkStatusBadgeProps) {
  const { t } = useTranslation('shareLinks')
  return (
    <span
      className={`inline-block rounded px-1.5 py-0.5 text-xs font-medium whitespace-nowrap ${
        status === 'active'
          ? 'bg-emerald-100 text-emerald-900 dark:bg-emerald-900/40 dark:text-emerald-100'
          : 'bg-muted-surface text-muted-foreground'
      }`}
      data-testid="public-link-status"
    >
      {t(
        KNOWN.includes(status)
          ? `link.status.${status}`
          : 'link.status.unknown',
      )}
    </span>
  )
}
