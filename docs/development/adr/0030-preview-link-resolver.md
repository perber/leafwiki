# ADR-0030: The Markdown preview resolves links and assets through a `PreviewLinkResolver`

## Status

Proposed (2026-12-24)

## Context

`features/preview/MarkdownPreview.tsx` renders page content for the page viewer, the editor's
live preview and the revision preview. Where its links and assets lead was decided inside the
preview's renderers, against the whole wiki:

- `MarkdownPreview.tsx` built the `[[Title]]` index from the tree store (`useTreeStore`, then
  `buildWikiTitleIndex`) and passed it to `preprocessWikilinks`.
- `MarkdownLink.tsx` resolved internal links against the tree store, opened the create-page
  and wikilink-disambiguation dialogs, asked the server for a slug (`suggestSlug`) and read
  the app mode and read-only state.
- `MarkdownImage.tsx` opened the image preview dialog on click.
- Asset URLs could already be rewritten through a `resolveAssetUrl` prop
  (`features/history/RevisionDetailPanels.tsx` loads assets of a revision).

Issue [#1252](https://github.com/perber/leafwiki/issues/1252) adds a public viewer for share
links (`/s/<token>/<pageId>`). It renders the same Markdown, but may only link to the pages
the link shares (by page ID, under `/s/<token>/`), must show every other page link as plain
text without saying whether the page exists, loads assets through `/api/shared/…` and has no
dialogs. With the dependencies above, that viewer would need `if shared` branches in the
preview, which [rule 1](../rules.md) rules out.

## Decision

- `features/preview/previewLinkResolver.ts` defines the seam, `PreviewLinkResolver`:
  - `useWikilinkTitleLookup()`: a hook, called on every render of the preview, returning the
    targets a `[[Title]]` can point to, as `WikilinkTarget = Pick<PageNode, 'path'>`
    (`lib/preprocessWikilinks.ts`). One match becomes a link to `/<path>`; the path need not
    be a wiki path, the resolver's `PageLink` recognises it later. Its identity keys the
    Markdown pipeline's memo, so it changes only when the answers do. A preview keeps
    resolvers with the same hook calls for its lifetime (a module constant, or instances of
    one factory).
  - `PageLink`: a component that renders a link to a wiki page. The preview classifies the
    href first and passes a `PreviewPageLink`: `page` (the href as written, the absolute
    route path with relative hrefs resolved against the page, the tree lookup path),
    `ambiguous` or `notFound` (a wikilink that matched several pages or none, with its
    title). Web, `mailto:`, fragment and asset links stay in the preview: their rendering
    (`target`, `rel="noopener noreferrer"`) is the same for every audience.
  - `resolveAssetUrl?`: maps an asset src from the Markdown (images, PDFs, audio, video,
    attachment links) to the URL the browser loads. A `resolveAssetUrl` prop on
    `MarkdownPreview` takes precedence, so the revision preview keeps working unchanged.
  - `openImage({ src, alt })`: a plain left click on a content image outside a link.
    Modifier clicks and images inside links keep their behaviour in `MarkdownImage`.
- `MarkdownPreview` takes an optional `linkResolver` prop and hands it to `MarkdownLink` and
  `MarkdownImage`. It imports neither the tree store nor dialogs any more.
- `features/preview/wikiLinkResolver.ts` is the default and holds today's behaviour: the title
  index from the tree store, `WikiPageLink.tsx` (resolved, broken, create-page and
  disambiguation links), assets unchanged, images in the image preview dialog.
- A resolver is passed as a prop, not through React context: the preview is the only
  consumer, and a prop makes it visible at the call site which resolver a view uses.

A new audience is a new resolver passed by its view; the preview does not change.

## Alternatives considered

- **A `shared` flag on `MarkdownPreview`**: one branch in the preview, then one per renderer,
  and one more for each further audience (embeds, exports). That is the shape rule 1 forbids.
- **The resolver renders every link**: the shared viewer would have to copy the web-link and
  asset-link handling, including the same-origin and `rel` rules that keep a token out of
  `Referer` headers. Classifying in the preview keeps that in one place.
- **Plain functions instead of a hook and a component**: the wiki resolver has to re-render
  links when the tree changes (a link whose target appears or disappears), which needs a
  store subscription inside React; a hook and a component give a resolver that without the
  preview knowing about stores.
- **React context**: would let renderers deep in the tree read the resolver without
  threading it through. There are two renderers one level below the preview, so the prop is
  simpler and explicit.
- **The title lookup returns whole `PageNode`s**: `preprocessWikilinks` reads only the path,
  and a view without the wiki tree (the shared viewer gets `pageId` and the written target
  per link) would have to fabricate nodes. Narrowed to `{ path }`.
- **The title lookup returns the finished href**: the most general shape, but it moves the
  one-match rule out of `preprocessWikilinks` and rewrites its signature and tests for no
  case a path cannot express (`s/<token>/<pageId>` is a path too). Kept as the next step if a
  resolver ever needs a non-path target.

## Consequences

- The shared viewer (#1252) supplies a resolver that maps allowed pages to
  `/s/<token>/<pageId>`, renders all other page links and wikilinks as plain text, rewrites
  assets to `/api/shared/…` and opens images in a new tab, without touching the preview.
- `MarkdownLink`, `MarkdownImage` and the preview default to the wiki resolver, so existing
  call sites and tests keep working without a resolver.
- Classification (which hrefs count as page links, how relative hrefs resolve) stays in the
  preview and is shared by every resolver. A resolver that needs another classification has
  to change the seam.
- What a resolver can rely on:
  - Without a `path` prop, `routePath` and `lookupPath` of a `page` link are resolved
    against `window.location` and only mean something for wiki routes. A resolver without
    wiki paths matches on `link.href` (strip `?` and `#`, decode).
  - Every `href` and `src` has already passed the preview's `urlTransform` and sanitizer,
    so a resolver needs no scheme filter of its own. It still builds the URLs it renders
    from its own data and never echoes `link.href`: other allowed schemes such as `xmpp:`
    and `irc:` are classified as `page` too.
  - `resolveAssetUrl` receives every media src, external and relative ones too. A resolver
    normalises first (`normalizeAssetSrc`) and rewrites only asset paths. The
    `resolveAssetUrl` prop on `MarkdownPreview` wins over the resolver's.
  - The title lookup gets the trimmed title in its written case; `preprocessWikilinks`
    caches answers per lower-cased title, so the lookup compares case-insensitively.
    A title containing `/` with no match falls back to a path hint (`[[a/b]]` → `/a/b`),
    which reaches `PageLink` as a `page` link.
- The hook contract (same hook calls for a preview's lifetime) is not checked by the type
  system; swapping between resolvers with different hooks in one mounted preview breaks
  React's rules of hooks.
- Revisit if renderers further down the tree (e.g. embeds or transclusions) need the resolver
  too; then context becomes worth it.
