import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { CreateShareLinkForm } from './CreateShareLinkForm'
import { PageShareLinks } from './PageShareLinks'
import { useShareLinksStore } from './shareLinksStore'

type PublicLinkSectionProps = {
  pageId: string
}

// The share dialog section for public share links (#1252, ADR-0031). The
// registration gates it on the role; whether links exist at all is known
// only after the settings request, so it renders nothing until then. It
// must never throw: the nearest error boundary would blank the whole app.
export function PublicLinkSection({ pageId }: PublicLinkSectionProps) {
  const { t } = useTranslation('shareLinks')
  const availability = useShareLinksStore((s) => s.availability)
  const loadSettings = useShareLinksStore((s) => s.loadSettings)
  const markSwitchedOff = useShareLinksStore((s) => s.markSwitchedOff)
  const refreshPageLinks = useShareLinksStore((s) => s.refreshPageLinks)

  useEffect(() => {
    void loadSettings()
  }, [loadSettings])

  if (availability === 'unknown' || availability === 'unavailable') {
    return null
  }

  return (
    <section
      className="space-y-3 border-t pt-4"
      data-testid="public-link-section"
    >
      <h3 className="text-sm font-semibold">{t('section.title')}</h3>
      {availability === 'on' && (
        <>
          <p className="text-muted-foreground text-sm">
            {t('section.description')}
          </p>
          <CreateShareLinkForm
            pageId={pageId}
            onSwitchedOff={markSwitchedOff}
            onCreated={() => void refreshPageLinks(pageId)}
          />
        </>
      )}
      {availability === 'off' && (
        <p
          className="text-muted-foreground text-sm"
          data-testid="public-link-switched-off"
        >
          {t('section.switchedOffNote')}
        </p>
      )}
      {availability === 'error' && (
        <p
          className="text-muted-foreground text-sm"
          data-testid="public-link-load-error"
        >
          {t('section.loadError')}
        </p>
      )}
      {/* Switched off, links stay stored and revocable: still listed. */}
      {(availability === 'on' || availability === 'off') && (
        <PageShareLinks pageId={pageId} />
      )}
    </section>
  )
}
