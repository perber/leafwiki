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

function renderShared(content: string, links: SharedPageLink[] = []) {
  useSharedViewStore.setState({
    status: 'ready',
    page: sharedPage(content, links),
  })
  const resolver = createSharedLinkResolver(TOKEN)
  return render(
    <MemoryRouter initialEntries={[`/s/${TOKEN}`]}>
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
  ])('loads $name through the share link', ({ src, want }) => {
    const { getByAltText } = renderShared(`![Pic](${src})`)

    const url = new URL(getByAltText('Pic').getAttribute('src')!)
    expect(url.pathname).toBe(want)
  })

  it.each([
    { name: 'an external image', src: 'https://example.com/pic.png' },
    { name: 'a path outside the assets', src: '/static/pic.png' },
    { name: 'an asset path without a page', src: '/assets/pic.png' },
  ])('leaves $name unchanged', ({ src }) => {
    const { getByAltText } = renderShared(`![Pic](${src})`)

    // Wiki asset paths still get the cache-busting `?v=`; only the URL
    // without the query counts here.
    const got = new URL(getByAltText('Pic').getAttribute('src')!, origin)
    const want = new URL(src, origin)
    expect(got.origin + got.pathname).toBe(want.origin + want.pathname)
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
