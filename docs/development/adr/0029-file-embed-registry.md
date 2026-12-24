# ADR-0029: Files embedded with image syntax come from one registry of formats

## Status

Proposed (2026-12-24)

## Context

`![alt](file.pdf)` shows a PDF in the page instead of an image. Three places knew about that
format: `features/preview/MarkdownPreview.tsx` chose the renderer, `useEditorFileUpload.ts` chose
the markup for a pasted or dropped file, and `features/assets/AssetItem.tsx` chose the markup and
the button titles in the asset manager. They shared only the extension list; the MIME type and
the labels were hard-coded where they were used.

Issue [#1949](https://github.com/perber/leafwiki/issues/1949) asks for a second format. Another
branch in each of these places is what [rule 1](../rules.md) rules out.

## Decision

1. **One typed list.** `ui/leafwiki-ui/src/lib/registries/fileEmbedRegistry.ts` holds
   `fileEmbeds: FileEmbed[]`, a static list like `settingsSectionRegistry.ts`. An entry has an
   `id`, `extensions`, `mimeTypes`, the two insert labels of the asset manager
   (`insertLabelKey`, `insertLinkLabelKey`, `assets` namespace) and the `Component`. PDF is the
   first entry. A new format is a component, its strings and an entry.
2. **Two lookups.** `findFileEmbedBySrc(src)` serves the preview and ignores `?query` and
   `#fragment`. `findFileEmbedForFile(name, mimeType)` serves uploads and the asset manager: the
   extension first, then the MIME type; `#` and `?` are part of a file name. Extensions match
   case-insensitively.
3. **Rules for an entry**, checked by `fileEmbedRegistry.test.ts`: extensions are lowercase,
   without a dot, unique across entries and not an image, audio or video extension; MIME types
   are unique and not generic, because a generic type would claim files of other formats. The
   test knows the common generic types (`application/xml`, `application/octet-stream`, …), not
   every one.
4. **The component resolves its source.** `Component` receives `src` as written in the page and
   must pass it through `resolveAssetUrl` before using it. Page history relies on this to show
   the asset of the selected revision.
5. **Never embed another origin.** A component that loads the file into the page uses
   `useEmbedAsCard(resolvedSrc)` and shows `EmbedFileCard` when it returns true: on mobile and
   for every source that isn't same-origin.
6. **Import the registry directly**, not through `lib/registries/index.tsx`, which also pulls in
   the page tree and the dialogs.

Images, audio and video stay outside the registry: images are what the syntax means without an
entry, and audio and video are written as HTML tags.

## Alternatives considered

- **Another branch per format**: three shared files change for every format, and one of them is
  easily forgotten.
- **Formats register themselves at runtime** (like the dialogs): the result depends on which
  modules were loaded first, and a missing import only shows up as a broken image. A static list
  is complete once it is imported.
- **A registry in `features/preview`**: the editor and the asset manager would import from
  another feature.
- **Fenced code blocks, as for Mermaid**: that suits diagrams written in the page, not uploaded
  files.
- **Pass the resolved URL to the component**: simpler for the component, but the card shows the
  file name and versioning needs the source before cache busting, so each component would still
  need more than one URL.

## Consequences

- The preview, the editor upload and the asset manager no longer change for a new format.
- The registry imports the components, so a heavy viewer must load its library lazily inside its
  own component; otherwise it ends up in the bundle of the preview and the editor.
- `lib/registries` imports from `features/preview`, as the other registries import from features.
- The card uses `markdown-file-card` class names. The PDF card keeps its `markdown-pdf-card` names
  next to them, because custom stylesheets may target them; new formats don't need a second set.
- The backend decides per format how `/assets` serves a file: only `.pdf` is exempt from the
  `sandbox` policy. A component that fetches the file and renders it itself needs no change
  there; another format shown in an iframe probably does.
- Revisit when a format needs more than its last extension or MIME type to be recognised, for
  example the content of a generic `.xml` file or a compound extension like `.drawio.svg`.
