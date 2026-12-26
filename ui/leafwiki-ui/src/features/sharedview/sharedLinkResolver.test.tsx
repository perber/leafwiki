import '@/lib/i18n'
import type { SharedPage, SharedPageLink } from '@/lib/api/shared'
import MarkdownPreview from '@/features/preview/MarkdownPreview'
import { fireEvent, render } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createSharedLinkResolver } from './sharedLinkResolver'
import { useSharedViewStore } from './sharedViewStore'

const TOKEN = 'tok_1-A'
const origin = window.location.origin

function sharedPage(content: string, links: SharedPageLink[]): SharedPage {
  return {
    id: 'root',
    title: 'Shared',
    kind: 'page',
    content,
    updatedAt: '2026-12-01T10:00:00Z',
    links,
  }
}

function renderShared(
  content: string,
  links: SharedPageLink[] = [],
  token = TOKEN,
) {
  useSharedViewStore.setState({
    status: 'ready',
    page: sharedPage(content, links),
  })
  const resolver = createSharedLinkResolver(token)
  return render(
    <MemoryRouter initialEntries={[`/s/${encodeURIComponent(token)}`]}>
      <article data-testid="content">
        <MarkdownPreview content={content} linkResolver={resolver} />
      </article>
    </MemoryRouter>,
  )
}

