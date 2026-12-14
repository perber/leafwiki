import Page404 from '@/components/Page404'
import { formatRelativeTime } from '@/lib/formatDate'
import {
  createNavigationVisitState,
  getNavigationVisitKey,
} from '@/lib/navigationVisit'
import {
  DIALOG_COPY_PAGE,
  DIALOG_DELETE_PAGE_CONFIRMATION,
  DIALOG_PAGE_PERMALINK,
} from '@/lib/registries'
import { buildHistoryUrl } from '@/lib/routePath'
import { FavoriteToggleButton } from '@/features/favorites/FavoriteToggleButton'
import { getPageAttachments, type PageAttachment } from '@/lib/api/assets'
import { hiddenPanelSectionIds } from '@/lib/panelSections'
import { pinPage } from '@/lib/api/pages'
import { createHotkeyDefinition } from '@/lib/shortcuts/shortcutCatalog'
import { useScrollRestoration } from '@/lib/useScrollRestoration'
import { cn } from '@/lib/utils'
import {
  getParentWikiRoutePath,
  getWikiTargetRoutePath,
  toWikiLookupPath,
} from '@/lib/wikiPath'
import { useConfigStore } from '@/stores/config'
import { useDialogsStore } from '@/stores/dialogs'
import { useHotKeysStore } from '@/stores/hotkeys'
import { useLayoutPortalsStore } from '@/stores/layoutPortals'
import { useSessionStore } from '@/stores/session'
import { useTocPanelStore } from '@/stores/tocPanel'
import { useTreeStore } from '@/stores/tree'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { createPortal } from 'react-dom'
import { useLocation, useNavigate } from 'react-router'
import { BacklinkInfo } from '../links/LinkInfo'
import { extractTocEntries } from '../preview/extractTocEntries'
import MarkdownPreview from '../preview/MarkdownPreview'
import { buildAttachmentsSection } from './attachmentsSection'
import {
  visiblePanelSections,
  withoutHiddenSections,
} from '../preview/pagePanelSection'
import { TocDropdownButton } from '../preview/TocDropdownButton'
import { TocSidePanel } from '../preview/TocSidePanel'
import { shouldShowToc } from '../preview/tocVisibility'
import { useHeadingsSection } from '../preview/useHeadingsSection'
import Breadcrumbs from './Breadcrumbs'
import EmptySectionChildrenList from './EmptySectionChildrenList'
import { PageMetadata } from './PageMetadata'
import { useHighlightsSection } from './useHighlightsSection'
import { useMovedPageRedirect } from './useMovedPageRedirect'
import { useScrollToHeadline } from './useScrollToHeadline'
import { useScrollToSearchQuery } from './useScrollToSearchQuery'
import { useSetPageTitle } from './useSetPageTitle'
import { useToolbarActions } from './useToolbarActions'
import { useViewerStore } from './viewer'

function displayUser(label?: { username: string }) {
  return label?.username || null
}

