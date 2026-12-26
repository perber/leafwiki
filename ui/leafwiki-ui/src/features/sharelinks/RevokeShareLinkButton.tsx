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
import { createHotkeyDefinition } from '@/lib/shortcuts/shortcutCatalog'
import { useHotKeysStore } from '@/stores/hotkeys'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { useShareLinksStore } from './shareLinksStore'

type RevokeShareLinkButtonProps = {
  pageId: string
  linkId: string
  // The element that tells this link apart from the page's other links.
  describedBy: string
}

// Revokes after a confirmation. The confirmation is an AlertDialog on top of
// the share dialog, not a DialogManager dialog: the dialog store holds one
// dialog, and opening another would close the share dialog.
export function RevokeShareLinkButton({
  pageId,
  linkId,
  describedBy,
}: RevokeShareLinkButtonProps) {
  const { t } = useTranslation('shareLinks')
  const revokePageLink = useShareLinksStore((s) => s.revokePageLink)
  const [open, setOpen] = useState(false)
  const [revoking, setRevoking] = useState(false)
  useCloseOnEscape(open, setOpen)

  const handleRevoke = async () => {
    setRevoking(true)
    try {
      await revokePageLink(pageId, linkId)
      toast.success(t('pageLinks.revokedToast'))
    } catch (err) {
      toast.error(mapApiError(err, t('pageLinks.revokeErrorFallback')).message)
    } finally {
      setRevoking(false)
    }
  }

  return (
    <AlertDialog open={open} onOpenChange={setOpen}>
      <AlertDialogTrigger asChild>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={revoking}
          aria-describedby={describedBy}
          data-testid="public-link-revoke-button"
        >
          {t('pageLinks.revokeButton')}
        </Button>
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t('revokeDialog.title')}</AlertDialogTitle>
          <AlertDialogDescription>
            {t('revokeDialog.description')}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel data-testid="public-link-revoke-cancel">
            {t('revokeDialog.cancel')}
          </AlertDialogCancel>
          <AlertDialogAction
            onClick={handleRevoke}
            data-testid="public-link-revoke-confirm"
          >
            {t('revokeDialog.confirm')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

// Escape reaches the global hotkey before Radix, and the share dialog's
// hotkey would close everything; while open, this one sits on top of it.
function useCloseOnEscape(open: boolean, setOpen: (open: boolean) => void) {
  const registerHotkey = useHotKeysStore((s) => s.registerHotkey)
  const unregisterHotkey = useHotKeysStore((s) => s.unregisterHotkey)

  useEffect(() => {
    if (!open) return
    const hotkey = createHotkeyDefinition('dialog.close', () => setOpen(false))
    registerHotkey(hotkey)
    return () => unregisterHotkey(hotkey)
  }, [open, setOpen, registerHotkey, unregisterHotkey])
}
