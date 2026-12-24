import { fetchWithAuth } from './auth'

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
  creatorKind: 'user' | 'publicEditor' | 'deletedUser' | 'unknown'
  createdAt: string
  expiresAt?: string
  status: 'active' | 'expired'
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
 * Rejects with an ApiLocalizedError carrying code `share_link_disabled`
 * (HTTP 403) while an admin has switched share links off.
 */
export async function createShareLink(
  pageId: string,
  input: CreateShareLinkInput,
): Promise<CreatedShareLink> {
  return await fetchWithAuth<CreatedShareLink>(
    `/api/pages/${pageId}/share-links`,
    {
      method: 'POST',
      body: JSON.stringify(input),
    },
  )
}
