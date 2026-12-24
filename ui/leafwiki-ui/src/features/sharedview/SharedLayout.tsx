import { Button } from '@/components/ui/button'
import { withBasePath } from '@/lib/routePath'
import { useIsMobile } from '@/lib/useIsMobile'
import { useBrandingStore } from '@/stores/branding'
import { MenuIcon } from 'lucide-react'
import { useEffect, useState, type MouseEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useLocation } from 'react-router'

// The frame of the share-link viewer. Unlike AppLayout it has no search, user
// menu or page actions, and nothing in it links into the wiki: the reader has
// no account (#1252). `nav`, the link's own navigation, sits beside the page,
// at mobile width in a drawer that closes on navigation and on resizing,
// and locks page scrolling while open, like the wiki sidebar in AppLayout.
export default function SharedLayout({
  children,
  nav,
}: {
  children: ReactNode
  nav?: ReactNode
}) {
  const { t } = useTranslation('sharedView')
  const siteName = useBrandingStore((s) => s.siteName)
  const logoFile = useBrandingStore((s) => s.logoFile)
  const logoVersion = useBrandingStore((s) => s.logoVersion)
  const isMobile = useIsMobile()
  const { pathname } = useLocation()
  const [drawerOpen, setDrawerOpen] = useState(false)
  const drawerContext = `${pathname}\u0000${isMobile}`
  const [openedIn, setOpenedIn] = useState(drawerContext)
  if (openedIn !== drawerContext) {
    setOpenedIn(drawerContext)
    setDrawerOpen(false)
  }
  const drawerShown = !!nav && isMobile && drawerOpen

  useEffect(() => {
    if (!drawerShown) return
    const previous = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = previous
    }
  }, [drawerShown])

  // A link in the drawer closes it, also the link of the page already shown,
  // where the path does not change.
  const closeOnLink = (e: MouseEvent) => {
    if (e.target instanceof Element && e.target.closest('a')) {
      setDrawerOpen(false)
    }
  }

  return (
    <div className="bg-background flex min-h-screen flex-col">
      {/* 55px with the border, like the wiki header, so the drawer and the
          shared .app-layout__sidebar-overlay-mobile backdrop start below it. */}
      <header className="border-surface-border bg-background sticky top-0 z-30 h-[55px] border-b">
        <div className="mx-auto flex h-full w-full max-w-5xl items-center gap-2 px-4 sm:px-8">
          {nav && isMobile && (
            <Button
              variant="outline"
              size="icon"
              className="h-8 w-8"
              onClick={() => setDrawerOpen(!drawerOpen)}
              aria-label={t('nav.open')}
              aria-expanded={drawerOpen}
            >
              <MenuIcon />
            </Button>
          )}
          {logoFile ? (
            <img
              src={`${withBasePath(`/branding/${logoFile}`)}?v=${logoVersion}`}
              alt=""
              className="h-7 w-auto"
            />
          ) : (
            <span aria-hidden="true">🌿</span>
          )}
          <span className="text-interface-text font-semibold">{siteName}</span>
        </div>
      </header>
      <div className="flex flex-1">
        {nav && !isMobile && (
          <aside className="border-surface-border sticky top-[55px] max-h-[calc(100dvh-55px)] w-64 shrink-0 self-start overflow-y-auto border-r p-2">
            {nav}
          </aside>
        )}
        {drawerShown && (
          <>
            <button
              type="button"
              className="app-layout__sidebar-overlay-mobile"
              onClick={() => setDrawerOpen(false)}
              aria-label={t('nav.close')}
            />
            <aside
              className="bg-surface border-surface-border fixed top-[55px] left-0 z-30 h-[calc(100dvh-55px)] w-80 max-w-[85vw] overflow-y-auto border-r p-2"
              onClick={closeOnLink}
            >
              {nav}
            </aside>
          </>
        )}
        <main className="flex min-w-0 flex-1 flex-col">{children}</main>
      </div>
    </div>
  )
}
