# ADR-0028: Share links are switched at runtime by an admin unless a flag pins them

## Status

Proposed (2026-12-05)

## Context

Share links (#1252) let anyone holding a token read a page, or a page and its subtree, without
an account ([ADR-0015](./0015-scoped-read-boundary.md),
[ADR-0019](./0019-capability-routes-without-identity.md)). Until now the experimental flag
`--enable-share-links` / `LEAFWIKI_ENABLE_SHARE_LINKS` decided at boot whether
`share_links.db` was opened and whether the share link routes existed at all.

Admins need to stop every link at once without a restart (a link leaked, a policy changed) and
to allow links again later with the same tokens. Public access already has that split
(`--public-access` pins, otherwise a runtime setting in `public-access.json`), built on
`settings.Toggle` in `internal/core/settings`.

A switched-off instance must not become an oracle: a link holder must not learn from the
answer whether a token is valid, revoked or merely switched off (AC-L5).

## Decision

1. **Flag pins, unset means admin.** `cmd/leafwiki` `buildShareLinksToggle`: when
   `--enable-share-links` / `LEAFWIKI_ENABLE_SHARE_LINKS` is set, either way, the switch is a
   `settings.NewFixedToggle(value)`; `PUT /api/admin/settings/share-links` answers 409
   `share_link_env_managed`. Unset, it is `settings.NewToggle(dataDir, "share-links.json")`,
   changed by admins through that route (`sharelinks.SetShareLinksEnabledUseCase`), off by
   default.
2. **Registered unless pinned off.** The composition root (`initShareLinks`) opens
   `share_links.db` and registers `/api/shared/*` and the management routes whenever the switch
   is not pinned off. Pinned off behaves as before the switch existed: no database, no routes.
   A pinned-off switch is still a real toggle, never nil.
3. **One reader.** Only `sharing.ShareLinkService` reads the switch, before any store access;
   handlers and middleware don't check it. Switched off, `Resolve` answers every token with
   the same `share_link_not_found` as an unknown token, so the four shared reads answer a
   switched-off link byte for byte like an unknown one, headers included. `Create` answers 403
   `share_link_disabled`. Listing a page's links, the admin list and revoking keep working, so
   admins can clean up while links are off; switched back on, the remaining links work again.
4. **Throttle.** A valid token read while switched off is a failed lookup and counts towards
   the per-client failed-token limit of ADR-0019, like an unknown token.
5. **Snapshots carry the switch.** `share-links.json` is a snapshot settings file, in restore's
   `swapNames`, and the toggle is a restore `Reloadable`. Because a restore leaves alone what a
   snapshot lacks, `buildShareLinksToggle` writes the file as off at startup when it is
   missing, so every snapshot of a runtime-switched instance carries the switch. Pinned
   instances write no file; their snapshots lack it, and restoring such a snapshot keeps the
   live switch.

The share link statistics added in the next step (#1252, 6c-2) bring a flusher whose lifecycle
(start, pause and resume around a restore, final flush on close) is recorded here then.

## Alternatives considered

- **Keep the boot-time flag only**: switching links off needs a restart and a config change,
  and an admin can't do it from the UI.
- **Gate in the handlers or a middleware**: every shared read and the create route would need
  the check, and a new route could forget it; a middleware would also have to know which
  routes belong to share links (against [Extensibility](../conventions.md#extensibility-strict)).
  One check in the service covers every path that resolves or creates a link.
- **Unregister the routes while off** (a router rebuilt at runtime or a 404 middleware): gin
  routes can't be removed, and a different 404 (NoRoute) for "off" than for an unknown token
  would be an oracle.
- **Block list and revoke while off as well**: admins could not see or revoke what would come
  back when switched on.
- **Leave share-links.json missing until an admin acts**: restoring a snapshot taken while links
  were never touched (off) would keep them on if they were switched on later.

## Consequences

- What is publicly reachable changes: without the flag, every instance registers
  `/api/shared/*` and opens `share_links.db`, even with share links off. An unknown
  `/api/shared/<x>/…` path answers the share link 404 JSON instead of the generic NoRoute.
  Route presence tells "unpinned or on" apart from "pinned off"; that is fingerprinting only and
  says nothing about any link. Admins who want the old state set `--enable-share-links=false`.
- Two signals tell "on" from "off" to an anonymous caller, one bit about the instance, never
  about a link: during a live restore the store is paused, so a well-formed token answers 503
  `share_link_store_unavailable` when on and the unknown-token 404 when off; and an off answer
  is faster because it skips the store lookup. Both are accepted.
- During a live restore the stores are replaced before the `Reloadables` reload
  (`internal/restore/manager.go`), so for a few milliseconds the old switch value applies to the
  restored links. Accepted: there is no realistic exploit in that window, and changing the
  restore order would affect every store.
- A switch file is written in every runtime-switched data directory at startup.
- Revisit when share links leave experimental status (the flag then becomes a documented pin or
  goes away) or when another feature needs a per-request gate on capability routes.
