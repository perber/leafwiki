import { useIsMobile } from '@/lib/useIsMobile'
import { isSameOrigin } from './embedSource'

// useEmbedAsCard decides whether an embedded file is only offered as a card
// that opens it (EmbedFileCard) instead of being shown in the page. In-page
// viewers aren't usable on mobile (no pinch-zoom in most mobile browsers, fixed
// embed height). A file from another origin is never embedded either: the page
// would show whatever that site serves. Pass the resolved URL, the one the
// browser would load.
export function useEmbedAsCard(resolvedSrc: string): boolean {
  const isMobile = useIsMobile()
  return isMobile || !isSameOrigin(resolvedSrc)
}
