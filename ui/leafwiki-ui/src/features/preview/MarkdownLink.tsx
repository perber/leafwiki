import { withBasePath } from '@/lib/routePath'
import {
  normalizeWikiRoutePath,
  resolveWikiLinkPath,
  toWikiLookupPath,
} from '@/lib/wikiPath'
import { AnchorHTMLAttributes, ReactNode } from 'react'
import { currentWikiRoutePath } from './previewHelpers'
import type {
  PreviewLinkResolver,
  PreviewPageLink,
} from './previewLinkResolver'
import { wikiLinkResolver } from './wikiLinkResolver'

function safeDecodeURIComponent(s: string): string {
  try {
    return decodeURIComponent(s)
  } catch {
    return s
  }
}

function isWebHref(href: string): boolean {
  return /^(https?:|\/\/)/i.test(href)
}

function isInternalHref(href: string): boolean {
  return (
    href !== '' &&
    !isWebHref(href) &&
    !href.startsWith('http') &&
    !href.startsWith('mailto:') &&
    !href.startsWith('#')
  )
}

function isAssetHref(href: string): boolean {
  return href.startsWith('assets/') || href.startsWith('/assets/')
}

interface MarkdownLinkProps extends AnchorHTMLAttributes<HTMLAnchorElement> {
  href?: string
  children?: ReactNode
  path?: string
  node?: unknown
  resolveAssetUrl?: (src: string) => string
  linkResolver?: PreviewLinkResolver
}

export function MarkdownLink({
  href,
  children,
  node,
  resolveAssetUrl,
  linkResolver = wikiLinkResolver,
  ...props
}: MarkdownLinkProps) {
  void node

  if (href === undefined) {
    return <>{children}</>
  }

  const pageLink = toPageLink(href, props.path)
  if (pageLink !== null) {
    const { PageLink } = linkResolver
    return (
      <PageLink link={pageLink} {...props}>
        {children}
      </PageLink>
    )
  }

  const isWebLink = isWebHref(href)
  let isSameOrigin = false
  if (isWebLink) {
    try {
      const url = new URL(href, window.location.href)
      isSameOrigin =
        (url.protocol === 'http:' || url.protocol === 'https:') &&
        url.origin === window.location.origin
    } catch {
      // Malformed web URLs must not enter wiki path resolution.
    }
  }

  if (isInternalHref(href) && isAssetHref(href)) {
    const path = href.startsWith('/assets/')
      ? href
      : '/assets/' + href.slice('assets/'.length)

    const resolvedPath = resolveAssetUrl?.(path) ?? path
    const assetHref = withBasePath(resolvedPath)
    return (
      <a
        href={assetHref}
        {...props}
        target="_blank"
        rel="noopener noreferrer"
        className="text-brand hover:text-brand-dark no-underline hover:underline"
      >
        {children}
      </a>
    )
  }

  return (
    <a
      href={href}
      {...props}
      target={isSameOrigin || href.startsWith('#') ? undefined : '_blank'}
      rel="noopener noreferrer"
      className="text-brand hover:text-brand-dark no-underline hover:underline"
    >
      {children}
    </a>
  )
}

// Classifies an href as a link to a wiki page: a wikilink that matched
// several pages or none, or an internal, non-asset path (absolute like
// "/stoff/change" or relative to the current page like "../stoff/change",
// "child-page", "./foo"). Everything else stays with MarkdownLink.
function toPageLink(href: string, path?: string): PreviewPageLink | null {
  if (href.startsWith('wikilink-ambiguous:')) {
    return {
      kind: 'ambiguous',
      title: safeDecodeURIComponent(href.slice('wikilink-ambiguous:'.length)),
    }
  }
  if (href.startsWith('wikilink-notfound:')) {
    return {
      kind: 'notFound',
      title: safeDecodeURIComponent(href.slice('wikilink-notfound:'.length)),
    }
  }
  if (!isInternalHref(href) || isAssetHref(href)) {
    return null
  }
  const routePath = href.startsWith('/')
    ? normalizeWikiRoutePath(href)
    : resolveWikiLinkPath(currentWikiRoutePath(path), href)
  // The lookup path is the path without leading /, query and hash.
  return {
    kind: 'page',
    href,
    routePath,
    lookupPath: toWikiLookupPath(routePath),
  }
}
