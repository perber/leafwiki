import { describe, expect, it } from 'vitest'
import reserved from './reservedTopLevelRoutes.json'
import { createLeafWikiRouter } from './router'

// Every flag combination, so a route that only exists behind a flag still
// counts. Today all top-level routes are unconditional and the flags only
// pick the element, but the contract must not depend on that.
const flagCombinations = [false, true].flatMap((isReadOnlyViewer) =>
  [false, true].flatMap((authDisabled) =>
    [false, true].flatMap((enableRevision) =>
      ['', 'https://idp.example.com/login'].flatMap((loginUrl) =>
        [false, true].map(
          (smtpEnabled) =>
            [
              isReadOnlyViewer,
              authDisabled,
              enableRevision,
              loginUrl,
              smtpEnabled,
            ] as const,
        ),
      ),
    ),
  ),
)

type RouteLike = { path?: string; children?: RouteLike[] }

// addFirstSegments adds the first literal segment of every route's full path,
// nested ones included: a child of a pathless layout route or of '/' starts a
// top-level URL too. '/p/:id/:slug?' gives 'p'; '/', '*' and params give
// nothing.
function addFirstSegments(
  routes: RouteLike[],
  parentPath: string,
  segments: Set<string>,
) {
  for (const route of routes) {
    const path = route.path ?? ''
    const fullPath = path.startsWith('/')
      ? path
      : `${parentPath.replace(/\/$/, '')}/${path}`
    const first = fullPath.replace(/^\/+/, '').split('/')[0]
    if (first && first !== '*' && !first.startsWith(':')) {
      segments.add(first)
    }
    addFirstSegments(route.children ?? [], fullPath, segments)
  }
}

function topLevelSegments(): Set<string> {
  const segments = new Set<string>()
  for (const flags of flagCombinations) {
    addFirstSegments(createLeafWikiRouter(...flags).routes, '', segments)
  }
  return segments
}

// reservedTopLevelRoutes.json is read by internal/http/reserved_slugs_test.go,
// which checks that every entry is a reserved slug at the root
// (rootReservedSlugs in internal/core/tree/slug_service.go).
describe('reservedTopLevelRoutes.json', () => {
  const routes = topLevelSegments()

  it.each([...routes].sort())(
    'lists the top-level route segment %s',
    (segment) => {
      expect(
        reserved.segments,
        `add "${segment}" to src/features/router/reservedTopLevelRoutes.json and to rootReservedSlugs in internal/core/tree/slug_service.go`,
      ).toContain(segment)
    },
  )

  it.each([...reserved.segments].sort())(
    'has a top-level route for %s',
    (segment) => {
      expect(
        [...routes],
        `"${segment}" has no top-level route in router.tsx; remove it from reservedTopLevelRoutes.json`,
      ).toContain(segment)
    },
  )
})
