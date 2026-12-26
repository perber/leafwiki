import type { PageNode } from '@/lib/api/pages'
import { DIALOG_IMAGE_PREVIEW } from '@/lib/registries'
import { useDialogsStore } from '@/stores/dialogs'
import { useTreeStore } from '@/stores/tree'
import { act, fireEvent, render } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import MarkdownPreview from './MarkdownPreview'
import type {
  PreviewLinkResolver,
  PreviewPageLinkProps,
} from './previewLinkResolver'

// Counts subscriptions to the tree store, so a test can prove that a preview
// with a custom resolver never reads the wiki tree.
const treeStoreReads = vi.hoisted(() => ({ count: 0 }))
vi.mock('@/stores/tree', async () => {
  const actual =
    await vi.importActual<typeof import('@/stores/tree')>('@/stores/tree')
  const counted = (...args: Parameters<typeof actual.useTreeStore>) => {
    treeStoreReads.count++
    return actual.useTreeStore(...args)
  }
  return {
    ...actual,
    useTreeStore: Object.assign(counted, actual.useTreeStore),
  }
})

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

  it.each([
    {
      name: 'an image inside a link',
      content: '[![Pic](/assets/p/pic.png)](https://example.com/x)',
      init: {},
    },
    {
      name: 'a ctrl-click',
      content: '![Pic](/assets/p/pic.png)',
      init: { ctrlKey: true },
    },
    {
      name: 'a meta-click',
      content: '![Pic](/assets/p/pic.png)',
      init: { metaKey: true },
    },
    {
      name: 'a shift-click',
      content: '![Pic](/assets/p/pic.png)',
      init: { shiftKey: true },
    },
    {
      name: 'an alt-click',
      content: '![Pic](/assets/p/pic.png)',
      init: { altKey: true },
    },
    {
      name: 'a middle click',
      content: '![Pic](/assets/p/pic.png)',
      init: { button: 1 },
    },
  ])('leaves $name on an image to the browser', ({ content, init }) => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null)
    try {
      const { getByAltText } = renderWithResolver(content)

      fireEvent.click(getByAltText('Pic'), init)

      expect(openImage).not.toHaveBeenCalled()
      expect(useDialogsStore.getState().dialogType).toBeNull()
    } finally {
      open.mockRestore()
    }
  })

  it('never reads the wiki tree store', () => {
    const pageLinkRenders = vi.fn()
    function CountingPageLink(props: PreviewPageLinkProps) {
      pageLinkRenders()
      const { PageLink } = customResolver
      return <PageLink {...props} />
    }
    const resolver: PreviewLinkResolver = {
      ...customResolver,
      PageLink: CountingPageLink,
    }
    treeStoreReads.count = 0
    const { getAllByTestId } = renderWithResolver(
      '[[Shared Page]] [Docs](/docs/other) [[Missing]]',
      { linkResolver: resolver },
    )
    const kinds = () =>
      getAllByTestId('page-link').map((el) => el.getAttribute('data-kind'))
    expect(kinds()).toEqual(['page', 'page', 'notFound'])
    expect(treeStoreReads.count).toBe(0)
    const rendersBefore = pageLinkRenders.mock.calls.length

    // The wiki tree now knows every target: a resolver that never touches
    // the tree store must neither re-render nor change its answers.
    const other = page('wiki-2', 'docs/other', 'Missing')
    act(() =>
      useTreeStore.setState({
        byId: { 'wiki-2': other },
        byPath: { 'docs/other': other },
      }),
    )

    expect(pageLinkRenders).toHaveBeenCalledTimes(rendersBefore)
    expect(kinds()).toEqual(['page', 'page', 'notFound'])
  })

  it('re-runs the wikilink lookup only when the content changes', () => {
    const lookup = vi.fn((title: string) =>
      title.toLowerCase() === 'shared page' ? [sharedPage] : [],
    )
    const resolver: PreviewLinkResolver = {
      ...customResolver,
      useWikilinkTitleLookup: () => lookup,
    }
    const renderPreview = (content: string, enableHeadlineLinks: boolean) => (
      <MarkdownPreview
        content={content}
        path="docs/current"
        linkResolver={resolver}
        enableHeadlineLinks={enableHeadlineLinks}
      />
    )
    const { rerender } = render(renderPreview('[[Shared Page]]', true))
    const callsAfterMount = lookup.mock.calls.length
    expect(callsAfterMount).toBeGreaterThan(0)

    rerender(renderPreview('[[Shared Page]]', false))
    expect(lookup).toHaveBeenCalledTimes(callsAfterMount)

    rerender(renderPreview('[[Shared Page]] [[Missing]]', false))
    expect(lookup.mock.calls.length).toBeGreaterThan(callsAfterMount)
  })
})

describe('MarkdownPreview with the default resolver', () => {
  beforeEach(() => {
    useDialogsStore.setState({ dialogType: null, dialogProps: null })
    useTreeStore.setState({ byId: {}, byPath: {} })
  })

  // Like RevisionDetailPanels: a resolveAssetUrl prop and no resolver.
  it('loads an image through the resolveAssetUrl prop and opens it in the preview dialog', () => {
    const { getByAltText } = render(
      <MarkdownPreview
        content="![Pic](/assets/p1/pic.png)"
        path="docs/current"
        resolveAssetUrl={(src) =>
          src.replace('/assets/p1/', '/api/pages/p1/revisions/r1/assets/')
        }
      />,
    )
    const img = getByAltText('Pic')
    expect(img.getAttribute('src')).toContain(
      '/api/pages/p1/revisions/r1/assets/pic.png',
    )

    fireEvent.click(img)

    const state = useDialogsStore.getState()
    expect(state.dialogType).toBe(DIALOG_IMAGE_PREVIEW)
    expect(state.dialogProps).toEqual({
      src: img.getAttribute('src'),
      alt: 'Pic',
    })
  })
})
