import BaseDialog from '@/components/BaseDialog'
import type { Page } from '@/lib/api/pages'
import {
  DIALOG_PAGE_PERMALINK,
  shareDialogSectionRegistry,
} from '@/lib/registries'
import type { ShareDialogSectionContext } from '@/lib/registries/shareDialogSectionRegistry'
import { useSessionStore } from '@/stores/session'
import { Fragment } from 'react'
import { useTranslation } from 'react-i18next'

type PermalinkDialogProps = {
  page: Pick<Page, 'id' | 'slug' | 'title'>
}

// The "Share {{item}}" dialog. Its content is the registered share dialog
// sections (ADR-0031); the permalink is the first of them.
export function PermalinkDialog({ page }: PermalinkDialogProps) {
  const { t } = useTranslation('page')
  const role = useSessionStore((s) => s.user?.role)
  // Built field by field: callers pass the whole Page, sections get only
  // what the seam promises (ADR-0031).
  const ctx: ShareDialogSectionContext = {
    page: { id: page.id, slug: page.slug, title: page.title },
    role,
  }

  const handleClose = () => true

  return (
    <BaseDialog
      dialogTitle={t('permalinkDialog.title')}
      dialogDescription={t('permalinkDialog.description', {
        title: page.title,
      })}
      dialogType={DIALOG_PAGE_PERMALINK}
      onClose={handleClose}
      onConfirm={async () => false}
      testidPrefix="permalink-dialog"
      cancelButton={{
        label: t('permalinkDialog.close'),
        variant: 'outline',
      }}
    >
      {/* The sections scroll inside the dialog so the footer with Close
          stays in view however many there are. 16rem leaves room for the
          header, the footer and the dialog padding; -m-1/p-1 keep focus
          rings from being clipped by the scroll box. */}
      <div
        className="custom-scrollbar -m-1 grid max-h-[calc(100dvh-16rem)] gap-4 overflow-y-auto p-1"
        data-testid="permalink-dialog-body"
      >
        {shareDialogSectionRegistry.getSections(ctx).map((section) => (
          <Fragment key={section.id}>{section.render(ctx)}</Fragment>
        ))}
      </div>
    </BaseDialog>
  )
}

export default PermalinkDialog
