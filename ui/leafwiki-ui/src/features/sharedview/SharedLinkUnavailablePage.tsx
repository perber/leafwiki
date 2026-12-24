import { useSetTitle } from '@/features/viewer/setTitle'
import SharedLayout from './SharedLayout'
import SharedLinkUnavailable from './SharedLinkUnavailable'

// A path under /s that is no share-link URL (/s, /s/, extra segments). It
// looks like any unavailable link and makes no request (#1252).
export default function SharedLinkUnavailablePage() {
  useSetTitle({ title: '' })

  return (
    <SharedLayout>
      <SharedLinkUnavailable reason="unavailable" />
    </SharedLayout>
  )
}
