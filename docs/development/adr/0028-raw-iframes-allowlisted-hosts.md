# ADR-0028: Raw iframes show only allowlisted hosts, with attributes the renderer owns

## Status

Proposed (2026-11-29)

## Context

Authors want to embed videos, maps and slides from other sites
([#121](https://github.com/perber/leafwiki/issues/121),
[#1723](https://github.com/perber/leafwiki/issues/1723)). The sites hand out a raw
`<iframe>` snippet for that, so that is what people paste. Until now the preview sanitizer
dropped every `<iframe>` without a trace; #121 was closed as wontfix and #1723 proposed a
provider list behind image syntax instead.

Constraints found in the code:

- Page content is untrusted: any editor writes it, and public wikis show it to anonymous
  readers. A framed page must never act with the reader's session on the wiki, and an author
  must not choose what the frame may do (`sandbox`, `allow`, `srcdoc`, `name`, handlers).
- The preview pipeline is `rehype-raw` → `rehype-sanitize` (`previewSanitizeSchema.ts`) →
  React components registered in `MarkdownPreview`'s `components` map (images, the PDF embed).
- Crawler HTML (`internal/render`, [ADR-0020](./0020-server-rendered-page-html-for-crawlers.md))
  and excerpts are built on the server and drop raw HTML they don't know.
- Instance configuration reaches the frontend through `GET /api/config`. Until now the handler
  merged the page display settings through a dedicated `RouterOptions.PageDisplay` field; a
  second feature would have needed a second field and a second merge loop.
- Default installs must not make third-party requests nobody asked for.

## Decision

**Allowlist.** `internal/iframeembed` holds the hosts whose pages may be framed:
`--iframe-allowed-hosts` / `LEAFWIKI_IFRAME_ALLOWED_HOSTS`, comma-separated, **empty by
default**. `ParseHosts` accepts plain DNS host names only (lowercased, trailing dot dropped, at
most 50; no scheme, port, path, wildcard, IP or non-ASCII; `iframe_embed_invalid_host` stops
startup). Matching is exact: `youtube.com` does not allow `www.youtube.com`. Today the list is
read once at startup (`iframeembed.Fixed`); a runtime-managed implementation (`Managed`, an
admin page) needs a per-request shell policy first, because the shell's
`Content-Security-Policy` is built from the same list once at startup.

**`/api/config` seam.** `internal/http/config_fields.go` defines

```go
type ConfigFieldsProvider interface { ConfigFields() map[string]any }
```

and `RouterOptions.ConfigFields []ConfigFieldsProvider`, filled in `cmd/leafwiki`. The
`/api/config` handler merges every provider's fields flat after the built-in ones, per request.
`pagedisplay.Provider` was its first user; `iframeembed.Provider` adds `iframeAllowedHosts`
(always an array). `TestConfigFields_NamesAreUniqueAcrossBuiltInsAndProviders`
(`internal/wiki/auth`) lists every registered provider and fails on a name used twice. A new
feature adds a provider and a row there, not a field on `RouterOptions`.

**Sanitizer.** `previewSanitizeSchema` allows the `iframe` tag with `src`, `title`, `width` and
`height` (plus the global attributes it allows on every element; `name` is not among them).
The schema is a deep-frozen copy, so no import can widen it at runtime.

**Policy.** `features/preview/iframePolicy.ts` (pure) decides per iframe:
`resolveIframe(rawSrc, allowedHosts, pageOrigin)` returns `{kind: 'embed', src}` or
`{kind: 'blocked', reason, host?, href?}`. The src must parse as an absolute URL without a base
(relative paths, `/api/…`, `assets/…`, `//host` and `\\host` fail), use `https:`, have no
username or password and no explicit non-default port. The host, lowercased and without a
trailing dot, must be on the list exactly, and must not be the wiki's own host on any port: a
framed wiki page would run with the reader's session. The embed uses the parser's
re-serialized URL, never the author's string. `iframeDimension` accepts `width`/`height` only
as 1–4 digits with optional `px` or `%`.

**Renderer-owned attributes.** `MarkdownIframe` (registered as `iframe` in `MarkdownPreview`)
builds the element from scratch and never spreads the author's props; only `data-line` is
passed through for the editor scroll sync. Every frame gets:

| Attribute | Value | Why |
|---|---|---|
| `sandbox` | `allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox allow-presentation` | players need script, their own origin's storage and "watch on …" popups; no `allow-forms`, `allow-top-navigation`, `allow-modals`, `allow-downloads` |
| `allow` | `fullscreen; picture-in-picture; encrypted-media` | video playback; no camera, microphone, geolocation, clipboard, autoplay |
| `allowfullscreen` | set | older engines |
| `referrerpolicy` | `strict-origin` | the framed site learns the wiki's origin, not the page path |
| `loading` | `lazy` | no third-party request until scrolled near |
| `title` | the author's, else `iframeEmbed.defaultTitle` | accessible name |

`allow-same-origin` together with `allow-scripts` lets a frame remove its own sandbox only when
it is same-origin with the embedding page; the wiki's own host is blocked, so it never is. A
blocked iframe renders a card (the PDF card's look) with the author's title and the reason;
it links to the URL in a new tab (`noopener noreferrer`) only for http(s) URLs without
credentials, otherwise it is text only. In print the frame is hidden and the link below it
stays.

**Shell policy.** The browser enforces the list a second time: `iframeembed.Provider` is a
`FrameSourceProvider` (`internal/http/shell_csp.go`, `RouterOptions.FrameSources`), and the
shell's Content-Security-Policy gets `frame-src 'self' https://<host> …`; with an empty list it
is `frame-src 'self'`. A frame the policy check missed is then refused by the browser. Other
features add frame sources through the same interface, never by editing `shellCSP`. The shell itself is
`frame-ancestors 'none'`, so a frame whose src leads back into the wiki (directly or through a
redirect on an allowed host) never runs the app with the reader's session. While
`InjectCodeInHeader` is set, `frame-src` is left out ([ADR-0024](./0024-security-response-headers.md),
later changes).

**Server renders.** Crawler HTML keeps dropping iframes (bluemonday policy unchanged) and
excerpts strip them as HTML; both are pinned by tests. No credentialless iframes (Chromium only,
and players rely on their cookies).

## Alternatives considered

- **Provider embeds behind image syntax (#1723)**: needs a provider table with URL rewriting
  per site and teaches authors a LeafWiki-only syntax for what the sites already hand out as
  `<iframe>`.
- **Keep dropping iframes (#121 wontfix)**: the most requested embed stays impossible, and a
  pasted snippet vanishes without a hint.
- **Wildcards or path prefixes in the allowlist**: wildcards let any subdomain of a big
  platform in (user content lives on many of them); path prefixes cannot be expressed in CSP
  `frame-src` reliably and are easy to get wrong with encoding. Exact hosts are what the admin
  sees in the snippet.
- **Pre-allowing `www.youtube-nocookie.com`**: every install would make third-party requests by
  default.
- **Letting authors set `sandbox`/`allow` within a ceiling**: two policies to reason about for
  little gain; the renderer's set covers the players people embed.
- **`http:` sources**: mixed content, blocked by browsers on https wikis anyway.
- **A dedicated `RouterOptions.IframeEmbeds` field**: the same shape as `PageDisplay`, which
  the `ConfigFieldsProvider` seam replaces.

## Consequences

- Pages that already contain `<iframe>` snippets show a card instead of nothing after the
  update (release notes); with hosts on the list they show the frame.
- Each allowed host is a site the readers' browsers talk to when a page with it is opened;
  the referrer leaks the wiki's origin.
- The editor preview loads the frame while the author types the URL (partial URLs on an allowed
  host are requested).
- `iframeembed` has no runtime setting yet. Adding one (an admin page) means a `Managed`
  provider and a per-request shell policy in the same change.
- Revisit when the allowlist needs wildcards, when a second consumer of the shell policy
  sources appears, or when credentialless iframes are available in all supported browsers.