describe('createSharedLinkResolver', () => {
  beforeEach(() => {
    useSharedViewStore.getState().clear()
    window.matchMedia = vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }))
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it.each([
    {
      name: 'a relative href the server resolved',
      content: '[Child](child)',
      links: [{ kind: 'href', target: 'child', pageId: 'p-2' }],
    },
    {
      name: 'an href with query and fragment, matched without them',
      content: '[Child](child?x=1#part)',
      links: [{ kind: 'href', target: 'child', pageId: 'p-2' }],
    },
    {
      name: 'a percent-encoded href, matched decoded',
      content: '[Child](<my%20child>)',
      links: [{ kind: 'href', target: 'my child', pageId: 'p-2' }],
    },
    {
      name: 'a wikilink, matched case-insensitively',
      content: '[[child page]]',
      links: [{ kind: 'wikilink', target: 'Child Page', pageId: 'p-2' }],
    },
    {
      name: 'a wikilink path hint the server resolved',
      content: '[[docs/child]]',
      links: [{ kind: 'wikilink', target: 'docs/child', pageId: 'p-2' }],
    },
    // The server keys an href on its destination as written (minus query
    // and fragment, path-unescaped); the renderer re-encodes the href, so
    // these only match if decoding undoes exactly that.
    {
      name: 'an href with a trailing slash',
      content: '[Child](child/)',
      links: [{ kind: 'href', target: 'child/', pageId: 'p-2' }],
    },
    {
      name: 'a dot-relative href',
      content: '[Child](./child)',
      links: [{ kind: 'href', target: './child', pageId: 'p-2' }],
    },
    {
      name: 'a Unicode href the renderer percent-encodes',
      content: '[Child](über)',
      links: [{ kind: 'href', target: 'über', pageId: 'p-2' }],
    },
    {
      name: 'an href with an encoded slash',
      content: '[Child](a%2Fb)',
      links: [{ kind: 'href', target: 'a/b', pageId: 'p-2' }],
    },
    {
      name: 'an href with a stray percent sign',
      content: '[Child](100%)',
      links: [{ kind: 'href', target: '100%', pageId: 'p-2' }],
    },
    {
      name: 'a Unicode wikilink in a different case',
      content: '[[über uns]]',
      links: [{ kind: 'wikilink', target: 'Über Uns', pageId: 'p-2' }],
    },
    {
      name: 'a wikilink with an alias',
      content: '[[Child|Shown]]',
      links: [{ kind: 'wikilink', target: 'Child', pageId: 'p-2' }],
    },
  ] satisfies {
    name: string
    content: string
    links: SharedPageLink[]
  }[])('links $name to the page inside the link', ({ content, links }) => {
    const { getByTestId } = renderShared(content, links)

    const anchors = getByTestId('content').querySelectorAll('a')
    expect(anchors).toHaveLength(1)
    expect(anchors[0].getAttribute('href')).toBe(`/s/${TOKEN}/p-2`)
  })

  // Tokens are base64url, but a token or page id that needs encoding must
  // still give a working /s link; a wikilink round-trips the built URL
  // through the Markdown renderer before it is matched.
  it.each([
    { name: 'an href', content: '[Child](child)' },
    { name: 'a wikilink', content: '[[Child]]' },
  ])('encodes a token and page id that need it for $name', ({ content }) => {
    const token = 'a b/ä?#'
    const { getByTestId } = renderShared(
      content,
      [
        { kind: 'href', target: 'child', pageId: 'x/y z' },
        { kind: 'wikilink', target: 'Child', pageId: 'x/y z' },
      ],
      token,
    )

    expect(
      getByTestId('content').querySelector('a')?.getAttribute('href'),
    ).toBe(`/s/${encodeURIComponent(token)}/${encodeURIComponent('x/y z')}`)
  })

  it('encodes the page id it builds the link from', () => {
    const { getByTestId } = renderShared('[Child](child)', [
      { kind: 'href', target: 'child', pageId: 'a/b' },
    ])

    expect(
      getByTestId('content').querySelector('a')?.getAttribute('href'),
    ).toBe(`/s/${TOKEN}/a%2Fb`)
  })

  // Out of scope, unknown, ambiguous and other schemes must look the same:
  // the bare link text, so nothing hints whether the target exists (#1252).
  it.each([
    {
      name: 'a page outside the link',
      content: 'a [Other](/other/page) b',
      text: 'Other',
    },
    {
      name: 'a wikilink without a match',
      content: 'a [[Missing]] b',
      text: 'Missing',
    },
    {
      // Two scoped pages answer one title only if the server listed it
      // twice with different pages; the view then has no single target.
      name: 'an ambiguous wikilink',
      content: 'a [[Twin]] b',
      text: 'Twin',
      links: [
        { kind: 'wikilink', target: 'Twin', pageId: 'p-1' },
        { kind: 'wikilink', target: 'twin', pageId: 'p-2' },
      ],
    },
    {
      name: 'a javascript: href',
      content: 'a [x](javascript:alert(1)) b',
      text: 'x',
    },
    { name: 'an xmpp: href', content: 'a [x](xmpp:a) b', text: 'x' },
    {
      name: 'a wikilink listed only as an href',
      content: 'a [[child]] b',
      text: 'child',
      links: [{ kind: 'href', target: 'child', pageId: 'p-2' }],
    },
    {
      name: 'an href listed only as a wikilink',
      content: 'a [x](child) b',
      text: 'x',
      links: [{ kind: 'wikilink', target: 'child', pageId: 'p-2' }],
    },
  ] satisfies {
    name: string
    content: string
    text: string
    links?: SharedPageLink[]
  }[])('renders $name as plain text', ({ content, text, links }) => {
    const { getByTestId } = renderShared(content, links)

    const paragraph = getByTestId('content').querySelector('p')!
    expect(paragraph.innerHTML).toBe(`a ${text} b`)
  })

  it('keeps web links as they are', () => {
    const { getByTestId } = renderShared('[Web](https://example.com/x)')

    const anchor = getByTestId('content').querySelector('a')!
    expect(anchor.getAttribute('href')).toBe('https://example.com/x')
    expect(anchor.getAttribute('rel')).toBe('noopener noreferrer')
  })

  it.each([
    {
      name: 'an absolute asset path',
      src: '/assets/p-1/pic.png',
      want: `/api/shared/${TOKEN}/assets/p-1/pic.png`,
    },
    {
      name: 'a relative asset path',
      src: 'assets/p-1/pic.png',
      want: `/api/shared/${TOKEN}/assets/p-1/pic.png`,
    },
    {
      name: 'an encoded file name',
      src: '/assets/p-1/my%20pic.png',
      want: `/api/shared/${TOKEN}/assets/p-1/my%20pic.png`,
    },
    {
      name: 'a Unicode file name',
      src: '</assets/p-1/bild ü.png>',
      want: `/api/shared/${TOKEN}/assets/p-1/bild%20%C3%BC.png`,
    },
    {
      name: 'an asset path with a query',
      src: '/assets/p-1/pic.png?x=1',
      want: `/api/shared/${TOKEN}/assets/p-1/pic.png`,
    },
    {
      // The server checks the page against the link's scope and answers
      // 404 outside it; the view needn't know the scope.
      name: 'an asset of another page',
      src: '/assets/other-page/pic.png',
      want: `/api/shared/${TOKEN}/assets/other-page/pic.png`,
    },
  ])('loads $name through the share link', ({ src, want }) => {
    const { getByAltText } = renderShared(`![Pic](${src})`)

    const url = new URL(getByAltText('Pic').getAttribute('src')!)
    expect(url.pathname).toBe(want)
  })

  it.each([
    { name: 'an external image', src: 'https://example.com/pic.png' },
    { name: 'a path outside the assets', src: '/static/pic.png' },
    { name: 'an asset path without a page', src: '/assets/pic.png' },
    { name: 'a nested asset path', src: '/assets/p-1/sub/pic.png' },
    {
      name: 'an external image with an assets path',
      src: 'https://example.com/assets/p-1/pic.png',
    },
    {
      name: 'a protocol-relative image with an assets path',
      src: '//example.com/assets/p-1/pic.png',
    },
    // Like the wiki view, which doesn't load `./assets/…` either.
    { name: 'a dot-relative asset path', src: './assets/p-1/pic.png' },
    {
      name: 'an asset of another share link',
      src: '/api/shared/other/assets/p-1/pic.png',
    },
  ])('leaves $name unchanged', ({ src }) => {
    const { getByAltText } = renderShared(`![Pic](${src})`)

    // Wiki asset paths still get the cache-busting `?v=`; only the URL
    // without the query counts here.
    const got = new URL(getByAltText('Pic').getAttribute('src')!, origin)
    const want = new URL(src, origin)
    expect(got.origin + got.pathname).toBe(want.origin + want.pathname)
  })

  // The Markdown sanitizer drops these srcs before rendering, so they are
  // checked on the resolver itself: no rewrite into a share-link request.
  it.each([
    'data:image/png;base64,iVBORw0KGgo=',
    'blob:http://localhost:3000/assets/p-1/pic.png',
    'data:text/html,/assets/p-1/pic.png',
  ])('resolves %s to itself', (src) => {
    expect(createSharedLinkResolver(TOKEN).resolveAssetUrl?.(src)).toBe(src)
  })

  // `..` never yields a share-link URL outside /api/shared/<token>/assets/: a
  // dot segment as page id or name is not rewritten at all, and an encoded
  // slash stays inside the one file name segment.
  it.each([
    { src: '/assets/p-1/..', want: '/assets/' },
    { src: '/assets/../pic.png', want: '/pic.png' },
    {
      src: '/assets/p-1/..%2F..%2Fpic.png',
      want: `/api/shared/${TOKEN}/assets/p-1/..%2F..%2Fpic.png`,
    },
  ])('never resolves $src into another share-link URL', ({ src, want }) => {
    const { getByAltText } = renderShared(`![Pic](${src})`)

    const url = new URL(getByAltText('Pic').getAttribute('src')!, origin)
    expect(url.pathname).toBe(want)
  })

  it.each([
    { tag: 'video', src: '/assets/p-1/clip.mp4' },
    { tag: 'audio', src: '/assets/p-1/sound.mp3' },
  ])('loads a $tag asset through the share link', ({ tag, src }) => {
    const { container } = renderShared(`<${tag} src="${src}"></${tag}>`)

    const el = container.querySelector(tag)
    expect(el).not.toBeNull()
    expect(new URL(el!.getAttribute('src')!, origin).pathname).toBe(
      `/api/shared/${TOKEN}${src}`,
    )
  })

  it('loads an attachment link through the share link', () => {
    const { getByTestId } = renderShared('[File](/assets/p-1/file.zip)')

    expect(
      getByTestId('content').querySelector('a')?.getAttribute('href'),
    ).toBe(`/api/shared/${TOKEN}/assets/p-1/file.zip`)
  })

  // A dot segment as page id or file name, also percent-encoded, would let
  // the browser resolve the rewritten URL out of /api/shared/<token>/assets/.
  it.each([
    { name: 'a parent page id', src: '/assets/../pic.png' },
    { name: 'a parent page id and name', src: '/assets/../..' },
    { name: 'a parent file name', src: '/assets/p-1/..' },
    { name: 'a current page id', src: '/assets/./pic.png' },
    { name: 'a current file name', src: '/assets/p-1/.' },
    { name: 'an encoded parent page id', src: '/assets/%2e%2e/x' },
    { name: 'an encoded parent file name', src: '/assets/p-1/%2E%2E' },
    { name: 'a relative parent page id', src: 'assets/../pic.png' },
    { name: 'a parent name with a query', src: '/assets/p-1/..?v=1' },
  ])('does not rewrite $name', ({ src }) => {
    expect(createSharedLinkResolver(TOKEN).resolveAssetUrl?.(src)).toBe(src)
  })

  it('keeps the fragment of a PDF asset', () => {
    const { container } = renderShared(
      '![Manual](/assets/p-1/manual.pdf#page=2)',
    )

    const src = container.querySelector('iframe')?.getAttribute('src') ?? ''
    expect(src).toContain(`/api/shared/${TOKEN}/assets/p-1/manual.pdf`)
    expect(src).toMatch(/#page=2$/)
  })

  it('opens a clicked image in a new tab without opener or referrer', () => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    const { getByAltText } = renderShared('![Pic](/assets/p-1/pic.png)')
    const img = getByAltText('Pic')

    fireEvent.click(img)

    expect(open).toHaveBeenCalledWith(
      img.getAttribute('src'),
      '_blank',
      'noopener,noreferrer',
    )
  })
})
