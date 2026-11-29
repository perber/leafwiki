/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { createLeafWikiRouter } from './router'

// The contract lives with the backend, which embeds it and reserves each
// segment at the root (internal/http/reserved_top_level.go, ADR-0027). The app
// must not import it: the Docker frontend stage copies only ui/leafwiki-ui.
// Vitest runs with cwd set to the package root (ui/leafwiki-ui).
const reservedPath = '../../internal/http/reserved_top_level_spa_routes.json'
const reserved = JSON.parse(
  readFileSync(resolve(process.cwd(), reservedPath), 'utf8'),
) as { segments: string[] }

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

describe('reserved_top_level_spa_routes.json', () => {
  const routes = topLevelSegments()

  it.each([...routes].sort())(
    'lists the top-level route segment %s',
    (segment) => {
      expect(
        reserved.segments,
        `add "${segment}" to ${reservedPath}`,
      ).toContain(segment)
    },
  )

  it.each([...reserved.segments].sort())(
    'has a top-level route for %s',
    (segment) => {
      expect(
        [...routes],
        `"${segment}" has no top-level route in router.tsx; remove it from ${reservedPath}`,
      ).toContain(segment)
    },
  )
})
