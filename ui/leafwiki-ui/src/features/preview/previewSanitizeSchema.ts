import { defaultSchema, type Options as Schema } from 'rehype-sanitize'

// Sanitizer schema for rendered markdown: the default GitHub schema plus the
// wikilink protocols, media tags and the attributes LeafWiki's own plugins add.
// Only MarkdownPreview passes it to rehype-sanitize. It is a deep copy, frozen
// all the way down, so no import can widen what the sanitizer lets through;
// rehype-sanitize's own defaultSchema stays untouched.
export const previewSanitizeSchema: Schema = frozenCopy({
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
  // iframe: only src, title, width and height pass; MarkdownIframe decides
  // whether the src may be framed and sets every other attribute itself
  // (ADR-0028).
  tagNames: [
    ...(defaultSchema.tagNames || []),
    'audio',
    'video',
    'mark',
    'iframe',
  ],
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
    // embed and object are not allowed; an iframe's name would name a
    // window, and MarkdownIframe never sets one), so `name` leaves '*' and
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
    iframe: ['src', 'title', 'width', 'height'],
    video: [
      ...(defaultSchema.attributes?.video || []),
      'controls',
      'src',
      'preload',
    ],
  },
})

// frozenCopy returns a deep copy of value with every array and plain object
// frozen. RegExps (attribute value patterns) are shared, not frozen: freezing
// one makes its lastIndex read-only.
function frozenCopy<T>(value: T): T {
  if (value === null || typeof value !== 'object' || value instanceof RegExp) {
    return value
  }
  const copy = Array.isArray(value)
    ? value.map((item: unknown) => frozenCopy(item))
    : Object.fromEntries(
        Object.entries(value).map(([key, item]) => [key, frozenCopy(item)]),
      )
  return Object.freeze(copy) as T
}