export default function PageViewer() {
  const { t } = useTranslation('viewer')
  const location = useLocation()
  const { pathname } = location
  const navigate = useNavigate()
  const openDialog = useDialogsStore((state) => state.openDialog)
  const registerHotkey = useHotKeysStore((state) => state.registerHotkey)
  const unregisterHotkey = useHotKeysStore((state) => state.unregisterHotkey)
  const openNode = useTreeStore((state) => state.openNode)
  const setPinnedLocally = useTreeStore((s) => s.setPinnedLocally)
  const loading = useViewerStore((s) => s.isLoading)
  const error = useViewerStore((s) => s.error)
  const notFound = useViewerStore((s) => s.notFound)
  const loadedPath = useViewerStore((s) => s.loadedPath)
  const page = useViewerStore((s) => s.page)
  const loadPageData = useViewerStore((s) => s.loadPageData)
  const clearViewer = useViewerStore((s) => s.clear)
  const isPinned = useTreeStore((s) =>
    page ? (s.byId[page.id]?.pinned ?? false) : false,
  )
  const isLoggedIn = useSessionStore((s) => s.user !== null)

  const actions = {
    pageKind: page?.kind,
    printPage: useCallback(() => {
      window.print()
    }, []),
    editPage: useCallback(() => {
      clearViewer()
      navigate(`/e/${page?.path || ''}`)
    }, [page, navigate, clearViewer]),
    showHistory: useCallback(() => {
      navigate(buildHistoryUrl(page?.path || pathname), {
        state: createNavigationVisitState(),
      })
    }, [navigate, page, pathname]),
    showPermalink: useCallback(() => {
      if (!page) return
      openDialog(DIALOG_PAGE_PERMALINK, { page })
    }, [page, openDialog]),
    deletePage: useCallback(() => {
      openDialog(DIALOG_DELETE_PAGE_CONFIRMATION, {
        pageId: page?.id,
        redirectTo: getParentWikiRoutePath(page?.path || '/'),
      })
    }, [page, openDialog]),
    copyPage: useCallback(() => {
      if (!page) return
      openDialog(DIALOG_COPY_PAGE, { sourcePage: page })
    }, [page, openDialog]),
    isPinned,
    onPinToggle: useCallback(() => {
      if (!page) return
      const newPinned = !isPinned
      pinPage(page.id, page.version, newPinned)
        .then((updated) => {
          setPinnedLocally(page.id, newPinned, updated.version)
          toast.success(
            isPinned ? t('pinned.unpinSuccess') : t('pinned.pinSuccess'),
          )
        })
        .catch(() => toast.error(t('pinned.pinError')))
    }, [page, isPinned, setPinnedLocally, t]),
  }

  useScrollRestoration(getNavigationVisitKey(location), loading)
  useScrollToHeadline({ content: page?.content || '', isLoading: loading })
  useScrollToSearchQuery({ content: page?.content || '', isLoading: loading })
  useToolbarActions(actions)
  useSetPageTitle({ page, settled: notFound || !!error })

  const lookupPath = toWikiLookupPath(pathname)
  useEffect(() => {
    loadPageData?.(lookupPath)
  }, [lookupPath, loadPageData])
  // The first render after a route change still holds the previous route's notFound.
  useMovedPageRedirect(!loading && notFound && loadedPath === lookupPath)

  useEffect(() => {
    if (!page?.id) return
    openNode(page.id)
  }, [openNode, page?.id])

  const renderError = () => {
    if (!loading && notFound) {
      return (
        <Page404 allowCreate targetPath={getWikiTargetRoutePath(pathname)} />
      )
    }
    if (!loading && error) {
      return <p className="page-viewer__error">Error: {error}</p>
    }
    return null
  }

  const tocEntries = useMemo(
    () => (page ? extractTocEntries(page.content) : []),
    [page],
  )
  const [attachments, setAttachments] = useState<PageAttachment[]>([])

  useEffect(() => {
    if (!page?.id) {
      setAttachments([])
      return
    }

    let cancelled = false
    getPageAttachments(page.id)
      .then((files) => {
        if (!cancelled) setAttachments(files)
      })
      .catch(() => {
        if (!cancelled) setAttachments([])
      })

    return () => {
      cancelled = true
    }
  }, [page?.id])

  const alwaysShowToc = useConfigStore((s) => s.pageDisplay.alwaysShowToc)
  // Set on the subheader, metadata bar and viewer alike: the first two are
  // portaled/rendered outside .page-viewer and must follow the same width
  // (index.css, [data-content-width]).
  const contentWidth = useConfigStore((s) => s.pageDisplay.contentWidth)
  const showToc = shouldShowToc(tocEntries.length, alwaysShowToc)
  const visibleTocEntries = useMemo(
    () => (showToc ? tocEntries : []),
    [showToc, tocEntries],
  )
  // One headings section (and so one scroll spy) for both the dropdown and
  // the side panel. Sections render in this order; see ADR-0021.
  const headingsSection = useHeadingsSection(visibleTocEntries)
  const highlightsSection = useHighlightsSection({
    content: page?.content,
    isLoading: loading,
  })
  const pageDisplay = useConfigStore((s) => s.pageDisplay)
  const panelSections = useMemo(
    () =>
      withoutHiddenSections(
        [
          headingsSection,
          highlightsSection,
          buildAttachmentsSection(attachments),
        ],
        hiddenPanelSectionIds(pageDisplay),
      ),
    [headingsSection, highlightsSection, attachments, pageDisplay],
  )
  const showRightPane = visiblePanelSections(panelSections).length > 0

  const toggleTocCollapsed = useTocPanelStore((state) => state.toggleCollapsed)
  const tocCollapsed = useTocPanelStore((state) => state.collapsed)

  useEffect(() => {
    if (!showRightPane) return

    const tocToggleHotkey = createHotkeyDefinition(
      'viewer.toc.toggle',
      toggleTocCollapsed,
    )
    registerHotkey(tocToggleHotkey)

    return () => unregisterHotkey(tocToggleHotkey)
  }, [showRightPane, toggleTocCollapsed, registerHotkey, unregisterHotkey])

  const editorName = displayUser(page?.metadata?.lastAuthor)
  const updatedRelative = formatRelativeTime(page?.metadata?.updatedAt)
  const showUpdated = updatedRelative
  const subheaderRoot = useLayoutPortalsStore((state) => state.subheaderRoot)
  const tocPaneRoot = useLayoutPortalsStore((state) => state.tocPaneRoot)

  const subheader =
    page && !error && subheaderRoot
      ? createPortal(
          <div
            className={cn(
              'page-viewer__subheader print:hidden',
              showRightPane &&
                (tocCollapsed
                  ? 'page-viewer__subheader--toc-reserved-collapsed'
                  : 'page-viewer__subheader--toc-reserved'),
            )}
            data-content-width={contentWidth}
          >
            <div className="page-viewer__subheader-inner">
              <div className="page-viewer__subheader-main">
                <div className="page-viewer__subheader-copy">
                  <Breadcrumbs />
                  {showUpdated && (
                    <div className="page-viewer__metadata">
                      <span className="page-viewer__metadata-item">
                        {editorName
                          ? t('section.updatedByLabel', {
                              editor: editorName,
                              time: updatedRelative,
                            })
                          : t('section.updatedLabel', {
                              time: updatedRelative,
                            })}
                      </span>
                    </div>
                  )}
                </div>
                {isLoggedIn && (
                  <FavoriteToggleButton
                    pageId={page.id}
                    size={16}
                    className="page-viewer__favorite-toggle"
                  />
                )}
              </div>
              {showRightPane && (
                <div className="page-viewer__toc-button">
                  <TocDropdownButton sections={panelSections} />
                </div>
              )}
            </div>
          </div>,
          subheaderRoot,
        )
      : null

  const tocPane =
    showRightPane && page && !error && tocPaneRoot
      ? createPortal(<TocSidePanel sections={panelSections} />, tocPaneRoot)
      : null

  return (
    <>
      {subheader}
      {tocPane}
      {page && !error && (
        <div
          className="page-viewer__metadata-bar hidden sm:block print:hidden"
          data-content-width={contentWidth}
        >
          <div className="page-viewer__metadata-bar-inner">
            <PageMetadata page={page} />
          </div>
        </div>
      )}
      <div className="page-viewer" data-content-width={contentWidth}>
        {page && !error && (
          <div className="page-viewer__body">
            <article className="page-viewer__content">
              <MarkdownPreview content={page.content} path={page.path} />
              <EmptySectionChildrenList page={page} />
            </article>
            <BacklinkInfo />
          </div>
        )}
        {renderError()}
      </div>
    </>
  )
}
