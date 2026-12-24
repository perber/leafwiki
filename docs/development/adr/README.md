# Architecture Decision Records

An ADR records one architectural decision: the problem, what was chosen, what was rejected and
what it costs. Before changing something that looks like an odd choice, check here. It may be a
deliberate tradeoff, and changing it means writing a new ADR that supersedes the old one.

## When an ADR is required

Write an ADR when a change does at least one of these:

- **Changes the on-disk format or storage model**: Markdown/frontmatter layout, link format,
  folder structure, what is source of truth vs. derived index.
- **Changes a contract with existing installations**: a migration, a breaking change to CLI
  flags, env vars, HTTP API or config, anything users have to act on when upgrading.
- **Touches the security or auth model**: authentication paths, sessions, roles, trust
  boundaries (e.g. reverse-proxy headers), what is publicly reachable.
- **Adds a dependency with lasting weight**: a new runtime service, a database, a large frontend
  library, a new protocol (SSE, WebSockets, …), or anything that adds operational work for
  self-hosters.
- **Sets a project-wide pattern** that other code is expected to follow: error handling,
  logging, state management, extension points, testing approach.
- **Deliberately chooses the less obvious option** in a way someone will want to "fix" later
  (polling instead of SSE, sentinel instead of null, …).

No ADR is needed for bug fixes, refactors that keep behavior, new features that follow existing
patterns, or dependency bumps. When in doubt, ask on the issue; an ADR that turns out to be
unnecessary costs little.

## Process

1. Copy [template.md](./template.md) to `NNNN-short-title.md` (next free number, kebab-case).
2. Status `Proposed`. Open it in the same PR as the change, or in a PR of its own before the
   implementation if the decision should be agreed first.
3. On merge the status becomes `Accepted (YYYY-MM-DD)`.
4. ADRs are not rewritten after acceptance. To change a decision, write a new ADR and set the old
   one to `Superseded by [ADR-NNNN](./NNNN-….md)`. Small factual corrections (renamed file,
   fixed link) are fine. When the implementation moves on but the decision still holds, add a
   dated entry under a `## Later changes` section at the end instead of editing the original
   text.
5. Add the ADR to the index below.

Status values: `Proposed`, `Accepted`, `Rejected`, `Deprecated`, `Superseded by ADR-NNNN`.

## Index

| ADR | Decision | Status |
|---|---|---|
| [0001](./0001-filesystem-source-of-truth.md) | Markdown files on disk are the source of truth; SQLite indexes are derived and rebuildable | Accepted |
| [0002](./0002-wikilink-sentinel-encoding.md) | Unresolved/ambiguous wikilinks use a sentinel path, not null | Accepted |
| [0003](./0003-revision-coalescing-fixed-window.md) | Revision coalescing uses a fixed per-author time window | Accepted |
| [0004](./0004-resync-progress-via-polling.md) | Resync progress via HTTP polling, not SSE/WebSocket | Accepted |
| [0005](./0005-reverse-proxy-header-auth.md) | Reverse-proxy header auth as an alternate front door, not a second auth system | Accepted |
| [0006](./0006-zustand-feature-local-stores.md) | Frontend state is per-feature Zustand stores that call each other directly | Accepted |
| [0007](./0007-extension-points-long-term-goal.md) | Long-term goal: explicit extension points for backend and frontend | Accepted (direction) |
| [0008](./0008-structured-logging-schema.md) | Structured logging schema: levels, field naming, when to log | Accepted |
| [0009](./0009-session-manager-extraction.md) | SessionManager extracted from AuthService as seam for other identity providers | Accepted |
| [0010](./0010-remote-user-auto-provisioning.md) | Opt-in auto-provisioning for reverse-proxy header auth | Accepted |
| [0011](./0011-smtp-cli-env-optional-feature.md) | SMTP as a CLI/ENV-only optional feature | Accepted |
| [0012](./0012-portable-markdown-link-format.md) | Portable on-disk Markdown link format | Proposed |
| [0013](./0013-per-store-sqlite-corruption-policy.md) | Each SQLite store chooses its corruption policy; real state is never deleted automatically | Accepted |
| [0014](./0014-generated-api-documentation.md) | API documentation is generated (Swagger 2.0, pinned swag) and covered incrementally with exact exceptions | Proposed |
| [0015](./0015-scoped-read-boundary.md) | Scoped reads go through `internal/scopedread`, not through the core services | Proposed |
| [0016](./0016-state-store-registration.md) | State stores register once for snapshots and live restore | Proposed |
| [0017](./0017-spa-shell-contributors.md) | The SPA shell is rendered through registered responders and contributors | Proposed |
| [0018](./0018-search-engine-rendering-for-public-wikis.md) | Public wikis are rendered for search engines through the `seo` slice, gated on public access | Accepted |
| [0019](./0019-capability-routes-without-identity.md) | Capability-URL routes run without identity, in their own route group | Proposed |
| [0020](./0020-server-rendered-page-html-for-crawlers.md) | Page HTML for crawlers is rendered in `internal/render` and sanitized by a stricter server policy | Accepted |
| [0021](./0021-page-side-panel-sections.md) | The page side panel renders sections composed by the page viewer | Proposed |
| [0022](./0022-versioned-derived-search-index.md) | The search index persists across restarts and is rebuilt on a schema version or DDL mismatch or on corruption | Proposed |
| [0023](./0023-throttle-failed-logins-per-user-and-client.md) | Failed logins are throttled per account and client; the client address is resolved through `--trusted-proxy-ips` | Proposed |
| [0024](./0024-security-response-headers.md) | Security response headers come from one engine middleware, the page policy from the shell | Proposed |
| [0025](./0025-substring-search-through-a-trigram-table.md) | Literal search words also match inside longer words, through a trigram table, ranked after token matches | Proposed |
| [0026](./0026-search-ranks-where-before-how.md) | Search ranks where a query matches before how well it matches: title, headings, then text | Proposed |
| [0027](./0027-reserved-top-level-segments.md) | The top-level URL namespace is declared in `internal/http` and injected into the tree | Proposed |
| [0028](./0028-share-links-runtime-switch.md) | Share links are switched at runtime by an admin unless `--enable-share-links` pins them; only `ShareLinkService` reads the switch; views counted in memory and stored per UTC day in batches | Proposed |
| [0029](./0029-capability-shell-paths.md) | SPA routes that carry a secret are registered as capability shell paths: hardened, never logged, without shell contributors or `InjectCodeInHeader` | Proposed |
| [0030](./0030-preview-link-resolver.md) | The Markdown preview resolves links and assets through a `PreviewLinkResolver` | Proposed |
| [0031](./0031-share-dialog-sections.md) | The share dialog renders registered sections | Proposed |
