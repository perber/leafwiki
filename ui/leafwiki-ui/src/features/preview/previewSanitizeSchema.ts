import { defaultSchema } from 'rehype-sanitize'

// Sanitizer schema for rendered markdown: the default GitHub schema plus the
// wikilink protocols, media tags and the attributes LeafWiki's own plugins add.
// Only MarkdownPreview passes it to rehype-sanitize. Never mutate it: its nested
// arrays are shared with rehype-sanitize's defaultSchema.
export const previewSanitizeSchema = {
  ...defaultSchema,
  clobberPrefix: '',
  protocols: {
    ...defaultSchema.protocols,
    href: [
      ...(defaultSchema.protocols?.href ?? []),
      'wikilink-notfound',
      'wikilink-ambiguous',
    ],
    src: [...(defaultSchema.protocols?.src ?? []), 'http', 'https'],
  },
  tagNames: [...(defaultSchema.tagNames || []), 'audio', 'video', 'mark'],
  attributes: {
    ...defaultSchema.attributes,
    // class is free on every element so pages can be styled with custom.css
    // (#1908). The page shares the app's stylesheet, so author HTML can reuse
    // utility classes such as `fixed inset-0 z-50` to cover the app; editors
    // are trusted with that (GHSA-wqx4-cxxw-57x2).
    //
    // No `name` on img: the browser exposes an img as a property of
    // `document` under its name, and under its id once it has a name, so
    // `<img name="cookie">` or `<img id="cookie" name="x">` would replace
    // document.cookie. img is the only allowed tag with that behaviour (form,
    // iframe, embed and object are not allowed), so `name` leaves '*' and
    // comes back on a, details and input. Ids stay unprefixed (clobberPrefix
    // '') so heading and footnote anchors keep their `#intro` form (#869).
    '*': [
      ...(defaultSchema.attributes?.['*'] || []).filter(
        (attribute) => attribute !== 'name',
      ),
      'class',
      'className',
      'data-leafwiki-generated-id',
      'data-line',
      'data-line-numbers',
      'style',
    ],
    a: [...(defaultSchema.attributes?.a || []), 'name'],
    input: [...(defaultSchema.attributes?.input || []), 'name'],
    code: [
      ...(defaultSchema.attributes?.code || []),
      'className',
      'class',
      'data-line',
      'data-line-numbers',
    ],
    details: [...(defaultSchema.attributes?.details || []), 'name'],
    audio: [...(defaultSchema.attributes?.audio || []), 'controls', 'src'],
    video: [
      ...(defaultSchema.attributes?.video || []),
      'controls',
      'src',
      'preload',
    ],
  },
}
