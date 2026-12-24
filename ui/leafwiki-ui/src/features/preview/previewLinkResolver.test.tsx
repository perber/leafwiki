import type { PageNode } from '@/lib/api/pages'
import { useDialogsStore } from '@/stores/dialogs'
import { useTreeStore } from '@/stores/tree'
import { fireEvent, render } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import MarkdownPreview from './MarkdownPreview'
import type { PreviewLinkResolver } from './previewLinkResolver'

function page(id: string, path: string, title: string): PageNode {
  return {
    id,
    title,
    slug: path.split('/').pop() ?? path,
    path,
    version: 'v1',
    kind: 'page',
    children: null,
    parentId: null,
  }
}

const sharedPage = page('shared-1', 'shared/page', 'Shared Page')
const openImage = vi.fn()

// A resolver like the shared viewer's: its own title index, page links as
// plain text it marks, assets through another URL, images in a new tab.
const customResolver: PreviewLinkResolver = {
  useWikilinkTitleLookup: () => (title) =>
    title.toLowerCase() === 'shared page' ? [sharedPage] : [],
  PageLink: ({ link, children }) => (
    <span
      data-testid="page-link"
      data-kind={link.kind}
      data-target={link.kind === 'page' ? link.lookupPath : link.title}
    >
      {children}
    </span>
  ),
  resolveAssetUrl: (src) => src.replace('/assets/', '/api/shared/tok/assets/'),
  openImage,
}

function renderWithResolver(
  content: string,
  props: Partial<Parameters<typeof MarkdownPreview>[0]> = {},
) {
  return render(
    <MarkdownPreview
      content={content}
      path="docs/current"
      linkResolver={customResolver}
      {...props}
    />,
  )
}

describe('MarkdownPreview with a custom PreviewLinkResolver', () => {
  beforeEach(() => {
    openImage.mockReset()
    useDialogsStore.setState({ dialogType: null, dialogProps: null })
    // The wiki tree knows a different page with the same title: the custom
    // resolver's index must win.
    const wikiPage = page('wiki-1', 'wiki/page', 'Shared Page')
    useTreeStore.setState({
      byId: { 'wiki-1': wikiPage },
      byPath: { 'wiki/page': wikiPage },
    })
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

  it.each([
    {
      name: 'a wikilink resolved through its title index',
      content: '[[Shared Page]]',
      kind: 'page',
      target: 'shared/page',
    },
    {
      name: 'a wikilink without a match',
      content: '[[Missing]]',
      kind: 'notFound',
      target: 'Missing',
    },
    {
      name: 'an absolute page link',
      content: '[Docs](/docs/other)',
      kind: 'page',
      target: 'docs/other',
    },
    {
      name: 'a relative page link, resolved against the page path',
      content: '[Child](child)',
      kind: 'page',
      target: 'docs/current/child',
    },
  ])('renders $name through its PageLink', ({ content, kind, target }) => {
    const { getByTestId } = renderWithResolver(content)

    const link = getByTestId('page-link')
    expect(link).toHaveAttribute('data-kind', kind)
    expect(link).toHaveAttribute('data-target', target)
  })

  it('renders an ambiguous wikilink through its PageLink', () => {
    const otherShared = page('shared-2', 'shared/other', 'Shared Page')
    const resolver: PreviewLinkResolver = {
      ...customResolver,
      useWikilinkTitleLookup: () => () => [sharedPage, otherShared],
    }

    const { getByTestId } = renderWithResolver('[[Shared Page]]', {
      linkResolver: resolver,
    })

    const link = getByTestId('page-link')
    expect(link).toHaveAttribute('data-kind', 'ambiguous')
    expect(link).toHaveAttribute('data-target', 'Shared Page')
  })

  it('keeps web links out of the PageLink', () => {
    const { container, queryByTestId } = renderWithResolver(
      '[Web](https://example.com/x)',
    )

    expect(queryByTestId('page-link')).toBeNull()
    expect(
      container.querySelector('a[href="https://example.com/x"]'),
    ).not.toBeNull()
  })

  it.each([
    { name: 'an image', content: '![Pic](/assets/p/pic.png)', selector: 'img' },
    {
      name: 'a pdf embed',
      content: '![Manual](/assets/p/manual.pdf)',
      selector: 'iframe',
    },
    {
      name: 'an audio element',
      content: '<audio controls src="/assets/p/note.mp3"></audio>',
      selector: 'audio',
    },
    {
      name: 'a video element',
      content: '<video controls src="/assets/p/clip.mp4"></video>',
      selector: 'video',
    },
  ])('resolves the asset URL of $name', ({ content, selector }) => {
    const { container } = renderWithResolver(content)

    const src = container.querySelector(selector)?.getAttribute('src') ?? ''
    expect(src).toContain('/api/shared/tok/assets/p/')
  })

  it('resolves the asset URL of an attachment link', () => {
    const { container } = renderWithResolver('[File](/assets/p/file.zip)')

    expect(
      container.querySelector('a[href="/api/shared/tok/assets/p/file.zip"]'),
    ).not.toBeNull()
  })

  it('prefers the resolveAssetUrl prop over the resolver', () => {
    const { container } = renderWithResolver('![Pic](/assets/p/pic.png)', {
      resolveAssetUrl: (src) => src.replace('/assets/', '/api/revision/'),
    })

    const src = container.querySelector('img')?.getAttribute('src') ?? ''
    expect(src).toContain('/api/revision/p/pic.png')
  })

  it('hands an image click to the resolver instead of the preview dialog', () => {
    const { getByAltText } = renderWithResolver('![Pic](/assets/p/pic.png)')

    fireEvent.click(getByAltText('Pic'))

    expect(openImage).toHaveBeenCalledTimes(1)
    expect(openImage).toHaveBeenCalledWith({
      src: expect.stringContaining('/api/shared/tok/assets/p/pic.png'),
      alt: 'Pic',
    })
    expect(useDialogsStore.getState().dialogType).toBeNull()
  })
})
