// Helpers for files embedded in a page (see lib/registries/fileEmbedRegistry.ts).

export function isSameOrigin(src: string): boolean {
  try {
    return new URL(src, location.origin).origin === location.origin
  } catch {
    return false
  }
}

// fileNameOf returns the decoded last path segment of src (without query or
// fragment), e.g. "Benutzer Handbuch.pdf" for "/assets/Benutzer%20Handbuch.pdf#page=2".
export function fileNameOf(src: string): string {
  const path = src.split(/[?#]/)[0]
  const name = path.slice(path.lastIndexOf('/') + 1)
  try {
    return decodeURIComponent(name)
  } catch {
    return name
  }
}
