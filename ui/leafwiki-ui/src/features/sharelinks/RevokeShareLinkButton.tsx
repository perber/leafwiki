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

type RevokeShareLinkButtonProps = {
  // Revokes the link and updates the list it sits in; rejects on failure.
  onRevoke: () => Promise<void>
  // The element that tells this link apart from the other links listed.
  describedBy: string
}

// Revokes after a confirmation. The confirmation is an AlertDialog on top of
// the share dialog, not a DialogManager dialog: the dialog store holds one
// dialog, and opening another would close the share dialog.
export function RevokeShareLinkButton({
  onRevoke,
  describedBy,
}: RevokeShareLinkButtonProps) {
  const { t } = useTranslation('shareLinks')
  const [open, setOpen] = useState(false)
  const [revoking, setRevoking] = useState(false)
  useCloseOnEscape(open, setOpen)

  const handleRevoke = async () => {
    setRevoking(true)
    try {
      await onRevoke()
      toast.success(t('revokeDialog.revokedToast'))
    } catch (err) {
      toast.error(mapApiError(err, t('revokeDialog.errorFallback')).message)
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
          {t('revokeDialog.revokeButton')}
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
