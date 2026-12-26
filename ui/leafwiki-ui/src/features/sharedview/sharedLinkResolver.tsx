import type {
  PreviewLinkResolver,
  PreviewPageLinkProps,
} from '@/features/preview/previewLinkResolver'
import type { SharedPageLink } from '@/lib/api/shared'
import { normalizeAssetSrc } from '@/lib/assetSrc'
import type { WikilinkTarget } from '@/lib/preprocessWikilinks'
import { stripBasePath } from '@/lib/routePath'
import { useCallback, useMemo } from 'react'
import { Link } from 'react-router'
import { sharedPagePath } from './sharedPagePath'
import { useSharedViewStore } from './sharedViewStore'

// `/assets/<pageId>/<name>` plus an optional query or fragment.
const ASSET_PATH = /^\/assets\/([^/?#]+)\/([^/?#]+)([?#].*)?$/

const EMPTY_LINKS: SharedPageLink[] = []

// createSharedLinkResolver is the PreviewLinkResolver of the share-link
// viewer (ADR-0030). The page may only link to the pages the server listed in
// its `links`; every other page link and wikilink is plain text, the same
// whether its target is outside the link, unknown or ambiguous, so the view
// gives no hint about pages the link does not share. URLs are built from the
// token and the listed page IDs, never from an href. Create one per token:
// every instance calls the same hooks.
export function createSharedLinkResolver(token: string): PreviewLinkResolver {
  const pagePath = (pageId: string) => sharedPagePath(token, pageId)

  function useSharedTitleLookup() {
    const links = useSharedViewStore((s) => s.page?.links ?? EMPTY_LINKS)
    const byTitle = useMemo(() => {
      const index = new Map<string, WikilinkTarget[]>()
      for (const link of links) {
        if (link.kind !== 'wikilink') continue
        const key = link.target.toLowerCase()
        const targets = index.get(key) ?? []
        const path = pagePath(link.pageId).slice(1)
        if (!targets.some((t) => t.path === path)) targets.push({ path })
        index.set(key, targets)
      }
      return index
    }, [links])
    return useCallback(
      (title: string) => byTitle.get(title.toLowerCase()) ?? [],
      [byTitle],
    )
  }

  function SharedPageLink({ link, children }: PreviewPageLinkProps) {
    const links = useSharedViewStore((s) => s.page?.links ?? EMPTY_LINKS)
    const pageId =
      link.kind === 'page' ? linkedPageId(links, link.href) : undefined
    if (pageId === undefined) {
      // Bare text, like a link the sanitizer dropped (`javascript:`).
      return <>{children}</>
    }
    return (
      <Link
        to={pagePath(pageId)}
        className="text-brand hover:text-brand-dark no-underline hover:underline"
      >
        {children}
      </Link>
    )
  }

  // An href the server resolved (matched on the href without query and
  // fragment, decoded, like scopedread.LinkView), or the link a resolved
  // wikilink became.
  function linkedPageId(links: SharedPageLink[], href: string) {
    const bare = href.split(/[?#]/)[0]
    const target = safeDecodeURIComponent(bare)
    return links.find(
      (l) =>
        (l.kind === 'href' && l.target === target) ||
        (l.kind === 'wikilink' && pagePath(l.pageId) === bare),
    )?.pageId
  }

  return {
    useWikilinkTitleLookup: useSharedTitleLookup,
    PageLink: SharedPageLink,
    resolveAssetUrl: (src) => {
      const match = ASSET_PATH.exec(stripBasePath(normalizeAssetSrc(src)) ?? '')
      if (!match) return src
      const [, pageId, name, rest = ''] = match
      if (isDotSegment(pageId) || isDotSegment(name)) return src
      return `/api/shared/${encodeURIComponent(token)}/assets/${pageId}/${name}${rest}`
    },
    openImage: ({ src }) => {
      window.open(src, '_blank', 'noopener,noreferrer')
    },
  }
}

// `.` or `..`, also percent-encoded: the browser would resolve it out of the
// asset path it is rewritten into.
function isDotSegment(segment: string): boolean {
  const decoded = safeDecodeURIComponent(segment)
  return decoded === '.' || decoded === '..'
}

function safeDecodeURIComponent(s: string): string {
  try {
    return decodeURIComponent(s)
  } catch {
    return s
  }
}
