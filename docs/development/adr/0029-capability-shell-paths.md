# ADR-0029: SPA routes that carry a secret are registered as capability shell paths

## Status

Proposed (2026-12-24)

## Context

Share links (#1252) get a public viewer in the SPA at `/s/<token>/<pageId>`. The token is the
whole authorization, like the API it reads (`/api/shared/<token>/…`,
[ADR-0019](./0019-capability-routes-without-identity.md)). The browser loads `/s/<token>` as a
document, so the request reaches the server's NoRoute fallback, which serves the SPA shell
([ADR-0017](./0017-spa-shell-contributors.md)). Before this decision that answer:

- logged the full URL, token included, in the access log;
- carried the engine's `Referrer-Policy: strict-origin-when-cross-origin`
  ([ADR-0024](./0024-security-response-headers.md)), no `X-Robots-Tag`, and
  `Cache-Control: no-cache` whenever a contributor asked for it;
- ran every registered shell responder and contributor (today the `seo` slice's, gated on public
  access) and placed the admin's `InjectCodeInHeader` (analytics, chat widgets) next to the
  token-bearing URL, where `document.location` gives it away.

ADR-0019 hardens only capability *groups*, which are registered below `/api`. The shell has no
notion of a secret in the URL, and checking for a literal `/s` in `internal/http` would put share
link knowledge into shared code, against the Open/Closed rule in the
[conventions](../conventions.md#extensibility-strict).

The maintainer confirmed the behaviour on the issue
([assumption 3](https://github.com/perber/leafwiki/issues/1252#issuecomment-7907669440)): skip
contributors and `InjectCodeInHeader`, keep the custom stylesheet, register `/s` even when share
links are pinned off.

## Decision

1. **`RouterContext.CapabilityShellPath(path)`** (`internal/http/registrar.go`) adds
   `BasePath + path` to the same capability prefixes that `CapabilityGroup` fills. It registers
   no route. Everything ADR-0019 does for an unmatched path below a prefix applies unchanged:
   the NoRoute hardening (`Referrer-Policy: no-referrer`, `X-Robots-Tag: noindex, nofollow`,
   `Cache-Control: no-store`), the access log and panic log showing only the prefix
   (`/s/…`), the redirect guard. The match is the same: path as sent and cleaned, any case,
   whole segments (`/s-guide` is not below `/s`).
2. **The shell decides from the registered prefixes** (`shellHandler.shellFor` in
   `internal/http/shell.go`). Below a capability prefix it runs no `ShellResponder` and no
   registered `ShellContributor`, and leaves out `InjectCodeInHeader`. The built-in custom
   stylesheet stays, so the viewer looks like the wiki. With no contributor left that can ask
   for `no-cache`, the `no-store` set by the NoRoute hardening is never downgraded. The
   document's title is the site name. The Content-Security-Policy is the one without header code
   ([ADR-0024](./0024-security-response-headers.md)), so it keeps `script-src 'self'` even when
   `InjectCodeInHeader` contains script that other pages need.
3. **The `shares` slice registers `/s`** through its own registrar, `shares.ViewerRoutes`, which
   the composition root lists unconditionally, also when `--enable-share-links=false` pins share
   links off and the slice's API routes are not registered. A link created before the pin must
   not land in the access log when someone opens it later.
4. A future feature with a secret in an SPA URL registers its path the same way; the shell
   learns nothing about it.

## Alternatives considered

- **A literal `/s` check in `shell.go` or the router:** a feature branch in shared code.
  Rejected, see the context.
- **A real route `GET /s/*rest` in a capability group:** capability groups live below `/api`,
  and a route would have to render the shell itself, duplicating the fallback. It would also
  show up in `engine.Routes()` and in the reserved-segment test as a server segment, while `s`
  is an SPA route. Rejected.
- **A `ShellResponder` from the `shares` slice that renders a hardened shell:** a responder
  cannot change what the access log records, would have to re-render the shell, which the
  ADR-0017 contract keeps out of responders, and would still run after the responders
  registered before it. Rejected.
- **Keep contributors and `InjectCodeInHeader` on capability paths:** admin header code (often
  third-party analytics) would see the token in `document.location` and could send it away.
  Contributors are anonymous-safe, but none of them has anything useful to add for a share link
  and every one would have to be reviewed for what it does with the URL. Rejected.
- **Register `/s` only while share links are on:** an old link opened after an operator pinned
  them off would be logged with its token. Rejected.

## Consequences

- `/s/<token>` is hardened like `/api/shared/<token>/…` before the viewer exists (the SPA route
  follows with #1252), and stays hardened when share links are pinned off.
- A top-level page with the slug `s` (and its subpages) keeps working but is served as a
  capability path until `s` is reserved for the viewer ([ADR-0027](./0027-reserved-top-level-segments.md)):
  no SEO meta or crawler body, no `InjectCodeInHeader`, `no-store`, and the access log shows
  `/s/…`.
- The viewer runs without the admin's header code. An admin who relies on it for the look of
  the wiki uses the custom stylesheet instead, which stays.
- The prefix includes the base path. With `--base-path=/wiki`, a request to `/s/<token>`
  without the base path is not below it and is logged in full; only a misconfigured proxy or
  a hand-edited link sends one, and the shell does not answer it.
- A front proxy that authenticates has to let the viewer's paths through, like the capability
  API; `docs/install/nginx.md` lists them.
- Revisit when a capability SPA path needs contributors of its own (for example a title that
  names the shared page): that would need a contributor list registered per capability path,
  not a change to this rule.
