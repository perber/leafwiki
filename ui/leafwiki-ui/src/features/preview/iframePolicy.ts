// Decides whether a raw <iframe> in page content may be shown (ADR-0028).
// Pure: MarkdownIframe passes the admin's allowlist (iframeAllowedHosts from
// /api/config) and the page's origin.

export type IframeResolution =
  | { kind: 'embed'; src: string }
  | {
      kind: 'blocked'
      // 'host': a well-formed https URL whose host is not allowed.
      // 'invalid': not an absolute https URL on the default port without
      // credentials.
      reason: 'host' | 'invalid'
      // The host as the URL parser read it, for 'host'.
      host?: string
      // Where a fallback link may point: only http(s) URLs without
      // credentials.
      href?: string
    }

// 1–4 digits, optionally px or %. Anything else (other units, calc(), a CSS
// injection) is ignored so the default size applies.
const DIMENSION = /^(\d{1,4})(px|%)?$/

// resolveIframe returns the URL to frame, or why the iframe is blocked.
// The src must parse as an absolute URL on its own (relative paths, /api,
// assets and //host forms throw without a base), use https on the default
// port, carry no username or password, and its host must match an allowed
// host exactly (lowercased, trailing dot dropped; no subdomains or
// suffixes). The wiki's own host is never framed, on any port: a framed wiki
// page would run with the viewer's session. The embed src is the parser's
// re-serialized URL, never the author's string.
export function resolveIframe(
  rawSrc: string,
  allowedHosts: readonly string[],
  pageOrigin: string,
): IframeResolution {
  let url: URL
  try {
    url = new URL(rawSrc)
  } catch {
    return { kind: 'blocked', reason: 'invalid' }
  }
  const hasCredentials = url.username !== '' || url.password !== ''
  const linkable =
    !hasCredentials && (url.protocol === 'https:' || url.protocol === 'http:')
  if (url.protocol !== 'https:' || hasCredentials || url.port !== '') {
    return linkable
      ? { kind: 'blocked', reason: 'invalid', href: url.href }
      : { kind: 'blocked', reason: 'invalid' }
  }

  url.hostname = url.hostname.toLowerCase().replace(/\.$/, '')
  const host = url.hostname
  if (host === pageHostname(pageOrigin) || !allowedHosts.includes(host)) {
    return { kind: 'blocked', reason: 'host', host, href: url.href }
  }
  return { kind: 'embed', src: url.href }
}

// iframeDimension turns an author's width or height into a CSS length, or
// undefined when the value is not a plain number of pixels or a percentage.
export function iframeDimension(value: unknown): string | undefined {
  if (typeof value !== 'string' && typeof value !== 'number') return undefined
  const match = DIMENSION.exec(String(value))
  if (!match) return undefined
  return `${match[1]}${match[2] ?? 'px'}`
}

// pageHostname normalizes the wiki's own host like an iframe host
// (lowercased, trailing dot dropped), so https://wiki.example.com./ still
// counts as wiki.example.com.
function pageHostname(pageOrigin: string): string {
  try {
    return new URL(pageOrigin).hostname.toLowerCase().replace(/\.$/, '')
  } catch {
    return ''
  }
}
