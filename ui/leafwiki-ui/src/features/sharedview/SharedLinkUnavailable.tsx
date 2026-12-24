import { useTranslation } from 'react-i18next'

type Reason = 'unavailable' | 'tooManyAttempts' | 'restoring' | 'failed'

// Why a share link shows no page. Unknown, expired and revoked links and
// pages outside the link are one state: the reader learns nothing about
// which of them it was (#1252).
export default function SharedLinkUnavailable({ reason }: { reason: Reason }) {
  const { t } = useTranslation('sharedView')

  return (
    <div className="page404-shell">
      <div className="page404" data-testid="shared-link-unavailable">
        <h1 className="page404__title">{t('unavailable.title')}</h1>
        <p className="page404__text">{t(`${reason}.description`)}</p>
      </div>
    </div>
  )
}
