import { API_BASE_URL } from '../config'
import { ApiError } from './auth'
import { ApiLocalizedError, isApiLocalizedErrorResponse } from './errors'

// Reads through a share link (internal/wiki/shares). The token in the path
// is the only authorization, so these requests bypass fetchWithAuth: no
// cookies or CSRF header, no Referer carrying the token, no cached copy, and
// a failure never triggers a token refresh or the login redirect.

// A link in a shared page whose target is inside the link (scopedread.LinkView).
// `target` is an href without query and fragment, percent-decoded, or the
// trimmed target of a [[wikilink]].
export type SharedPageLink = {
  kind: 'href' | 'wikilink'
  target: string
  pageId: string
}

export type SharedPage = {
  id: string
  title: string
  kind: 'page' | 'section'
  content: string
  updatedAt: string
  links: SharedPageLink[]
}

const sharedRequestInit = {
  credentials: 'omit',
  referrerPolicy: 'no-referrer',
  cache: 'no-store',
} as const satisfies RequestInit

// fetchSharedPage reads the page a link points to, or the page pageId inside
// it. Errors are ApiLocalizedError for the share_link_* codes, ApiError with
// the status otherwise; neither carries the URL.
export async function fetchSharedPage(
  token: string,
  pageId?: string,
  signal?: AbortSignal,
): Promise<SharedPage> {
  const path = pageId ? `/pages/${encodeURIComponent(pageId)}` : '/page'
  const res = await fetch(
    `${API_BASE_URL}/api/shared/${encodeURIComponent(token)}${path}`,
    { ...sharedRequestInit, signal },
  )
  if (!res.ok) {
    throw await sharedReadError(res)
  }
  const page = (await res.json()) as SharedPage
  return { ...page, links: Array.isArray(page.links) ? page.links : [] }
}

async function sharedReadError(res: Response): Promise<Error> {
  const body: unknown = await res.json().catch(() => null)
  if (isApiLocalizedErrorResponse(body)) {
    return new ApiLocalizedError(body.error)
  }
  return new ApiError(
    `shared read failed with status ${res.status}`,
    res.status,
  )
}
