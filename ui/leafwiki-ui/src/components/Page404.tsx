import { Button } from '@/components/ui/button'
import { lookupPath } from '@/lib/api/pages'
import { findPagesBySlug, searchFlatPageSearchItems } from '@/lib/pageSearch'
import { DIALOG_CREATE_PAGE_BY_PATH } from '@/lib/registries'
import { useIsReadOnly } from '@/lib/useIsReadOnly'
import { useDialogsStore } from '@/stores/dialogs'
import { useTreeStore } from '@/stores/tree'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'

type Page404Props = {
  targetPath?: string
  allowCreate?: boolean
}

export default function Page404({
  targetPath,
  allowCreate = false,
}: Page404Props) {
  const { t } = useTranslation('common')
  const readOnlyMode = useIsReadOnly()
  const openDialog = useDialogsStore((s) => s.openDialog)
  const byId = useTreeStore((s) => s.byId)
  const flatPages = useTreeStore((s) => s.flatPages)
  // Pages with the same slug (the page was probably moved), else close matches.
  const suggestions = useMemo(() => {
    if (!targetPath) return []
    const ids = new Set(findPagesBySlug(targetPath, byId).map((n) => n.id))
    if (ids.size > 0) return flatPages.filter((item) => ids.has(item.id))
    const slug = targetPath.split('/').filter(Boolean).pop()
    if (!slug) return []
    return searchFlatPageSearchItems(flatPages, slug.replaceAll('-', ' '), 5)
  }, [targetPath, byId, flatPages])
  const [lookupState, setLookupState] = useState<{
    path: string | null
    canCreate: boolean
  }>({
    path: null,
    canCreate: false,
  })

  useEffect(() => {
    if (!allowCreate || !targetPath) return

    let active = true

    const loadLookup = async () => {
      try {
        const lookup = await lookupPath(targetPath)
        if (active) {
          setLookupState({
            path: targetPath,
            canCreate: lookup.canCreate && !lookup.exists,
          })
        }
      } catch {
        if (active) {
          setLookupState({
            path: targetPath,
            canCreate: false,
          })
        }
      }
    }

    void loadLookup()

    return () => {
      active = false
    }
  }, [allowCreate, targetPath])

  const showCreate =
    Boolean(targetPath) &&
    allowCreate &&
    lookupState.path === targetPath &&
    lookupState.canCreate &&
    !readOnlyMode

  return (
    <div className="page404-shell">
      <div className="page404" data-testid="page404">
        <h1 className="page404__title">{t('page404.heading')}</h1>
        <p className="page404__text">{t('page404.body')}</p>
        {suggestions.length > 0 && (
          <>
            <p className="page404__text mt-4">
              {t('page404.suggestionsHeading')}
            </p>
            <ul
              className="page404__suggestions"
              data-testid="page404-suggestions"
            >
              {suggestions.map((item) => (
                <li key={item.id}>
                  <Link
                    className="page404__suggestion-link"
                    to={`/${item.path}`}
                  >
                    {item.breadcrumb}
                  </Link>
                </li>
              ))}
            </ul>
          </>
        )}
        {showCreate && (
          <>
            <p className="page404__text">{t('page404.createPrompt')}</p>
            <Button
              className="mt-4"
              data-testid="page404-create-page-button"
              onClick={() =>
                openDialog(DIALOG_CREATE_PAGE_BY_PATH, {
                  initialPath: targetPath,
                  readOnlyPath: true,
                  forwardToEditMode: true,
                })
              }
              variant={'outline'}
            >
              {t('page404.createButton')}
            </Button>
          </>
        )}
      </div>
    </div>
  )
}
