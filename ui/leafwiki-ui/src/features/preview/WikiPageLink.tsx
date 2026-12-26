import { Link } from 'react-router'

import { Button } from '@/components/ui/button'
import { TooltipWrapper } from '@/components/TooltipWrapper'
import { suggestSlug } from '@/lib/api/pages'
import { createNavigationVisitState } from '@/lib/navigationVisit'
import {
  DIALOG_CREATE_PAGE_BY_PATH,
  DIALOG_WIKILINK_DISAMBIGUATION,
} from '@/lib/registries'
import { useAppMode } from '@/lib/useAppMode'
import { useIsReadOnly } from '@/lib/useIsReadOnly'
import { getWikiLinkSearchAndHash, toWikiLookupPath } from '@/lib/wikiPath'
import { useDialogsStore } from '@/stores/dialogs'
import { useTreeStore } from '@/stores/tree'
import { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { PreviewPageLinkProps } from './previewLinkResolver'
import { currentWikiRoutePath } from './previewHelpers'

// The wiki's page links (wikiLinkResolver): resolved against the tree store;
// missing targets offer to create the page unless the wiki is read-only.
export function WikiPageLink({
  link,
  children,
  ...props
}: PreviewPageLinkProps) {
  const { t } = useTranslation('viewer')
  const openDialog = useDialogsStore((s) => s.openDialog)
  const getPageByPath = useTreeStore((s) => s.getPageByPath)
  const getPageById = useTreeStore((s) => s.getPageById)

  const editMode = useAppMode() === 'edit'
  const readOnly = useIsReadOnly()

  // Subscribe to the target itself: a stable lookup function such as
  // `getPageByPath` never triggers a re-render when the tree arrives or
  // changes, so the link would keep its stale resolved/broken state.
  const lookupPath = link.kind === 'page' ? link.lookupPath : null
  const targetPage = useTreeStore((s) =>
    lookupPath === null ? null : (s.byPath[lookupPath] ?? null),
  )

  if (link.kind === 'ambiguous') {
    const { title } = link
    return (
      <Button
        variant="link"
        onClick={() => openDialog(DIALOG_WIKILINK_DISAMBIGUATION, { title })}
        className="text-brand hover:text-brand-dark m-0 p-0 text-base no-underline hover:no-underline"
      >
        {children}
      </Button>
    )
  }

  if (link.kind === 'notFound') {
    const { title } = link
    if (!readOnly) {
      return (
        <Button
          variant="link"
          onClick={async () => {
            // Create the new page in the same folder as the page containing
            // the link, not at the wiki root.
            const currentPage = getPageByPath(
              toWikiLookupPath(currentWikiRoutePath(props.path)),
            )
            const parentId = currentPage?.parentId ?? ''
            const folderPath = parentId
              ? (getPageById(parentId)?.path ?? '')
              : ''

            // Ask the server for a valid slug so the create-page dialog
            // receives a proper path instead of the raw title (which may
            // contain spaces or special characters).
            const slug = await suggestSlug(parentId, title).catch(() => '')
            const initialPath = [folderPath, slug || title]
              .filter(Boolean)
              .join('/')
            openDialog(DIALOG_CREATE_PAGE_BY_PATH, {
              initialPath,
              initialTitle: title,
              forwardToEditMode: !editMode,
            })
          }}
          className="text-error hover:text-error/80 m-0 p-0 text-base no-underline hover:no-underline"
        >
          {children}
        </Button>
      )
    }
    return (
      <BrokenLinkTooltip label={t('markdownPreview.brokenLinkTooltip')}>
        {children}
      </BrokenLinkTooltip>
    )
  }

  /**
   * When a page link is internal and not an asset link and the page doesn't exist yet,
   * we will color the link in red and offer to create the page. Via the CreatePageByPathDialog.
   * link.routePath is the absolute path, relative paths are already resolved.
   **/
  const pageExists = !!targetPage
  if (!pageExists && !readOnly) {
    return (
      <Button
        variant="link"
        onClick={() => {
          openDialog(DIALOG_CREATE_PAGE_BY_PATH, {
            initialPath: link.lookupPath,
            readOnlyPath: true,
            forwardToEditMode: !editMode,
          })
        }}
        className="text-error hover:text-error/80 m-0 p-0 text-base no-underline hover:no-underline"
      >
        {children}
      </Button>
    )
  }

  if (!pageExists) {
    return (
      <BrokenLinkTooltip label={t('markdownPreview.brokenLinkTooltip')}>
        {children}
      </BrokenLinkTooltip>
    )
  }

  return (
    <Link
      to={{ pathname: link.routePath, ...getWikiLinkSearchAndHash(link.href) }}
      state={createNavigationVisitState()}
      {...props}
      className="no-underline hover:underline"
    >
      {children}
    </Link>
  )
}

function BrokenLinkTooltip({
  children,
  label,
}: {
  children: ReactNode
  label: string
}) {
  return (
    <TooltipWrapper label={label}>
      <span className="text-error cursor-default">{children}</span>
    </TooltipWrapper>
  )
}
