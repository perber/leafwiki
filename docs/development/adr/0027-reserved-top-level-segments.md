# ADR-0027: The top-level URL namespace is declared in `internal/http` and injected into the tree

## Status

Proposed (2026-11-29)

## Context

A page directly under the root has the URL `/<slug>`. Every first path segment that a server
route (`/api`, `/assets`, `/static`, `/branding`, `/avatars`) or an SPA route (`/settings`,
`/login`, `/p/:id`, …) answers must therefore be unavailable as a top-level slug, or the page is
unreachable: a top-level page named `static` was shadowed by the embedded frontend's `/static`
route, and the reservation that fixed it covered only that one name. The follow-up reserved every route name,
but only directly under the root ([#1887](https://github.com/perber/leafwiki/pull/1887)), and
tests compared the list against `engine.Routes()` and the SPA router
([#1894](https://github.com/perber/leafwiki/pull/1894)).

The names were still hand-kept copies in the wrong layer: `internal/core/tree/slug_service.go`
held a list of route names, `internal/http/shell.go` its own list of server prefixes, and the
SPA's segments lived in a JSON file under `ui/leafwiki-ui`. `core/tree` must not know about
HTTP routes ([layers](../conventions.md#layers-and-where-code-goes)), and several components
built their own `SlugService`, so nothing guaranteed they all enforced the same names.

Reservations are asymmetric: removing one later is free, adding one later hits the top-level
pages created in between. `edit` and `user` have no route today and stay reserved for that
reason.

Constraints: the tree is loaded (and logs a WARN for each top-level page with a reserved slug)
in `NewWiki` before the router is built; which routes exist depends on the configuration
(revisions, API keys, auth mode, embedded frontend); the Docker frontend stage copies only
`ui/leafwiki-ui`, so the app bundle cannot import files from elsewhere in the repository.

## Decision

- `internal/core/tree` hard-codes only the structural names `index` and `assets`, reserved at
  every level. The names reserved directly under the root are a required parameter:
  `tree.NewSlugService(rootReserved []string)` (lower-cased; `nil` reserves only the structural
  names, visible at the call site). `tree.NewTreeService(dir, slugs)` takes the instance at
  construction and passes it to its node store; there is no setter and no default. The tree's
  create, rename, move, path lookup and reconstruct WARN use that instance. The structural
  names keep `IsValidSlug`'s message; the tree also rejects them on every create, rename and
  move with `tree.ErrSlugStructural`, which the page API reports as `page_slug_structural`,
  not as the top-level `page_slug_reserved`.
- `internal/http/reserved_top_level.go` declares the top-level URL namespace:
  `serverTopLevelSegments` (the shell's reserved prefixes derive from it), the SPA route
  segments embedded from `internal/http/reserved_top_level_spa_routes.json`, and
  `legacyReservedTopLevel`. `ReservedTopLevelSegments()` returns their sorted union. A slice
  that registers a new top-level route adds its segment to `serverTopLevelSegments`; a new SPA
  route adds its segment to the JSON file.
- The composition root (`internal/wiki/wiki_boot.go`) builds one immutable
  `tree.NewSlugService(httpinternal.ReservedTopLevelSegments())` and passes it to the tree, the
  page use cases, the assets and the importer (planner, executor, content transformer). The
  importer does not import `internal/http`.
- Tests enforce completeness: `internal/http/reserved_slugs_test.go` compares the declaration
  with `engine.Routes()` over the route-gating router options (legacy entries must have no
  route), `reservedTopLevelRoutes.test.ts` compares the JSON with `createLeafWikiRouter` under
  every flag combination, and
  `internal/wiki/reserved_top_level_test.go` checks through `NewWiki` that every entry path
  (create, path lookup, rename, move, import plan) rejects or suffixes a reserved name at the
  root and allows it below.
- The UI reads the JSON only in that test (`readFileSync` relative to the package root), never in
  app code.

## Alternatives considered

- **Derive the names from `engine.Routes()` at runtime**: the tree is loaded and its WARN logged
  before the router exists, and the route set depends on the configuration, so a page could
  become reserved or free by toggling a flag. A declared list plus a completeness test gives the
  same safety without either problem.
- **Generate the list (Go and TS) from one source at build time**: a generator and a "generated
  file is up to date" check for sixteen names (fifteen reserved only at the root once the
  structural `assets` is dropped); the embedded JSON with two tests does the same
  with less machinery.
- **An optional parameter with the current list as default**: a component built without the
  injection would silently enforce a stale list, the exact drift this decision removes.

## Consequences

- One place per kind of name: structural names in `core/tree`, the URL namespace in
  `internal/http`, the wiring in the composition root. A new route that forgets its reservation
  fails a test that names the file to extend.
- Every `NewTreeService` and `NewSlugService` call states which names it reserves; tests pass
  `nil` or a fixture list.
- The SPA contract file lives outside the UI package; UI developers find it through the test
  and its failure messages.
- Revisit if routes become registered at runtime (plugins), which would need the router to feed
  the namespace before the tree loads.
