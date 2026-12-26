import type { WikilinkTarget } from '@/lib/preprocessWikilinks'
import type { AnchorHTMLAttributes, ComponentType, ReactNode } from 'react'

// MarkdownPreview renders the same Markdown for different audiences: the wiki
// (tree store, create-page and disambiguation dialogs) and views that may only
// link to some pages. Everything that depends on where links and assets lead
// goes through this seam; the preview itself only classifies (ADR-0030).
// features/preview/wikiLinkResolver.ts is the default.
//
// Every href and src a resolver sees has already passed the preview's
// urlTransform and sanitizer, so it needs no scheme filter of its own. It
// still builds the URLs it renders from its own data and never echoes an
// href: schemes like `xmpp:` or `irc:` are classified as `page` too.

// A link the preview identified as pointing at a wiki page.
export type PreviewPageLink =
  | {
      kind: 'page'
      // The Markdown href as written, including query and hash. A resolver
      // without wiki paths matches on this (strip `?`/`#`, decode).
      href: string
      // Absolute route path (`/docs/page`), relative hrefs resolved against
      // the preview's `path`, or against window.location without one; no
      // query or hash. Only meaningful for wiki route paths.
      routePath: string
      // Tree lookup key (`docs/page`), derived from routePath.
      lookupPath: string
    }
  // `[[Title]]` matched several pages or none (see lib/preprocessWikilinks.ts).
  | { kind: 'ambiguous'; title: string }
  | { kind: 'notFound'; title: string }

export type PreviewPageLinkProps = Omit<
  AnchorHTMLAttributes<HTMLAnchorElement>,
  'href'
> & {
  link: PreviewPageLink
  // Wiki path of the page the Markdown belongs to, when the preview has one.
  path?: string
  children?: ReactNode
}

export type PreviewImage = { src: string; alt?: string }

export type PreviewLinkResolver = {
  // Called as a hook on every render of MarkdownPreview: returns the targets
  // a `[[Title]]` can point to; one match becomes a link to `/<path>`, which
  // need not be a wiki path (the resolver's PageLink recognises it later).
  // Titles arrive trimmed in their written case and are cached per
  // lower-cased title, so compare case-insensitively. A title with a `/`
  // and no match falls back to a path hint (`[[a/b]]` → `/a/b`).
  // Its identity should change only when the answers do, it keys the
  // Markdown pipeline's memo. A preview must keep resolvers with the same
  // hook calls for its lifetime (a module constant, or one factory).
  useWikilinkTitleLookup: () => (title: string) => WikilinkTarget[]
  // Renders a link to a wiki page: resolved, broken or a wikilink that
  // matched several pages or none. Web, mailto, fragment and asset links
  // stay with the preview.
  PageLink: ComponentType<PreviewPageLinkProps>
  // Maps a media src from the Markdown (images, PDFs, audio, video,
  // attachment links) to the URL the browser loads. It receives every src,
  // external and relative ones too: normalise first (normalizeAssetSrc) and
  // rewrite only asset paths. Undefined keeps the src; a `resolveAssetUrl`
  // prop on MarkdownPreview takes precedence.
  resolveAssetUrl?: (src: string) => string
  // A plain left click on a content image that is not inside a link. `src`
  // is the URL the image was loaded from.
  openImage: (image: PreviewImage) => void
}
