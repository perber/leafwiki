// The viewer URL of a page inside a share link, or of the shared page itself
// without a page id. Built from the token and the page ID the server
// returned, never from an href. An empty page id is no page id (#1252).
export function sharedPagePath(token: string, pageId?: string): string {
  const base = `/s/${encodeURIComponent(token)}`
  return pageId ? `${base}/${encodeURIComponent(pageId)}` : base
}
