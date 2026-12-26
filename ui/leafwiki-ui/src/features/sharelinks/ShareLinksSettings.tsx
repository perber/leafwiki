import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { mapApiError } from '@/lib/api/errors'
import { Link2, Link2Off, Loader2 } from 'lucide-react'
import { useEffect, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useSetTitle } from '../viewer/setTitle'
import { AllShareLinks } from './AllShareLinks'
import { useShareLinksStore } from './shareLinksStore'

// Settings > Public links: the admin switch for share links (#1252,
// ADR-0028). Shaped like PublicAccessSettings; the state lives in
// shareLinksStore so an open share dialog follows a change.
export default function ShareLinksSettings() {
  const { t } = useTranslation('shareLinks')
  useSetTitle({ title: t('settings.pageTitle') })

  const availability = useShareLinksStore((s) => s.availability)
  const envManaged = useShareLinksStore((s) => s.envManaged)
  const loadSettings = useShareLinksStore((s) => s.loadSettings)
  const switchSharing = useShareLinksStore((s) => s.switchSharing)

  const [saving, setSaving] = useState(false)
  const allLinksHeadingId = useId()

  useEffect(() => {
    void loadSettings()
  }, [loadSettings])

  const apply = async (enabled: boolean) => {
    setSaving(true)
    try {
      await switchSharing(enabled)
      toast.success(
        enabled ? t('settings.enabledToast') : t('settings.disabledToast'),
      )
    } catch (err) {
      // Pinned or pinned off meanwhile (the store has read the error): the
      // view now explains it, the server's English message adds nothing.
      const { envManaged, availability } = useShareLinksStore.getState()
      const explained = envManaged || availability === 'unavailable'
      toast.error(
        explained
          ? t('settings.updateError')
          : mapApiError(err, t('settings.updateError')).message,
      )
    } finally {
      setSaving(false)
    }
  }

  const on = availability === 'on'
  // Switched off, links stay revocable; pinned off, the list route is gone.
  const known = availability === 'on' || availability === 'off'

  return (
    <div className="settings" data-testid="share-links-settings">
      <h1 className="settings__title">{t('settings.pageTitle')}</h1>
      <div className="settings__section">
        <h2 className="settings__section-title">
          {t('settings.sectionTitle')}
        </h2>
        <p className="settings__section-description">
          {t('settings.sectionDescription')}
        </p>

        <div className="settings__field">
          {availability === 'unknown' && (
            <Loader2 className="text-muted h-4 w-4 animate-spin" />
          )}
          {availability === 'unavailable' && (
            <div
              className="settings__notice"
              data-testid="share-links-unavailable"
            >
              <span>{t('settings.unavailable')}</span>
            </div>
          )}
          {availability === 'error' && (
            <p
              className="text-muted-foreground text-sm"
              data-testid="share-links-load-error"
            >
              {t('settings.loadError')}
            </p>
          )}
          {known && (
            <>
              <p
                className="settings__status-line"
                data-testid="share-links-status"
              >
                {on ? (
                  <Link2 className="settings__status-icon" aria-hidden />
                ) : (
                  <Link2Off className="settings__status-icon" aria-hidden />
                )}
                {on ? t('settings.statusOn') : t('settings.statusOff')}
              </p>
              <p className="settings__section-description">
                {t('settings.keptNote')}
              </p>

              {envManaged ? (
                <div
                  className="settings__notice"
                  data-testid="share-links-env-managed"
                >
                  <strong>{t('settings.envManagedTitle')}</strong>
                  <span>{t('settings.envManagedDescription')}</span>
                </div>
              ) : on ? (
                <Button
                  variant="outline"
                  disabled={saving}
                  onClick={() => void apply(false)}
                  data-testid="share-links-disable"
                >
                  {saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
                  {t('settings.disableButton')}
                </Button>
              ) : (
                <AlertDialog>
                  <AlertDialogTrigger asChild>
                    <Button disabled={saving} data-testid="share-links-enable">
                      {saving && (
                        <Loader2 className="mr-2 h-4 w-4 animate-spin" />
                      )}
                      {t('settings.enableButton')}
                    </Button>
                  </AlertDialogTrigger>
                  <AlertDialogContent>
                    <AlertDialogHeader>
                      <AlertDialogTitle>
                        {t('settings.confirmTitle')}
                      </AlertDialogTitle>
                      <AlertDialogDescription>
                        {t('settings.confirmDescription')}
                      </AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                      <AlertDialogCancel>
                        {t('settings.cancel')}
                      </AlertDialogCancel>
                      <AlertDialogAction
                        onClick={() => void apply(true)}
                        data-testid="share-links-confirm"
                      >
                        {t('settings.confirmAction')}
                      </AlertDialogAction>
                    </AlertDialogFooter>
                  </AlertDialogContent>
                </AlertDialog>
              )}
            </>
          )}
        </div>
      </div>

      {known && (
        <div className="settings__section">
          <h2 id={allLinksHeadingId} className="settings__section-title">
            {t('allLinks.sectionTitle')}
          </h2>
          <p className="settings__section-description">
            {t('allLinks.sectionDescription')}
          </p>
          <AllShareLinks labelledBy={allLinksHeadingId} />
        </div>
      )}
    </div>
  )
}
