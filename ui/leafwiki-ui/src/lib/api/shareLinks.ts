import { fetchWithAuth } from './auth'
import { asApiLocalizedError } from './errors'

// Share links (#1252), internal/wiki/sharelinks. Every route needs an editor
// or admin in a browser session; pinned off by --enable-share-links=false,
// the routes don't exist and answer 404.

export type ShareLinksSettings = {
  enabled: boolean
  envManaged: boolean
}

export type CreateShareLinkInput = {
  includeChildren?: boolean
  // Required with includeChildren (share_link_missing_subtree_confirmation).
  confirmSubtree?: boolean
  // RFC 3339, in the future; omitted = never expires.
  expiresAt?: string
}

export type ShareLink = {
  id: string
  pageId: string
  includeChildren: boolean
  // Set only when creatorKind is user.
  createdBy?: { id: string; username: string }
  creatorKind: 'user' | 'publicEditor' | 'deletedUser' | 'unknown'
  createdAt: string
  expiresAt?: string
  status: 'active' | 'expired'
}

// A link in the admin list of all links (GET /api/share-links).
export type AdminShareLink = Omit<ShareLink, 'status'> & {
  // dangling: the page is gone (wins over expired); opens nothing.
  status: 'active' | 'expired' | 'dangling'
  // Omitted for a dangling link. path is the route path, no leading slash.
  page?: { title: string; path: string }
  // Page reads through the link; stored about once a minute.
  views: number
  // UTC, RFC 3339; null when never opened.
  lastAccessedAt: string | null
}

export type CreatedShareLink = {
  link: ShareLink
  // Returned only here, never again: keep it out of stores and logs.
  token: string
}

export async function fetchShareLinksSettings(
  signal?: AbortSignal,
): Promise<ShareLinksSettings> {
  return await fetchWithAuth<ShareLinksSettings>('/api/share-links/settings', {
    signal,
  })
}

/**
 * Switches share links on or off for the whole instance (admins only).
 * Rejects with an ApiLocalizedError carrying code `share_link_env_managed`
 * (HTTP 409) when --enable-share-links pins the setting.
 */
export async function updateShareLinksSettings(
  enabled: boolean,
): Promise<{ enabled: boolean }> {
  return await fetchWithAuth<{ enabled: boolean }>(
    '/api/admin/settings/share-links',
    {
      method: 'PUT',
      body: JSON.stringify({ enabled }),
    },
  )
}

/**
 * Rejects with an ApiLocalizedError carrying code `share_link_disabled`
 * (HTTP 403) while an admin has switched share links off.
 */
export async function createShareLink(
  pageId: string,
  input: CreateShareLinkInput,
): Promise<CreatedShareLink> {
  return await fetchWithAuth<CreatedShareLink>(
    `/api/pages/${encodeURIComponent(pageId)}/share-links`,
    {
      method: 'POST',
      body: JSON.stringify(input),
    },
  )
}

/** The page's links, newest first, expired ones included; never tokens. */
export async function fetchPageShareLinks(
  pageId: string,
  signal?: AbortSignal,
): Promise<ShareLink[]> {
  return await fetchWithAuth<ShareLink[]>(
    `/api/pages/${encodeURIComponent(pageId)}/share-links`,
    {
      signal,
    },
  )
}

/**
 * Every link of the wiki, newest first, with its page and views; never
 * tokens. Admins only (403 otherwise, also with --disable-auth).
 */
export async function fetchAllShareLinks(
  signal?: AbortSignal,
): Promise<AdminShareLink[]> {
  return await fetchWithAuth<AdminShareLink[]>('/api/share-links', { signal })
}

/**
 * Revokes a link. Idempotent: a link that is already gone (HTTP 404 with code
 * `share_link_not_found`, e.g. revoked in another tab) counts as revoked. Any
 * other failure rejects, a 404 without that code too (pinned off, the route
 * doesn't exist).
 */
export async function revokeShareLink(id: string): Promise<void> {
  try {
    await fetchWithAuth(`/api/share-links/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    })
  } catch (err) {
    if (asApiLocalizedError(err)?.code !== 'share_link_not_found') {
      throw err
    }
  }
}
