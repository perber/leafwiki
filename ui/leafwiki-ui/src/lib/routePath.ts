import { BASE_PATH } from './config'

/**
 * Browser/router URL helpers.
 *
 * This file is responsible for route URLs that may include the configured
 * frontend base path and the viewer/editor route prefixes.
 *
 * It should not contain wiki-domain rules such as parent-page calculation or
 * Markdown link resolution. Those belong in `wikiPath.ts`.
 */
export function normalizeBasePath(base: string | undefined | null): string {
  if (!base || base === '/') return ''
  base = base.startsWith('/') ? base : `/${base}`
  return base.replace(/\/+$/, '')
}

const BASE = normalizeBasePath(BASE_PATH)

/** Ensures a pathname is represented as a route path with a leading slash. */
function ensureLeadingSlash(pathname: string): string {
  if (!pathname) {
    return '/'
  }
  return pathname.startsWith('/') ? pathname : `/${pathname}`
}

/** Adds the configured router base path to an already computed route path. */
export function withBasePath(p: string): string {
  if (!BASE) return p
  return BASE + (p.startsWith('/') ? p : `/${p}`)
}

/**
 * Removes the configured router base path from a browser pathname.
 *
 * Returns `null` when the pathname does not belong to the configured base.
 */
export function stripBasePath(pathname: string): string | null {
  pathname = ensureLeadingSlash(pathname)
  if (!BASE) return pathname
  if (pathname === BASE) return '/'
  if (pathname.startsWith(BASE + '/')) {
    const stripped = pathname.slice(BASE.length)
    return ensureLeadingSlash(stripped)
  }
  return null
}

/**
 * Reports whether a router path (base path already stripped) is the top-level
 * route `/<segment>` or below it. Matches whole segments only, so a page slug
 * that merely starts with the segment name (`/settings-1`) is not under it.
 */
export function isUnderRouteSegment(
  pathname: string,
  segment: string,
): boolean {
  const root = `/${segment}`
  return pathname === root || pathname.startsWith(`${root}/`)
}

/**
 * Builds the internal editor route for a wiki page path.
 *
 * Input may already be a browser pathname or a wiki path. The result is always
 * a router path without the configured browser base path.
 */
export function buildEditUrl(pathname: string): string {
  let p = stripBasePath(pathname)
  if (p === null) return `/e${ensureLeadingSlash(pathname)}`
  if (p.startsWith('/e/')) return p
  if (p.startsWith('/')) {
    p = p.slice(1)
  }

  return `/e/${p}`
}

/**
 * Builds the internal history route for a wiki page path.
 *
 * Input may already be a browser pathname or a wiki path. The result is always
 * a router path without the configured browser base path.
 */
export function buildHistoryUrl(pathname: string): string {
  let p = stripBasePath(pathname)
  if (p === null) return `/history${ensureLeadingSlash(pathname)}`
  if (p === '/history' || p === '/history/') return '/history/'
  if (p.startsWith('/history/')) return p
  if (p.startsWith('/')) {
    p = p.slice(1)
  }

  return `/history/${p}`
}

/**
 * Builds the internal permalink route for a page.
 *
 * The slug segment is decorative and may become stale after rename/move.
 */
export function buildPermalinkPath(id: string, slug?: string): string {
  const encodedID = encodeURIComponent(id)
  const normalizedSlug = slug?.trim()

  if (!normalizedSlug) {
    return `/p/${encodedID}`
  }

  return `/p/${encodedID}/${encodeURIComponent(normalizedSlug)}`
}

/**
 * Builds the browser URL for the editor, including the configured base path.
 */
export function buildBrowserEditUrl(pathname: string): string {
  const normalized = ensureLeadingSlash(pathname)
  if (normalized.startsWith('/e/')) {
    return withBasePath(normalized)
  }
  return withBasePath(buildEditUrl(pathname))
}

/**
 * Converts a router pathname back to the viewer route.
 *
 * This removes the configured base path and strips the `/e/` editor prefix when
 * present. The result is still a router/view route path, not a lookup key.
 */
export function buildViewUrl(pathname: string): string {
  const stripped = stripBasePath(pathname)
  pathname = stripped ?? ensureLeadingSlash(pathname)

  if (pathname.startsWith('/e/')) return pathname.slice(3)
  if (pathname === '/history' || pathname === '/history/') return '/'
  if (pathname.startsWith('/history/')) return pathname.slice('/history'.length)
  return pathname
}

/**
 * Builds the absolute browser URL for a route path: origin, configured base
 * path and the path. Without a window (no browser), returns the path with the
 * base path only.
 */
export function toAbsoluteUrl(routePath: string): string {
  const path = withBasePath(routePath)
  if (typeof window === 'undefined') {
    return path
  }
  return new URL(path, window.location.origin).toString()
}
