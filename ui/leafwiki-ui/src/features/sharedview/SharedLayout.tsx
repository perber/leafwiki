import { withBasePath } from '@/lib/routePath'
import { useBrandingStore } from '@/stores/branding'
import type { ReactNode } from 'react'

// The frame of the share-link viewer. Unlike AppLayout it has no sidebar,
// search, user menu or page actions, and nothing in it links into the wiki:
// the reader has no account (#1252).
export default function SharedLayout({ children }: { children: ReactNode }) {
  const siteName = useBrandingStore((s) => s.siteName)
  const logoFile = useBrandingStore((s) => s.logoFile)
  const logoVersion = useBrandingStore((s) => s.logoVersion)

  return (
    <div className="bg-background flex min-h-screen flex-col">
      <header className="border-surface-border border-b">
        <div className="mx-auto flex h-14 w-full max-w-5xl items-center gap-2 px-4 sm:px-8">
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
      <main className="flex flex-1 flex-col">{children}</main>
    </div>
  )
}
