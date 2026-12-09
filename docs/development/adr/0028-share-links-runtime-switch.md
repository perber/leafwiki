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

To decide which links to revoke, admins also need to see whether a link is used: how often and
when it was last opened. That must not cost a database write per shared page read (a Raspberry
Pi on an SD card, one SQLite writer) and must not keep personal data about the people opening
a link.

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

### Statistics

6. **What counts.** A view is one successful page read through a link: the shared page
   (`/api/shared/{token}/page`) or a page by ID inside the link (`/pages/{id}`),
   recorded by `shares.GetSharedPageUseCase` after the read through
   `ShareLinkService.RecordView`, never through the recorder directly. Tree and asset reads,
   pages outside the link, unknown tokens and anything answered while switched off count
   nothing. Only the admin list (`GET /api/share-links`) shows the statistics: `views`, the
   total, and `lastAccessedAt`, `null` for a link never opened.
7. **Stored per link and UTC day, nothing about the visitor.** `share_links.db` holds
   `share_link_daily_views(link_id, day, views)`, `day` a UTC `YYYY-MM-DD`, and
   `share_link_stats(link_id, last_accessed_at)` in whole seconds. No IP address, user agent,
   token, referrer or page ID is recorded. The tables are created with
   `CREATE TABLE IF NOT EXISTS`, so snapshots taken before them restore unchanged; restore
   still probes only `share_links`, and a store test pins the column lists of both tables.
8. **Counted in memory, written in batches.** `sharing.ViewRecorder` increments a map under its
   own mutex, so a shared page read never performs a database write; its own goroutine stores
   the counts every minute (`shareLinkViewFlushInterval` in the composition root) in one
   transaction of upserts. Each upsert writes only while the link exists, and revoking deletes
   the link's statistics in the same transaction, so a revoked link leaves nothing behind. A
   failed flush warns with the number of views and keeps them for the next one. A flush holds
   the store's mutex for its transaction, so shared reads resolving a token meanwhile wait
   behind it: milliseconds once per interval, up to the 5 s `busy_timeout` if another writer
   has SQLite locked. Accepted; revisit with a separate lock if it ever matters.
9. **One owner, one lifecycle.** The composition root builds the recorder over the store and
   hands it to `ShareLinkService`, which owns it; nothing else holds it. `Close` stops the
   ticker, waits for the goroutine and stores what is pending, then closes the store.
   `PauseForSwap` first waits for a flush in progress and drops the pending counts, then
   pauses the store; while paused no flush is attempted, so a restore causes no warning every
   minute. Only the counts pending at that moment are dropped, also when the restore is aborted
   because another store fails to pause. Views recorded while paused are kept and stored after
   `Replace` reopens the store and resumes flushing; those of links missing from the restored
   database are dropped by the existence guard of the upserts. `Revoke` also drops the link's
   pending counts. Pinned off, neither store nor recorder exists.
10. **No pruning in v1.** Daily rows stay as long as their link; at one row per link and day
    with views, that is small.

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
- **Write each view to SQLite as it happens**: one write transaction per page read, on a
  Raspberry Pi's SD card and with a single SQLite writer, slows every shared read and competes
  with link management. Batching costs at most a minute of counts on a crash.
- **Count every shared request, or log visitors**: tree and asset requests follow every page
  view and would inflate the number; per-visitor data (IP, user agent) is personal data that
  the admin list does not need.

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
- View counts can be lost: up to one flush interval on a crash or power loss, and the counts
  not stored yet when a restore starts (they belonged to the replaced database). A clean
  shutdown tries to store them; a failed final flush is logged and its counts are lost. The
  admin list lags by up to a minute.
- Views around midnight fall on the UTC day, not the instance's local day.
- Revisit when share links leave experimental status (the flag then becomes a documented pin or
  goes away) or when another feature needs a per-request gate on capability routes.
